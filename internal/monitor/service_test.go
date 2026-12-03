package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/store"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
	"github.com/AyakuraYuki/balancescope/internal/wecom"
)

type apiStep struct {
	balance model.Balance
	err     error
}

type sequenceAPI struct {
	mutex sync.Mutex
	steps []apiStep
	calls int
}

func (a *sequenceAPI) FetchBalance(context.Context, string) (model.BalanceBatch, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if a.calls >= len(a.steps) {
		return model.BalanceBatch{}, fmt.Errorf("没有配置第 %d 次响应", a.calls+1)
	}
	step := a.steps[a.calls]
	a.calls++
	return model.BalanceBatch{Balances: []model.CurrencyBalance{{
		Currency: model.CurrencyCNY,
		Balance:  step.balance,
	}}}, step.err
}

type recordingAPI struct {
	mutex    sync.Mutex
	calls    map[string]int
	failures map[string]int
}

func (a *recordingAPI) FetchBalance(_ context.Context, token string) (model.BalanceBatch, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.calls[token]++
	if a.failures[token] > 0 {
		a.failures[token]--
		return model.BalanceBatch{}, errors.New("模拟 Key 失效")
	}
	return model.BalanceBatch{Balances: []model.CurrencyBalance{{
		Currency: model.CurrencyCNY,
		Balance:  model.Balance{AvailableMicros: 50_000_000},
	}}}, nil
}

func (a *recordingAPI) callCount(token string) int {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return a.calls[token]
}

func testCipher(t *testing.T) *secrets.Cipher {
	t.Helper()
	masterKey := make([]byte, 32)
	for i := range masterKey {
		masterKey[i] = byte(i + 1)
	}
	cipher, err := secrets.NewCipher(masterKey)
	if err != nil {
		t.Fatal(err)
	}
	return cipher
}

func newIntegrationService(t *testing.T, api BalanceClient) (*Service, *store.Store) {
	t.Helper()
	cipher := testCipher(t)
	database, err := store.Open(t.Context(), testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	plaintext := "sk-abcdefghijklmnop12345678"
	name, _ := secrets.MaskToken(plaintext)
	ciphertext, _ := cipher.Encrypt(plaintext)
	if _, err := database.AddToken(t.Context(), name, cipher.Digest(plaintext), ciphertext, time.Now()); err != nil {
		t.Fatal(err)
	}
	return &Service{
		Store:       database,
		Clients:     map[model.Platform]BalanceClient{model.PlatformKimi: api},
		Cipher:      cipher,
		MaxParallel: 1,
	}, database
}

type consumptionStoreStub struct {
	Store
	summaries []map[store.ConsumptionKey]int64
	calls     [][2]time.Time
}

func (s *consumptionStoreStub) SumConsumptionByAccount(_ context.Context, _ model.Platform, start, end time.Time) (map[store.ConsumptionKey]int64, error) {
	s.calls = append(s.calls, [2]time.Time{start, end})
	if len(s.summaries) == 0 {
		return nil, errors.New("意外的消耗统计查询")
	}
	summary := s.summaries[0]
	s.summaries = s.summaries[1:]
	return summary, nil
}

type checkStoreStub struct {
	Store
	accounts []model.Account
	failures int
}

func (s *checkStoreStub) ListAccounts(context.Context, *model.Platform, bool) ([]model.Account, error) {
	return slices.Clone(s.accounts), nil
}

func (s *checkStoreStub) RecordSuccess(context.Context, int64, *int64, time.Time, model.BalanceBatch) (map[model.Currency]*model.Snapshot, error) {
	return nil, nil
}

func (s *checkStoreStub) RecordFailure(context.Context, int64, *int64, time.Time, string) error {
	s.failures++
	return nil
}

func stubAccount(t *testing.T, id int64, enabled bool, plaintexts ...string) model.Account {
	t.Helper()
	cipher := testCipher(t)
	account := model.Account{
		ID:                id,
		Platform:          model.PlatformKimi,
		Name:              fmt.Sprintf("账号 %d", id),
		MonitoringEnabled: enabled,
	}
	for index, plaintext := range plaintexts {
		ciphertext, err := cipher.Encrypt(plaintext)
		if err != nil {
			t.Fatal(err)
		}
		account.Keys = append(account.Keys, model.Token{
			ID:                int64(index + 1),
			AccountID:         id,
			Name:              fmt.Sprintf("key-%d", index+1),
			Ciphertext:        ciphertext,
			MonitoringEnabled: true,
		})
	}
	return account
}

func TestCheckAllHonorsAccountEnabledAndKeyFailover(t *testing.T) {
	t.Parallel()
	cipher := testCipher(t)
	account := stubAccount(t, 1, true, "primary", "backup")
	paused := stubAccount(t, 2, false, "paused")
	database := &checkStoreStub{accounts: []model.Account{account, paused}}
	api := &recordingAPI{
		calls:    map[string]int{},
		failures: map[string]int{"primary": 1},
	}
	service := &Service{
		Store:       database,
		Clients:     map[model.Platform]BalanceClient{model.PlatformKimi: api},
		Cipher:      cipher,
		MaxParallel: 2,
	}

	results, err := service.CheckAll(t.Context())
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("账号采集结果错误: %+v, %v", results, err)
	}
	if api.callCount("primary") != 1 || api.callCount("backup") != 1 || api.callCount("paused") != 0 {
		t.Fatalf("主备或暂停账号调用错误: %+v", api.calls)
	}
	if results[0].UsedKeyName != "key-2" || results[0].KeyCount != 2 {
		t.Fatalf("同账号多 Key 应只汇总一次并使用备用 Key: %+v", results[0])
	}

	database.accounts[1].MonitoringEnabled = true
	results, err = service.CheckAll(t.Context())
	if err != nil || len(results) != 2 || results[0].Err != nil || results[1].Err != nil {
		t.Fatalf("恢复账号后的结果错误: %+v, %v", results, err)
	}
	if api.callCount("primary") != 2 || api.callCount("backup") != 1 || api.callCount("paused") != 1 {
		t.Fatalf("恢复后调用次数错误: %+v", api.calls)
	}
}

