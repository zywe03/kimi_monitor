package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/settings"
	"github.com/AyakuraYuki/balancescope/internal/store"
)

// BalanceClient 由 Kimi/DeepSeek 适配器返回账号级、多币种余额。
type BalanceClient interface {
	FetchBalance(ctx context.Context, token string) (model.BalanceBatch, error)
}

type Store interface {
	ListAccounts(ctx context.Context, platform *model.Platform, includeArchived bool) ([]model.Account, error)
	RecordSuccess(ctx context.Context, accountID int64, sourceKeyID *int64, checkedAt time.Time, batch model.BalanceBatch) (map[model.Currency]*model.Snapshot, error)
	RecordFailure(ctx context.Context, accountID int64, sourceKeyID *int64, checkedAt time.Time, message string) error
	SumConsumptionByAccount(ctx context.Context, platform model.Platform, start, end time.Time) (map[store.ConsumptionKey]int64, error)
}

// Service 执行单轮全平台账号查询。
type Service struct {
	Store       Store
	Clients     map[model.Platform]BalanceClient
	Cipher      *secrets.Cipher
	Settings    *settings.Manager
	MaxParallel int // 仅供不接入 settings 的旧单元测试兜底。
	Now         func() time.Time
	Logger      *zerolog.Logger
}

type accountOutcome struct {
	result model.AccountResult
	skip   bool
}

