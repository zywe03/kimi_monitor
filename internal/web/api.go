package web

import (
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/settings"
	"github.com/AyakuraYuki/balancescope/internal/store"
	"github.com/AyakuraYuki/balancescope/internal/wecom"
)

func amount(micros *int64) *string {
	if micros == nil {
		return nil
	}
	return new(model.Decimal(*micros))
}

type keyView struct {
	ID                int64     `json:"id"`
	AccountID         int64     `json:"account_id"`
	Name              string    `json:"name"`
	Remark            string    `json:"remark"`
	CreatedAt         time.Time `json:"created_at"`
	MonitoringEnabled bool      `json:"monitoring_enabled"`
}

type balanceView struct {
	Currency         model.Currency `json:"currency"`
	BalanceAt        *time.Time     `json:"balance_at"`
	Available        *string        `json:"available"`
	Cash             *string        `json:"cash"`
	Voucher          *string        `json:"voucher"`
	IsAvailable      *bool          `json:"is_available"`
	TodayConsumption *string        `json:"today_consumption"`
}

type accountView struct {
	ID                int64          `json:"id"`
	Platform          model.Platform `json:"platform"`
	Name              string         `json:"name"`
	Remark            string         `json:"remark"`
	CreatedAt         time.Time      `json:"created_at"`
	MonitoringEnabled bool           `json:"monitoring_enabled"`
	CheckedAt         *time.Time     `json:"checked_at"`
	Status            string         `json:"status"`
	Error             string         `json:"error,omitempty"`
	Keys              []keyView      `json:"keys"`
	Balances          []balanceView  `json:"balances"`
}

func platformFromQuery(c *gin.Context) (model.Platform, bool) {
	values, present := c.Request.URL.Query()["platform"]
	if !present {
		return model.PlatformKimi, true
	}
	if len(values) != 1 || values[0] == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "platform 只能是 kimi 或 deepseek，且不能重复"})
		return "", false
	}
	platform, err := model.ParsePlatform(values[0])
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return "", false
	}
	return platform, true
}

func (app *console) runtimeSnapshot() settings.Snapshot {
	if app.settings != nil {
		return app.settings.Current()
	}
	return settings.Snapshot{
		Interval:          app.cfg.Monitor.Interval.Duration,
		LowBalanceMicros:  app.cfg.LowBalanceMicros(),
		Concurrency:       app.cfg.Monitor.Concurrency,
		USDToCNYMicros:    app.cfg.USDToCNYMicros(),
		IntervalSource:    settings.SourceConfig,
		LowBalanceSource:  settings.SourceConfig,
		ConcurrencySource: settings.SourceConfig,
		USDToCNYSource:    settings.SourceConfig,
	}
}

func (app *console) overview(c *gin.Context) {
	platform, ok := platformFromQuery(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	now := time.Now().In(config.CST())
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	data, err := app.db.Overview(ctx, platform, start, now)
	if err != nil {
		storeError(c, err)
		return
	}
	runtime := app.runtimeSnapshot()
	var notification gin.H
	if last := data.Notification; last != nil {
		notification = gin.H{
			"text":      last.Text,
			"sent_at":   last.SentAt,
			"delivered": last.Delivered,
			"total":     last.Total,
			"platform":  platform,
		}
	}
	accounts := make([]accountView, 0, len(data.Accounts))
	type total struct {
		available  int64
		today      int64
		todayKnown bool
	}
	totals := map[model.Currency]*total{}
	for _, item := range data.Accounts {
		row := accountView{
			ID:                item.Account.ID,
			Platform:          item.Account.Platform,
			Name:              item.Account.Name,
			Remark:            item.Account.Remark,
			CreatedAt:         item.Account.CreatedAt,
			MonitoringEnabled: item.Account.MonitoringEnabled,
			CheckedAt:         item.CheckedAt,
			Error:             item.Error,
			Status:            "pending",
			Keys:              []keyView{},
			Balances:          []balanceView{},
		}
		for _, key := range item.Account.Keys {
			row.Keys = append(row.Keys, keyView{
				ID:                key.ID,
				AccountID:         key.AccountID,
				Name:              key.Name,
				Remark:            key.Remark,
				CreatedAt:         key.CreatedAt,
				MonitoringEnabled: key.MonitoringEnabled,
			})
		}
		probe := model.AccountResult{}
		for _, balance := range item.Balances {
			view := balanceView{
				Currency:    balance.Currency,
				BalanceAt:   balance.BalanceAt,
				Available:   amount(balance.AvailableMicros),
				Cash:        amount(balance.CashMicros),
				Voucher:     amount(balance.VoucherMicros),
				IsAvailable: balance.IsAvailable,
			}
			if balance.BalanceAt != nil && !balance.BalanceAt.Before(start) {
				view.TodayConsumption = new(model.Decimal(data.Consumption[store.ConsumptionKey{
					AccountID: item.Account.ID,
					Currency:  balance.Currency,
				}]))
			}
			row.Balances = append(row.Balances, view)
			if balance.AvailableMicros != nil {
				probe.Balances = append(probe.Balances, model.BalanceResult{
					Currency: balance.Currency,
					Current: &model.Snapshot{
						Currency:    balance.Currency,
						Balance:     model.Balance{AvailableMicros: *balance.AvailableMicros},
						IsAvailable: balance.IsAvailable,
					},
				})
				if totals[balance.Currency] == nil {
					totals[balance.Currency] = &total{}
				}
				totals[balance.Currency].available += *balance.AvailableMicros
				if view.TodayConsumption != nil {
					totals[balance.Currency].today += data.Consumption[store.ConsumptionKey{
						AccountID: item.Account.ID,
						Currency:  balance.Currency,
					}]
					totals[balance.Currency].todayKnown = true
				}
			}
		}
		if !item.Account.MonitoringEnabled {
			row.Status = "paused"
		} else if item.Error != "" {
			row.Status = string(model.HealthError)
		} else if len(probe.Balances) > 0 {
			row.Status = string(probe.Health(runtime.LowBalanceMicros, runtime.USDToCNYMicros))
		}
		accounts = append(accounts, row)
	}
	totalViews := make([]gin.H, 0, len(totals))
	for _, currency := range slices.Sorted(maps.Keys(totals)) {
		item := totals[currency]
		var today *string
		if item.todayKnown {
			today = new(model.Decimal(item.today))
		}
		totalViews = append(totalViews, gin.H{
			"currency":          currency,
			"available":         model.Decimal(item.available),
			"today_consumption": today,
		})
	}
	c.JSON(http.StatusOK, gin.H{
		"platform":         platform,
		"accounts":         accounts,
		"totals":           totalViews,
		"notification":     notification,
		"threshold":        model.Decimal(runtime.LowBalanceMicros),
		"usd_cny_rate":     model.Decimal(runtime.USDToCNYMicros),
		"interval_seconds": int64(runtime.Interval / time.Second),
		"today":            now.Format(time.DateOnly),
		"estimated":        true,
		"source":           "balance_snapshot_estimate",
	})
}

func validRemark(c *gin.Context, remark string) bool {
	if utf8.RuneCountInString(remark) > 256 || strings.ContainsRune(remark, 0) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "备注最多支持 256 个字符，不能含空字符"})
		return false
	}
	return true
}