func TestBuildReportUsesBeijingConsumptionWindows(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		checkedAt     time.Time
		wantYesterday bool
	}{
		{
			name:      "零点不包含昨日",
			checkedAt: time.Date(2026, 11, 24, 0, 30, 45, 0, config.CST()),
		},
		{
			name:          "八点整包含昨日",
			checkedAt:     time.Date(2026, 11, 24, 8, 0, 0, 0, config.CST()),
			wantYesterday: true,
		},
		{
			name:          "十一点时段包含昨日",
			checkedAt:     time.Date(2026, 11, 24, 11, 59, 59, 0, config.CST()),
			wantYesterday: true,
		},
		{
			name:          "十五点整包含昨日",
			checkedAt:     time.Date(2026, 11, 24, 15, 0, 0, 0, config.CST()),
			wantYesterday: true,
		},
		{
			name:      "十六点不包含昨日",
			checkedAt: time.Date(2026, 11, 24, 16, 0, 0, 0, config.CST()),
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			database := &consumptionStoreStub{summaries: []map[store.ConsumptionKey]int64{
				{{
					AccountID: 1,
					Currency:  model.CurrencyCNY,
				}: 25_000_000},
				{
					{
						AccountID: 1,
						Currency:  model.CurrencyCNY,
					}: 10_000_000,
					{
						AccountID: 2,
						Currency:  model.CurrencyCNY,
					}: 5_000_000,
				},
			}}
			service := &Service{Store: database}
			results := []model.AccountResult{
				{
					AccountID: 1,
					Platform:  model.PlatformKimi,
					Name:      "生产",
					Balances: []model.BalanceResult{{
						Currency: model.CurrencyCNY,
						Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 50_000_000}},
					}},
				},
				{
					AccountID: 2,
					Platform:  model.PlatformKimi,
					Name:      "测试",
					Balances: []model.BalanceResult{{
						Currency: model.CurrencyCNY,
						Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 30_000_000}},
					}},
				},
			}
			messages, err := service.BuildReport(t.Context(), model.PlatformKimi, results, testCase.checkedAt, 10_000_000, model.DefaultUSDToCNYMicros)
			if err != nil || len(messages) != 1 {
				t.Fatalf("生成报告失败: %v, %d", err, len(messages))
			}
			if strings.Contains(messages[0], "当日总消耗") || strings.Contains(messages[0], "上次可用") {
				t.Fatalf("本轮无消费时不应展示账号消耗明细: %s", messages[0])
			}
			expectedToday := "> 今日累计消耗（00:00 至 " + testCase.checkedAt.Format("15:04:05") + "）：**¥25.000000**"
			if !strings.Contains(messages[0], expectedToday) {
				t.Fatalf("平台今日合计错误: %s", messages[0])
			}
			if testCase.wantYesterday {
				if !strings.Contains(messages[0], "> 昨日总消耗（2026-11-23）：**¥15.000000**") {
					t.Fatalf("昨日消耗展示错误: %s", messages[0])
				}
			} else if strings.Contains(messages[0], "昨日总消耗") {
				t.Fatalf("非昨日时段不应展示昨日汇总: %s", messages[0])
			}
			expectedCalls := 1
			if testCase.wantYesterday {
				expectedCalls = 2
			}
			if len(database.calls) != expectedCalls {
				t.Fatalf("统计查询次数 = %d", len(database.calls))
			}
		})
	}
}