func (s *Service) CheckAll(ctx context.Context) ([]model.AccountResult, error) {
	if s.Settings != nil {
		if err := s.Settings.Reload(ctx); err != nil && s.Logger != nil {
			s.Logger.Error().Err(err).Msg("运行参数无效，本轮沿用最后一次有效配置")
		}
	}
	accounts, err := s.Store.ListAccounts(ctx, nil, false)
	if err != nil {
		return nil, err
	}
	accounts = slices.DeleteFunc(accounts, func(account model.Account) bool { return !account.MonitoringEnabled })
	if len(accounts) == 0 {
		return []model.AccountResult{}, nil
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	checkedAt := now().UTC()
	parallel := s.MaxParallel
	if s.Settings != nil {
		parallel = s.Settings.Current().Concurrency
	}
	if parallel <= 0 {
		parallel = 4
	}
	parallel = min(parallel, len(accounts))

	outcomes := make([]accountOutcome, len(accounts))
	jobs := make(chan int)
	var workers sync.WaitGroup
	for range parallel {
		workers.Go(func() {
			for index := range jobs {
				outcomes[index] = s.checkOne(ctx, accounts[index], checkedAt)
			}
		})
	}
	for index := range accounts {
		select {
		case jobs <- index:
		case <-ctx.Done():
			close(jobs)
			workers.Wait()
			return nil, ctx.Err()
		}
	}
	close(jobs)
	workers.Wait()
	results := make([]model.AccountResult, 0, len(outcomes))
	for _, outcome := range outcomes {
		if !outcome.skip {
			results = append(results, outcome.result)
		}
	}
	return results, nil
}

func (s *Service) checkOne(ctx context.Context, account model.Account, checkedAt time.Time) (outcome accountOutcome) {
	result := model.AccountResult{
		AccountID: account.ID,
		Platform:  account.Platform,
		Name:      account.Name,
		Remark:    account.Remark,
		KeyCount:  len(account.Keys),
	}
	client := s.Clients[account.Platform]
	var attemptErrors []error
	var lastKeyID *int64
	if client == nil {
		attemptErrors = append(attemptErrors, fmt.Errorf("平台 %s 未配置余额客户端", account.Platform))
	} else {
		for index := range account.Keys {
			key := account.Keys[index]
			if !key.MonitoringEnabled {
				continue
			}
			lastKeyID = new(key.ID)
			plaintext, err := s.Cipher.Decrypt(key.Ciphertext)
			if err == nil {
				var batch model.BalanceBatch
				batch, err = client.FetchBalance(ctx, plaintext)
				if err == nil {
					previous, storeErr := s.Store.RecordSuccess(ctx, account.ID, lastKeyID, checkedAt, batch)
					if errors.Is(storeErr, model.ErrStaleResult) {
						return accountOutcome{skip: true}
					}
					if storeErr == nil {
						result.UsedKeyName = key.Name
						for _, item := range batch.Balances {
							current := &model.Snapshot{
								AccountID:   account.ID,
								SourceKeyID: lastKeyID,
								CheckedAt:   checkedAt,
								Currency:    item.Currency,
								Balance:     item.Balance,
								IsAvailable: batch.IsAvailable,
							}
							result.Balances = append(result.Balances, model.BalanceResult{
								Currency: item.Currency,
								Current:  current,
								Previous: previous[item.Currency],
							})
						}
						slices.SortFunc(result.Balances, func(a, b model.BalanceResult) int {
							return strings.Compare(string(a.Currency), string(b.Currency))
						})
						outcome.result = result
						return outcome
					}
					attemptErrors = append(attemptErrors, storeErr)
					break
				}
			}
			attemptErrors = append(attemptErrors, fmt.Errorf("%s: %w", key.Name, err))
		}
	}
	if len(attemptErrors) == 0 {
		attemptErrors = append(attemptErrors, errors.New("账号没有已启用的 API Key"))
	}
	result.Err = errors.Join(attemptErrors...)
	if recordErr := s.Store.RecordFailure(ctx, account.ID, lastKeyID, checkedAt, result.Err.Error()); errors.Is(recordErr, model.ErrStaleResult) {
		return accountOutcome{skip: true}
	} else if recordErr != nil {
		result.Err = errors.Join(result.Err, recordErr)
	}
	outcome.result = result
	return outcome
}

// BuildReport 从 PostgreSQL 汇总单平台北京时间当日/昨日消耗估算。
func (s *Service) BuildReport(ctx context.Context, platform model.Platform, results []model.AccountResult, checkedAt time.Time, lowThresholdMicros, usdToCNYMicros int64) ([]string, error) {
	localTime := checkedAt.In(config.CST())
	year, month, day := localTime.Date()
	todayStart := time.Date(year, month, day, 0, 0, 0, 0, config.CST())
	today, err := s.Store.SumConsumptionByAccount(ctx, platform, todayStart, checkedAt)
	if err != nil {
		return nil, fmt.Errorf("统计今日消耗失败: %w", err)
	}
	var yesterday map[store.ConsumptionKey]int64
	if shouldIncludeYesterday(checkedAt) {
		yesterdayStart := todayStart.AddDate(0, 0, -1)
		yesterday, err = s.Store.SumConsumptionByAccount(ctx, platform, yesterdayStart, todayStart.Add(-time.Millisecond))
		if err != nil {
			return nil, fmt.Errorf("统计昨日消耗失败: %w", err)
		}
	}

	currencies := map[model.Currency]bool{}
	totals := map[model.Currency]*model.CurrencyConsumption{}
	for index := range results {
		result := &results[index]
		result.Today = map[model.Currency]int64{}
		result.Yesterday = map[model.Currency]int64{}
		for key, value := range today {
			if key.AccountID == result.AccountID {
				result.Today[key.Currency] = value
				currencies[key.Currency] = true
				totals[key.Currency] = consumptionTotal(totals, key.Currency)
				totals[key.Currency].TodayMicros += value
			}
		}
		for key, value := range yesterday {
			if key.AccountID == result.AccountID {
				result.Yesterday[key.Currency] = value
				currencies[key.Currency] = true
				totals[key.Currency] = consumptionTotal(totals, key.Currency)
				totals[key.Currency].YesterdayMicros += value
			}
		}
		for balanceIndex := range result.Balances {
			balance := &result.Balances[balanceIndex]
			balance.TodayConsumptionMicros = result.Today[balance.Currency]
			balance.YesterdayConsumptionMicros = result.Yesterday[balance.Currency]
			currencies[balance.Currency] = true
			totals[balance.Currency] = consumptionTotal(totals, balance.Currency)
		}
	}
	summary := model.ConsumptionSummary{}
	for currency := range currencies {
		summary.Items = append(summary.Items, *consumptionTotal(totals, currency))
	}
	slices.SortFunc(summary.Items, func(a, b model.CurrencyConsumption) int {
		return strings.Compare(string(a.Currency), string(b.Currency))
	})
	return BuildMessages(platform, results, checkedAt, lowThresholdMicros, usdToCNYMicros, summary), nil
}

func consumptionTotal(totals map[model.Currency]*model.CurrencyConsumption, currency model.Currency) *model.CurrencyConsumption {
	if totals[currency] == nil {
		totals[currency] = &model.CurrencyConsumption{Currency: currency}
	}
	return totals[currency]
}

func RunOnce(ctx context.Context, service *Service, delivery *Delivery, logger *zerolog.Logger) error {
	results, err := service.CheckAll(ctx)
	if err != nil {
		return err
	}
	if len(results) == 0 {
		logger.Info().Msg("没有已启用额度查询的账号，本轮跳过推送")
		return nil
	}
	client, err := delivery.client(ctx)
	if err != nil {
		return err
	}
	if client == nil {
		logger.Info().Int("account_count", len(results)).Msg("本轮采集完成，尚未配置企业微信通知")
		return nil
	}
	lowThreshold := int64(0)
	usdToCNY := model.DefaultUSDToCNYMicros
	if service.Settings != nil {
		current := service.Settings.Current()
		lowThreshold = current.LowBalanceMicros
		usdToCNY = current.USDToCNYMicros
	}
	var deliveryErrors []error
	messageCount := 0
	for _, platform := range model.Platforms {
		platformResults := slices.DeleteFunc(slices.Clone(results), func(result model.AccountResult) bool { return result.Platform != platform })
		if len(platformResults) == 0 {
			continue
		}
		messages, err := service.BuildReport(ctx, platform, platformResults, time.Now(), lowThreshold, usdToCNY)
		if err != nil {
			deliveryErrors = append(deliveryErrors, err)
			continue
		}
		messageCount += len(messages)
		if err := delivery.send(ctx, client, platform, messages); err != nil {
			deliveryErrors = append(deliveryErrors, fmt.Errorf("%s 推送失败: %w", platform.DisplayName(), err))
		}
	}
	failures := 0
	for _, result := range results {
		if result.Err != nil {
			failures++
		}
	}
	logger.Info().Int("account_count", len(results)).Int("failure_count", failures).Int("message_count", messageCount).Msg("本轮完成")
	return errors.Join(deliveryErrors...)
}

// Run 启动后立即执行第一轮；timer 可在等待期间响应数据库设置更新。
func Run(ctx context.Context, service *Service, delivery *Delivery, logger *zerolog.Logger) error {
	if service.Settings == nil {
		return errors.New("运行参数管理器未初始化")
	}
	run := func() {
		if err := RunOnce(ctx, service, delivery, logger); err != nil {
			logger.Error().Err(err).Msg("本轮监控失败")
		}
	}
	run()
	if err := ctx.Err(); err != nil {
		return nil
	}
	timer := time.NewTimer(service.Settings.Current().Interval)
	defer timer.Stop()
	updates := service.Settings.Updates()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-updates:
			resetTimer(timer, service.Settings.Current().Interval)
		case <-timer.C:
			run()
			timer.Reset(service.Settings.Current().Interval)
		}
	}
}

func resetTimer(timer *time.Timer, interval time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(interval)
}