func (app *console) monitorSettings(c *gin.Context) {
	if app.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "运行参数管理器未初始化"})
		return
	}
	current := app.settings.Current()
	c.JSON(http.StatusOK, gin.H{
		"interval_seconds": int64(current.Interval / time.Second),
		"low_balance":      model.Decimal(current.LowBalanceMicros),
		"concurrency":      current.Concurrency,
		"usd_cny_rate":     model.Decimal(current.USDToCNYMicros),
		"sources": gin.H{
			"interval":     current.IntervalSource,
			"low_balance":  current.LowBalanceSource,
			"concurrency":  current.ConcurrencySource,
			"usd_cny_rate": current.USDToCNYSource,
		},
	})
}

func (app *console) saveMonitorSettings(c *gin.Context) {
	if app.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "运行参数管理器未初始化"})
		return
	}
	var form struct {
		IntervalSeconds *int64  `json:"interval_seconds"`
		LowBalance      *string `json:"low_balance"`
		Concurrency     *int    `json:"concurrency"`
		USDToCNY        *string `json:"usd_cny_rate"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	if form.IntervalSeconds == nil || form.LowBalance == nil || form.Concurrency == nil || form.USDToCNY == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "请完整提供 interval_seconds、low_balance、concurrency 和 usd_cny_rate"})
		return
	}
	if _, err := app.settings.Save(c.Request.Context(), *form.IntervalSeconds, *form.LowBalance, *form.Concurrency, *form.USDToCNY); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) clearMonitorSettings(c *gin.Context) {
	if app.settings == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "运行参数管理器未初始化"})
		return
	}
	if _, err := app.settings.Clear(c.Request.Context()); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (app *console) webhook(c *gin.Context) {
	stored, err := app.db.WebhookOverride(c.Request.Context())
	if err != nil {
		storeError(c, err)
		return
	}
	fallback := strings.TrimSpace(app.cfg.WeCom.WebhookURL) != ""
	source := "none"
	if len(stored) > 0 {
		source = "override"
	} else if fallback {
		source = "config"
	}
	c.JSON(http.StatusOK, gin.H{
		"source":       source,
		"has_fallback": fallback,
	})
}

func (app *console) setWebhook(c *gin.Context) {
	var form struct {
		URL string `json:"url"`
	}
	if !decodeJSON(c, &form) {
		return
	}
	raw := strings.TrimSpace(form.URL)
	if err := wecom.ValidateManagedURL(raw); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	ciphertext, err := app.cipher.EncryptWebhook(raw)
	if err != nil {
		storeError(c, err)
		return
	}
	app.saveWebhook(c, ciphertext)
}

func (app *console) clearWebhook(c *gin.Context) { app.saveWebhook(c, nil) }

func (app *console) saveWebhook(c *gin.Context, ciphertext []byte) {
	if err := app.db.SetWebhookOverride(c.Request.Context(), ciphertext); err != nil {
		storeError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func storeError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, store.ErrDuplicateToken), errors.Is(err, store.ErrDuplicateAccount):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case errors.Is(err, store.ErrTokenNotFound), errors.Is(err, store.ErrAccountNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case errors.Is(err, store.ErrInvalidAccount), errors.Is(err, store.ErrAmbiguousToken):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": "数据访问失败，请稍后重试"})
	}
}