func TestBuildReportConvertsCurrenciesToCNY(t *testing.T) {
	database := &consumptionStoreStub{summaries: []map[store.ConsumptionKey]int64{{
		{
			AccountID: 1,
			Currency:  model.CurrencyCNY,
		}: 10_000_000,
		{
			AccountID: 1,
			Currency:  model.CurrencyUSD,
		}: 3_000_000,
	}}}
	service := &Service{Store: database}
	previousAt := time.Date(2026, 11, 24, 8, 55, 0, 0, config.CST())
	result := model.AccountResult{
		AccountID: 1,
		Platform:  model.PlatformDeepSeek,
		Name:      "生产",
		Balances: []model.BalanceResult{
			{
				Currency: model.CurrencyCNY,
				Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 100_000_000}},
				Previous: &model.Snapshot{CheckedAt: previousAt, Balance: model.Balance{AvailableMicros: 110_000_000}},
			},
			{
				Currency: model.CurrencyUSD,
				Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 20_000_000}},
				Previous: &model.Snapshot{CheckedAt: previousAt, Balance: model.Balance{AvailableMicros: 23_000_000}},
			},
		},
	}
	messages, err := service.BuildReport(t.Context(), model.PlatformDeepSeek, []model.AccountResult{result}, time.Date(2026, 11, 24, 9, 0, 0, 0, config.CST()), 10_000_000, model.DefaultUSDToCNYMicros)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{
		"可用余额合计：**¥240.000000**",
		"<font color=\"info\">🟢 正常</font>　可用余额：**¥240.000000**\n> 📉 消耗 **¥31.000000**",
		"> 当日总消耗：**¥31.000000**",
		"> 上次可用：¥271.000000（2026-11-24 08:55:00）",
		"今日累计消耗（00:00 至 09:00:00）：**¥31.000000**",
	} {
		if !strings.Contains(messages[0], expected) {
			t.Errorf("报告缺少 %q: %s", expected, messages[0])
		}
	}
	for _, unwanted := range []string{"CNY", "USD", "US$", "现金", "代金券", "赠金"} {
		if strings.Contains(messages[0], unwanted) {
			t.Errorf("报告不应包含 %q: %s", unwanted, messages[0])
		}
	}
}

