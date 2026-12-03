package store

import (
	"bytes"
	"maps"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
)

func TestConsoleIncludesMissingSamplesAndLastSuccessfulBalance(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	day := time.Date(2025, 1, 3, 0, 0, 0, 0, config.CST())
	first, err := db.AddTokenWithRemark(ctx, "sk-demo****1234", "  主账号 ", []byte{1}, []byte{1}, day.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.AddToken(ctx, first.Name, []byte{2}, []byte{2}, day.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	sample := func(at time.Time, balance int64) {
		t.Helper()
		if _, err := db.RecordSuccess(ctx, first.AccountID, &first.ID, at, cnyBatch(model.Balance{
			AvailableMicros: balance,
			CashMicros:      balance,
		})); err != nil {
			t.Fatal(err)
		}
	}
	sample(day.Add(-time.Minute), 100)
	sample(day, 90)
	sample(day.Add(time.Hour), 120)
	sample(day.Add(2*time.Hour), 115)
	firstSuccessAt := day.AddDate(0, 0, 1)
	sample(firstSuccessAt, 115)
	failureAt := firstSuccessAt.Add(time.Minute)
	if err := db.RecordFailure(ctx, first.AccountID, &first.ID, failureAt, "HTTP 503"); err != nil {
		t.Fatal(err)
	}
	rows, err := db.DailyConsumption(ctx, model.PlatformKimi, day, day.AddDate(0, 0, 3))
	if err != nil || len(rows) != 6 {
		t.Fatalf("daily rows = %+v, err = %v", rows, err)
	}
	if rows[0].Date != "2025-01-05" || rows[0].ConsumptionMicros != nil || rows[1].ConsumptionMicros != nil {
		t.Fatalf("无采样日不应展示为已知零消耗: %+v", rows[:2])
	}
	if rows[2].Date != "2025-01-04" || rows[2].ConsumptionMicros == nil || *rows[2].ConsumptionMicros != 0 {
		t.Fatalf("已采样而余额未变的日期应为零: %+v", rows[2])
	}
	if rows[4].AccountID != first.AccountID || rows[4].Currency != model.CurrencyCNY || rows[4].Remark != "主账号" ||
		rows[4].ConsumptionMicros == nil || *rows[4].ConsumptionMicros != 15 {
		t.Fatalf("跨午夜与补充后的消耗统计错误: %+v", rows[4])
	}
	if rows[5].AccountID != second.AccountID || rows[5].ConsumptionMicros != nil {
		t.Fatalf("同名待采集账号不应合并: %+v", rows[5])
	}
	before, err := db.DailyConsumption(ctx, model.PlatformKimi, day.AddDate(0, 0, -2), day)
	if err != nil || len(before) != 1 || before[0].AccountID != first.AccountID {
		t.Fatalf("不应列出注册日之前的账号: %+v, %v", before, err)
	}
	latest, err := db.LatestAccounts(ctx, model.PlatformKimi)
	if err != nil || len(latest) != 2 {
		t.Fatalf("latest = %+v, err = %v", latest, err)
	}
	got := latest[0]
	if got.Account.ID != first.AccountID || got.CheckedAt == nil || !got.CheckedAt.Equal(failureAt) || got.Error != "HTTP 503" || len(got.Balances) != 1 {
		t.Fatalf("失败尝试应保留最近错误和成功余额: %+v", got)
	}
	lastBalance := got.Balances[0]
	if lastBalance.Currency != model.CurrencyCNY || lastBalance.BalanceAt == nil || !lastBalance.BalanceAt.Equal(firstSuccessAt) ||
		lastBalance.AvailableMicros == nil || *lastBalance.AvailableMicros != 115 {
		t.Fatalf("失败尝试应保留上次成功余额及对应时间: %+v", lastBalance)
	}
	if latest[1].Account.ID != second.AccountID || latest[1].CheckedAt != nil || len(latest[1].Balances) != 0 {
		t.Fatalf("新账号应待采集: %+v", latest[1])
	}
	if !latest[0].Account.MonitoringEnabled || !latest[1].Account.MonitoringEnabled {
		t.Fatalf("概览应包含默认开启的查询状态: %+v", latest)
	}

	overview, err := db.Overview(ctx, model.PlatformKimi, day, failureAt)
	if err != nil || len(overview.Accounts) != 2 || overview.Notification != nil {
		t.Fatalf("账号概览读取失败: %+v, %v", overview, err)
	}
	wantConsumption := map[ConsumptionKey]int64{{
		AccountID: first.AccountID,
		Currency:  model.CurrencyCNY,
	}: 15}
	if !maps.Equal(overview.Consumption, wantConsumption) {
		t.Fatalf("账号概览消耗 = %v，期望 %v", overview.Consumption, wantConsumption)
	}
}

func TestNotificationPreviewAndWebhookSetting(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	preview, err := db.LatestNotification(ctx, model.PlatformKimi)
	if err != nil || preview != nil {
		t.Fatalf("初始预览 = %+v, %v", preview, err)
	}
	for _, value := range [][]byte{{1, 2}, {3, 4}, nil} {
		if err := db.SetWebhookOverride(ctx, value); err != nil {
			t.Fatal(err)
		}
		got, err := db.WebhookOverride(ctx)
		if err != nil || !bytes.Equal(got, value) {
			t.Fatalf("WebHook 覆盖配置 = %v, %v", got, err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, input := range []struct {
		platform    model.Platform
		batch       string
		part, total int
		text        string
		sentAt      time.Time
	}{
		{model.PlatformKimi, "one", 1, 1, "旧报告", now.Add(-time.Hour)},
		{model.PlatformKimi, "two", 1, 3, "# 第一条", now},
		{model.PlatformKimi, "two", 2, 3, "第二条", now},
		{model.PlatformDeepSeek, "deepseek-latest", 1, 1, "# DeepSeek 报告", now.Add(time.Hour)},
	} {
		if err := db.RecordNotificationPart(ctx, input.platform, input.batch, input.part, input.total, input.text, input.sentAt); err != nil {
			t.Fatal(err)
		}
	}
	preview, err = db.LatestNotification(ctx, model.PlatformKimi)
	if err != nil || preview == nil || preview.Text != "# 第一条\n\n第二条" || preview.Total != 3 || preview.Delivered != 2 || !preview.SentAt.Equal(now) {
		t.Fatalf("Kimi 部分送达后的预览 = %+v, %v", preview, err)
	}
	deepSeekPreview, err := db.LatestNotification(ctx, model.PlatformDeepSeek)
	if err != nil || deepSeekPreview == nil || deepSeekPreview.Text != "# DeepSeek 报告" || deepSeekPreview.Total != 1 ||
		deepSeekPreview.Delivered != 1 || !deepSeekPreview.SentAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("DeepSeek 通知应按平台隔离: %+v, %v", deepSeekPreview, err)
	}
}