func TestStrictBalanceTransitions(t *testing.T) {
	t.Parallel()
	values := []int64{50_000_000, 8_000_000, 20_000_000, 0, -2_000_000, -1_000_000, 15_000_000}
	steps := make([]apiStep, len(values))
	for i, value := range values {
		steps[i].balance = model.Balance{AvailableMicros: value}
	}
	service, _ := newIntegrationService(t, &sequenceAPI{steps: steps})
	currentTime := time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return currentTime }
	expected := []struct {
		health model.Health
		change model.Change
	}{
		{model.HealthNormal, model.ChangeFirst}, {model.HealthLow, model.ChangeConsumption},
		{model.HealthNormal, model.ChangeReplenished}, {model.HealthExhausted, model.ChangeConsumption},
		{model.HealthExhausted, model.ChangeConsumption}, {model.HealthExhausted, model.ChangeReplenished},
		{model.HealthNormal, model.ChangeReplenished},
	}
	for i, want := range expected {
		results, err := service.CheckAll(t.Context())
		if err != nil || results[0].Err != nil {
			t.Fatalf("第 %d 轮失败: %v, %+v", i+1, err, results)
		}
		result := results[0]
		if got := result.Health(10_000_000, model.DefaultUSDToCNYMicros); got != want.health {
			t.Errorf("第 %d 轮状态 = %s，期望 %s", i+1, got, want.health)
		}
		if got := result.Balances[0].Change(); got != want.change {
			t.Errorf("第 %d 轮变动 = %s，期望 %s", i+1, got, want.change)
		}
		messages := BuildMessages(model.PlatformKimi, results, currentTime, 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})
		if want.change == model.ChangeConsumption {
			for _, expectedText := range []string{"📉 消耗 **", "当日总消耗：**¥0.000000**", "上次可用："} {
				if !strings.Contains(messages[0], expectedText) {
					t.Errorf("第 %d 轮消费报告缺少 %q: %s", i+1, expectedText, messages[0])
				}
			}
		} else if strings.Contains(messages[0], "📉 消耗") || strings.Contains(messages[0], "当日总消耗") || strings.Contains(messages[0], "上次可用") {
			t.Errorf("第 %d 轮没有消费，不应展示消费明细: %s", i+1, messages[0])
		}
		currentTime = currentTime.Add(10 * time.Minute)
	}
}

func TestFailureUsesLastSuccessfulSnapshot(t *testing.T) {
	t.Parallel()
	api := &sequenceAPI{steps: []apiStep{
		{balance: model.Balance{AvailableMicros: 10_000_000}}, {err: errors.New("HTTP 500")},
		{balance: model.Balance{AvailableMicros: 8_000_000}},
	}}
	service, _ := newIntegrationService(t, api)
	first, err := service.CheckAll(t.Context())
	if err != nil || first[0].Err != nil {
		t.Fatalf("首次查询失败: %v, %+v", err, first)
	}
	failed, err := service.CheckAll(t.Context())
	if err != nil || failed[0].Err == nil || len(failed[0].Balances) != 0 {
		t.Fatalf("失败轮次不应生成快照: %+v, %v", failed, err)
	}
	third, err := service.CheckAll(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	previous := third[0].Balances[0].Previous
	if previous == nil || previous.Balance.AvailableMicros != 10_000_000 || third[0].Balances[0].Change() != model.ChangeConsumption {
		t.Fatalf("失败后应与最近成功快照比较: %+v", third[0])
	}
}

func TestBuildMessagesUsesUSDExchangeRate(t *testing.T) {
	t.Parallel()
	result := model.AccountResult{
		AccountID: 1,
		Platform:  model.PlatformDeepSeek,
		Name:      "美元账号",
		Balances: []model.BalanceResult{{
			Currency: model.CurrencyUSD,
			Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 4_000_000}},
		}},
	}
	normal := BuildMessages(model.PlatformDeepSeek, []model.AccountResult{result}, time.Now(), 10_000_000, 3_000_000, model.ConsumptionSummary{})[0]
	if !strings.Contains(normal, "🟢 正常") || !strings.Contains(normal, "可用余额合计：**¥12.000000**") {
		t.Fatalf("折算余额高于预警线时不应预警: %s", normal)
	}
	low := BuildMessages(model.PlatformDeepSeek, []model.AccountResult{result}, time.Now(), 10_000_000, 2_000_000, model.ConsumptionSummary{})[0]
	if !strings.Contains(low, "🟡 余额不足") || !strings.Contains(low, "可用余额合计：**¥8.000000**") {
		t.Fatalf("USD 折算后应触发低余额预警: %s", low)
	}
}

func TestBuildMessagesRoundsLowThresholdUp(t *testing.T) {
	t.Parallel()
	for _, testCase := range []struct {
		name   string
		micros int64
		want   string
	}{
		{name: "零", micros: 0, want: "¥0.00"},
		{name: "整数", micros: 400_000_000, want: "¥400.00"},
		{name: "不足一分向上取整", micros: 400_000_001, want: "¥400.01"},
		{name: "接近一分仍向上取整", micros: 400_009_999, want: "¥400.01"},
		{name: "整分不变", micros: 400_010_000, want: "¥400.01"},
		{name: "超过一分继续向上取整", micros: 400_010_001, want: "¥400.02"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			message := BuildMessages(model.PlatformKimi, nil, time.Now(), testCase.micros, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})[0]
			if !strings.Contains(message, "> 低余额预警线："+testCase.want+"\n") {
				t.Fatalf("预警线格式错误，期望 %s: %s", testCase.want, message)
			}
		})
	}
}

func TestReportSplitsWithoutBreakingAccountBlocks(t *testing.T) {
	t.Parallel()
	results := make([]model.AccountResult, 80)
	for i := range results {
		results[i] = model.AccountResult{
			AccountID: int64(i + 1),
			Platform:  model.PlatformKimi,
			Name:      "生产账号",
			Balances: []model.BalanceResult{{
				Currency: model.CurrencyCNY,
				Current: &model.Snapshot{Balance: model.Balance{
					AvailableMicros: 49_588_940,
					VoucherMicros:   46_588_930,
					CashMicros:      3_000_010,
				}},
				Previous: &model.Snapshot{
					CheckedAt: time.Now(),
					Balance:   model.Balance{AvailableMicros: 50_000_000},
				},
			}},
		}
	}
	messages := BuildMessages(model.PlatformKimi, results, time.Now(), 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})
	if len(messages) < 2 {
		t.Fatal("大量账号应自动拆分企业微信消息")
	}
	for _, message := range messages {
		if len(message) > wecom.MaxMarkdownBytes || !utf8.ValidString(message) {
			t.Fatalf("消息长度或 UTF-8 无效: %d", len(message))
		}
	}
	if !strings.Contains(messages[len(messages)-1], "### 消耗统计（北京时间）") {
		t.Fatal("最后一条消息必须包含消耗统计")
	}
	for i := range results {
		heading := fmt.Sprintf("### #%d ", i+1)
		count := 0
		for _, message := range messages {
			count += strings.Count(message, heading)
		}
		if count != 1 {
			t.Fatalf("账号 #%d 的完整块出现 %d 次", i+1, count)
		}
	}
}

func TestReportEscapesTextAndShowsUnavailable(t *testing.T) {
	t.Parallel()
	unavailable := false
	result := model.AccountResult{
		AccountID:   1,
		Platform:    model.PlatformDeepSeek,
		Name:        "生产 <主账号>",
		Remark:      "A `B`\n第二行",
		UsedKeyName: "sk-abcd****0123",
		Balances: []model.BalanceResult{{
			Currency: model.CurrencyUSD,
			Current: &model.Snapshot{
				IsAvailable: &unavailable,
				Balance:     model.Balance{AvailableMicros: 50_000_000},
			},
		}},
	}
	message := BuildMessages(model.PlatformDeepSeek, []model.AccountResult{result}, time.Now(), 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})[0]
	for _, expected := range []string{"生产 &lt;主账号&gt;", "A 'B' 第二行", "⛔ 平台不可用", "可用余额：**¥350.000000**"} {
		if !strings.Contains(message, expected) {
			t.Errorf("报告缺少 %q: %s", expected, message)
		}
	}
	if strings.Contains(message, "<主账号>") || strings.Contains(message, "`B`") {
		t.Fatalf("账号文本未转义: %s", message)
	}

	result.Balances = nil
	result.Err = errors.New("<font color=\"warning\">`bad`\nnext")
	result.Today = map[model.Currency]int64{model.CurrencyUSD: 1_230_000}
	message = BuildMessages(model.PlatformDeepSeek, []model.AccountResult{result}, time.Now(), 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})[0]
	if strings.Contains(message, "<font color=\"warning\">'bad'") || strings.Contains(message, "`bad`") || !strings.Contains(message, "&lt;font") {
		t.Fatalf("API 错误未转义: %s", message)
	}
	if !strings.Contains(message, "> 当日总消耗：**¥8.610000**") {
		t.Fatalf("本轮失败不应隐藏当天消耗: %s", message)
	}
}
