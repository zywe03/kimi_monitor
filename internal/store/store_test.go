package store

import (
	"errors"
	"maps"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	database, err := Open(t.Context(), testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	return database
}

func cnyBatch(balance model.Balance) model.BalanceBatch {
	return model.BalanceBatch{Balances: []model.CurrencyBalance{{
		Currency: model.CurrencyCNY,
		Balance:  balance,
	}}}
}

func groupedMigrationScript(t *testing.T, values string) string {
	t.Helper()
	data, err := os.ReadFile("../../scripts/migrate_to_multi_platform_grouped.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	const insert = "INSERT INTO migration_account_groups (account_id, token_ids)"
	start := strings.Index(text, insert)
	end := strings.Index(text, ";\n\n-- 前置检查")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("未找到分组 SQL 的配置块")
	}
	return text[:start] + insert + "\nVALUES\n    " + values + ";" + text[end+1:]
}

func TestTokenDeduplicationAndNameCollision(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	database := openTestStore(t)
	now := time.Now()
	first, err := database.AddToken(ctx, "sk-abcd****5678", []byte("hash-1"), []byte("cipher-1"), now)
	if err != nil {
		t.Fatal(err)
	}
	if first.ID <= 0 || first.AccountID <= 0 || first.Platform != model.PlatformKimi {
		t.Fatalf("旧 AddToken 入口应返回带账号归属的 Kimi Key: %+v", first)
	}
	account, err := database.GetAccount(ctx, first.AccountID)
	if err != nil || account.Platform != model.PlatformKimi || len(account.Keys) != 1 || account.Keys[0].ID != first.ID {
		t.Fatalf("旧 AddToken 入口应创建单 Key Kimi 账号: %+v, %v", account, err)
	}
	if _, err := database.AddToken(ctx, first.Name, []byte("hash-1"), []byte("cipher-2"), now); !errors.Is(err, ErrDuplicateToken) {
		t.Errorf("重复令牌错误 = %v，期望 ErrDuplicateToken", err)
	}
	// 打码碰撞不等于令牌重复，应允许添加并通过 ID 管理。
	if _, err := database.AddToken(ctx, first.Name, []byte("hash-2"), []byte("cipher-3"), now); err != nil {
		t.Fatalf("不同令牌仅名称碰撞时不应被误判重复: %v", err)
	}
	if _, err := database.RemoveToken(ctx, first.Name); !errors.Is(err, ErrAmbiguousToken) {
		t.Fatalf("名称碰撞时删除错误 = %v，期望 ErrAmbiguousToken", err)
	}
	if _, err := database.SetTokenRemark(ctx, first.Name, "生产环境"); !errors.Is(err, ErrAmbiguousToken) {
		t.Fatalf("名称碰撞时设置备注错误 = %v，期望 ErrAmbiguousToken", err)
	}
	if _, err := database.RemoveToken(ctx, strconv.FormatInt(first.ID, 10)); err != nil {
		t.Fatalf("按 ID 删除失败: %v", err)
	}
	tokens, err := database.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].ID == first.ID {
		t.Fatalf("删除后的令牌列表不符合预期: %+v", tokens)
	}
	var archived tokenRecord
	if err := database.db.WithContext(ctx).Take(&archived, first.ID).Error; err != nil {
		t.Fatal(err)
	}
	if archived.ArchivedAt == nil || archived.MonitoringEnabled || archived.TokenCiphertext != nil {
		t.Fatalf("删除 Key 应归档并清除密文，而不是物理删除: %+v", archived)
	}
}

func TestTokenRemark(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	database := openTestStore(t)
	token, err := database.AddToken(ctx, "sk-abcd****5678", []byte("hash"), []byte("cipher"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if token.Remark != "" {
		t.Fatalf("新令牌备注应为空，实际 = %q", token.Remark)
	}

	updated, err := database.SetTokenRemark(ctx, strconv.FormatInt(token.ID, 10), "  生产环境主账号  ")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Remark != "生产环境主账号" {
		t.Fatalf("设置后的备注 = %q", updated.Remark)
	}
	tokens, err := database.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].Remark != "生产环境主账号" {
		t.Fatalf("备注未持久化: %+v", tokens)
	}

	updated, err = database.SetTokenRemark(ctx, token.Name, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Remark != "" {
		t.Fatalf("空白备注应清除已有内容，实际 = %q", updated.Remark)
	}
	if _, err := database.SetTokenRemark(ctx, "999", "备注"); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("不存在的令牌设置备注错误 = %v，期望 ErrTokenNotFound", err)
	}
}

func TestTokenMonitoringSetting(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	database := openTestStore(t)
	token, err := database.AddToken(ctx, "sk-abcd****5678", []byte("hash"), []byte("cipher"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !token.MonitoringEnabled {
		t.Fatal("新令牌应默认开启额度查询")
	}

	updated, err := database.SetTokenMonitoring(ctx, strconv.FormatInt(token.ID, 10), false)
	if err != nil || updated.MonitoringEnabled {
		t.Fatalf("暂停令牌查询失败: %+v, %v", updated, err)
	}
	tokens, err := database.ListTokens(ctx)
	if err != nil || len(tokens) != 1 || tokens[0].MonitoringEnabled {
		t.Fatalf("暂停状态未持久化: %+v, %v", tokens, err)
	}
	updated, err = database.SetTokenMonitoring(ctx, token.Name, true)
	if err != nil || !updated.MonitoringEnabled {
		t.Fatalf("恢复令牌查询失败: %+v, %v", updated, err)
	}
	if _, err := database.SetTokenMonitoring(ctx, "999", false); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("不存在的令牌设置查询状态错误 = %v，期望 ErrTokenNotFound", err)
	}
}

func TestOpenInitializesFreshDatabase(t *testing.T) {
	t.Parallel()
	database := openTestStore(t)
	account, err := database.CreateAccount(t.Context(), model.PlatformKimi, "全新账号", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	key, err := database.AddKey(t.Context(), account.ID, "sk-fresh****0000", "", []byte("fresh-hash"), []byte("fresh-cipher"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got, err := database.GetAccount(t.Context(), account.ID)
	if err != nil || len(got.Keys) != 1 || got.Keys[0].ID != key.ID {
		t.Fatalf("全新库 AutoMigrate 后账号或 Key 不可用: %+v, %v", got, err)
	}
}

func TestOpenMigratesLegacyTokensTable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := testdb.DSN(t)
	legacy, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Exec(`
		CREATE TABLE tokens (
			id BIGSERIAL PRIMARY KEY,
			name TEXT NOT NULL,
			token_hash BYTEA NOT NULL,
			token_ciphertext BYTEA NOT NULL,
			remark TEXT NOT NULL DEFAULT '',
			created_at BIGINT NOT NULL,
			monitoring_enabled BOOLEAN NOT NULL DEFAULT true
		);
		CREATE UNIQUE INDEX idx_tokens_token_hash ON tokens (token_hash);
		CREATE TABLE balance_records (
			id BIGSERIAL PRIMARY KEY,
			token_id BIGINT NOT NULL,
			checked_at BIGINT NOT NULL,
			available_micros BIGINT,
			voucher_micros BIGINT,
			cash_micros BIGINT,
			error TEXT NOT NULL DEFAULT '',
			CONSTRAINT fk_balance_records_token FOREIGN KEY (token_id) REFERENCES tokens(id) ON DELETE CASCADE
		);
		CREATE INDEX idx_balance_records_latest_success ON balance_records (token_id, id DESC) WHERE error = '';
		CREATE INDEX idx_balance_records_latest ON balance_records (token_id, id DESC);
		CREATE INDEX idx_balance_records_checked_at ON balance_records (checked_at);
		CREATE TABLE webhook_settings (
			id INTEGER PRIMARY KEY,
			ciphertext BYTEA NOT NULL
		);
		CREATE TABLE notification_parts (
			id BIGSERIAL PRIMARY KEY,
			batch TEXT NOT NULL,
			part INTEGER NOT NULL,
			total INTEGER NOT NULL,
			sent_at TIMESTAMPTZ NOT NULL,
			content TEXT NOT NULL
		);
		CREATE UNIQUE INDEX idx_notification_batch_part ON notification_parts (batch, part);
	`).Error; err != nil {
		t.Fatal(err)
	}
	legacySQLDB, err := legacy.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacySQLDB.Close() })

	createdAt := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	firstAt := createdAt.Add(time.Hour)
	secondAt := firstAt.Add(10 * time.Minute)
	failureAt := secondAt.Add(10 * time.Minute)
	lastSuccessAt := failureAt.Add(10 * time.Minute)
	if err := legacy.Exec(
		"INSERT INTO tokens(id, name, token_hash, token_ciphertext, remark, created_at, monitoring_enabled) VALUES (7, ?, ?, ?, ?, ?, true)",
		"sk-abcd****5678", []byte("hash"), []byte("cipher"), "旧备注", createdAt.UnixMilli(),
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := legacy.Exec(`
		INSERT INTO balance_records(id, token_id, checked_at, available_micros, voucher_micros, cash_micros, error) VALUES
			(101, 7, ?, 50000000, 20000000, 30000000, ''),
			(102, 7, ?, 40000000, 15000000, 25000000, ''),
			(103, 7, ?, NULL, NULL, NULL, 'HTTP 401'),
			(104, 7, ?, 35000000, 10000000, 20000000, '')`,
		firstAt.UnixMilli(), secondAt.UnixMilli(), failureAt.UnixMilli(), lastSuccessAt.UnixMilli(),
	).Error; err != nil {
		t.Fatal(err)
	}
	notificationAt := createdAt.Add(2 * time.Hour)
	if err := legacy.Exec(
		"INSERT INTO notification_parts(id, batch, part, total, sent_at, content) VALUES (1, 'legacy', 1, 1, ?, '旧通知')",
		notificationAt,
	).Error; err != nil {
		t.Fatal(err)
	}
	if err := legacy.Exec("INSERT INTO webhook_settings(id, ciphertext) VALUES (1, ?)", []byte("legacy-webhook")).Error; err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"SELECT setval(pg_get_serial_sequence('tokens', 'id'), 7, true)",
		"SELECT setval(pg_get_serial_sequence('balance_records', 'id'), 104, true)",
		"SELECT setval(pg_get_serial_sequence('notification_parts', 'id'), 1, true)",
	} {
		if err := legacy.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	if database, err := Open(ctx, dsn); err == nil || database != nil {
		if database != nil {
			_ = database.Close()
		}
		t.Fatalf("未手工迁移的旧库不应由 Open 自动迁移: store=%v, err=%v", database, err)
	} else if !strings.Contains(err.Error(), "手工执行") {
		t.Fatalf("旧库错误应提示手工迁移: %v", err)
	}
	script := groupedMigrationScript(t, "(7, ARRAY[7]::bigint[])")
	if err := legacy.Exec(script).Error; err != nil {
		t.Fatalf("执行多平台手工迁移脚本失败: %v", err)
	}
	if err := legacySQLDB.Close(); err != nil {
		t.Fatal(err)
	}

	database, err := Open(ctx, dsn)
	if err != nil {
		t.Fatalf("手工 SQL 后打开旧库并 AutoMigrate 失败: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	tokens, err := database.ListTokens(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 1 || tokens[0].ID != 7 || tokens[0].AccountID != 7 || tokens[0].Platform != model.PlatformKimi ||
		tokens[0].Name != "sk-abcd****5678" || tokens[0].Remark != "旧备注" || !tokens[0].MonitoringEnabled ||
		!tokens[0].CreatedAt.Equal(createdAt) || string(tokens[0].Ciphertext) != "cipher" {
		t.Fatalf("旧令牌迁移后数据错误: %+v", tokens)
	}
	account, err := database.GetAccount(ctx, 7)
	if err != nil || account.ID != 7 || account.Name != "Kimi 账号 #7" || account.Remark != "旧备注" || len(account.Keys) != 1 {
		t.Fatalf("旧账号回填错误: %+v, %v", account, err)
	}

	latest, err := database.LatestAccounts(ctx, model.PlatformKimi)
	if err != nil || len(latest) != 1 || len(latest[0].Balances) != 1 {
		t.Fatalf("读取迁移后的最近快照失败: %+v, %v", latest, err)
	}
	balance := latest[0].Balances[0]
	if latest[0].CheckedAt == nil || !latest[0].CheckedAt.Equal(lastSuccessAt) || balance.Currency != model.CurrencyCNY ||
		balance.BalanceAt == nil || !balance.BalanceAt.Equal(lastSuccessAt) || balance.AvailableMicros == nil ||
		*balance.AvailableMicros != 35_000_000 || balance.VoucherMicros == nil || *balance.VoucherMicros != 10_000_000 ||
		balance.CashMicros == nil || *balance.CashMicros != 20_000_000 || balance.IsAvailable != nil {
		t.Fatalf("迁移后的金额、时间或币种错误: account=%+v balance=%+v", latest[0], balance)
	}
	consumption, err := database.SumConsumptionByAccount(ctx, model.PlatformKimi, firstAt, lastSuccessAt)
	if err != nil {
		t.Fatal(err)
	}
	wantConsumption := map[ConsumptionKey]int64{{
		AccountID: 7,
		Currency:  model.CurrencyCNY,
	}: 15_000_000}
	if !maps.Equal(consumption, wantConsumption) {
		t.Fatalf("迁移后的历史消耗 = %v，期望 %v", consumption, wantConsumption)
	}

	previous, err := database.RecordSuccess(ctx, 7, &tokens[0].ID, lastSuccessAt.Add(10*time.Minute), cnyBatch(model.Balance{
		AvailableMicros: 30_000_000,
		VoucherMicros:   5_000_000,
		CashMicros:      15_000_000,
	}))
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot := previous[model.CurrencyCNY]
	if oldSnapshot == nil || oldSnapshot.ID != 104 || oldSnapshot.AccountID != 7 || oldSnapshot.SourceKeyID == nil ||
		*oldSnapshot.SourceKeyID != 7 || !oldSnapshot.CheckedAt.Equal(lastSuccessAt) ||
		oldSnapshot.Balance != (model.Balance{
			AvailableMicros: 35_000_000,
			VoucherMicros:   10_000_000,
			CashMicros:      20_000_000,
		}) {
		t.Fatalf("迁移后未沿用旧快照 ID、金额和时间: %+v", oldSnapshot)
	}
	if _, err := database.SetTokenRemark(ctx, "7", "迁移后备注"); err != nil {
		t.Fatalf("迁移后设置备注失败: %v", err)
	}
	webhook, err := database.WebhookOverride(ctx)
	if err != nil || string(webhook) != "legacy-webhook" {
		t.Fatalf("旧 Webhook 配置未保留: %q, %v", webhook, err)
	}
	notification, err := database.LatestNotification(ctx, model.PlatformKimi)
	if err != nil || notification == nil || notification.Text != "旧通知" || !notification.SentAt.Equal(notificationAt) {
		t.Fatalf("旧通知迁移错误: %+v, %v", notification, err)
	}
	deepSeekNotification, err := database.LatestNotification(ctx, model.PlatformDeepSeek)
	if err != nil || deepSeekNotification != nil {
		t.Fatalf("旧 Kimi 通知不应泄漏到 DeepSeek: %+v, %v", deepSeekNotification, err)
	}
}

func TestFailureDoesNotBreakSuccessfulHistory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	database := openTestStore(t)
	token, err := database.AddToken(ctx, "sk-abcd****5678", []byte("hash"), []byte("cipher"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	firstTime := time.Date(2026, 11, 18, 1, 0, 0, 0, time.UTC)
	firstBalance := model.Balance{
		AvailableMicros: 50_000_000,
		VoucherMicros:   20_000_000,
		CashMicros:      30_000_000,
	}
	previous, err := database.RecordSuccess(ctx, token.AccountID, &token.ID, firstTime, cnyBatch(firstBalance))
	if err != nil {
		t.Fatal(err)
	}
	if len(previous) != 1 || previous[model.CurrencyCNY] != nil {
		t.Fatalf("首次成功查询不应有上一次快照: %+v", previous)
	}
	secondTime := firstTime.Add(10 * time.Minute)
	secondBalance := model.Balance{AvailableMicros: 40_000_000}
	previous, err = database.RecordSuccess(ctx, token.AccountID, &token.ID, secondTime, cnyBatch(secondBalance))
	if err != nil {
		t.Fatal(err)
	}
	if previous[model.CurrencyCNY] == nil || previous[model.CurrencyCNY].Balance.AvailableMicros != firstBalance.AvailableMicros {
		t.Fatalf("第二次查询的上一次快照错误: %+v", previous)
	}
	if err := database.RecordFailure(ctx, token.AccountID, &token.ID, secondTime.Add(10*time.Minute), "HTTP 401"); err != nil {
		t.Fatal(err)
	}
	thirdTime := secondTime.Add(20 * time.Minute)
	thirdBalance := model.Balance{AvailableMicros: 35_000_000}
	previous, err = database.RecordSuccess(ctx, token.AccountID, &token.ID, thirdTime, cnyBatch(thirdBalance))
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot := previous[model.CurrencyCNY]
	if oldSnapshot == nil || !oldSnapshot.CheckedAt.Equal(secondTime) || oldSnapshot.Balance.AvailableMicros != secondBalance.AvailableMicros {
		t.Fatalf("异常记录不应被当作 0 余额或上一次成功记录: %+v", previous)
	}
}

func TestConsumptionSurvivesReopenAndUsesBeijingDayBoundaries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := testdb.DSN(t)
	database, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if database != nil {
			_ = database.Close()
		}
	})
	firstToken, err := database.AddToken(ctx, "sk-abcd****5678", []byte("consumption-hash-1"), []byte("cipher-1"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	secondToken, err := database.AddToken(ctx, "sk-wxyz****9012", []byte("consumption-hash-2"), []byte("cipher-2"), time.Now())
	if err != nil {
		t.Fatal(err)
	}

	yesterdayStart := time.Date(2026, 11, 23, 0, 0, 0, 0, config.CST())
	todayStart := yesterdayStart.AddDate(0, 0, 1)
	record := func(token model.Token, checkedAt time.Time, available int64) {
		t.Helper()
		if _, err := database.RecordSuccess(ctx, token.AccountID, &token.ID, checkedAt, cnyBatch(model.Balance{AvailableMicros: available})); err != nil {
			t.Fatal(err)
		}
	}

	// 昨日消耗 10 元；今日跨午夜消耗 10 元，补充后再次消耗 10 元。
	record(firstToken, yesterdayStart, 110_000_000)
	record(firstToken, yesterdayStart.Add(23*time.Hour+50*time.Minute), 100_000_000)
	record(firstToken, todayStart.Add(10*time.Minute), 90_000_000)
	record(firstToken, todayStart.Add(20*time.Minute), 95_000_000)
	if err := database.RecordFailure(ctx, firstToken.AccountID, &firstToken.ID, todayStart.Add(25*time.Minute), "HTTP 500"); err != nil {
		t.Fatal(err)
	}
	record(firstToken, todayStart.Add(30*time.Minute), 85_000_000)

	// 昨日消耗 5 元；今日跨午夜消耗 5 元，截止时间后的消耗不应计入。
	record(secondToken, yesterdayStart.Add(10*time.Hour), 50_000_000)
	record(secondToken, yesterdayStart.Add(23*time.Hour), 45_000_000)
	record(secondToken, todayStart.Add(5*time.Minute), 40_000_000)
	record(secondToken, todayStart.Add(15*time.Minute), 40_000_000)
	record(secondToken, todayStart.Add(40*time.Minute), 30_000_000)

	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	database, err = Open(ctx, dsn)
	if err != nil {
		t.Fatalf("重新打开数据库失败: %v", err)
	}
	todayByAccount, err := database.SumConsumptionByAccount(ctx, model.PlatformKimi, todayStart, todayStart.Add(30*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	wantToday := map[ConsumptionKey]int64{
		{
			AccountID: firstToken.AccountID,
			Currency:  model.CurrencyCNY,
		}: 20_000_000,
		{
			AccountID: secondToken.AccountID,
			Currency:  model.CurrencyCNY,
		}: 5_000_000,
	}
	if !maps.Equal(todayByAccount, wantToday) {
		t.Fatalf("重开后各账号今日消耗 = %v，期望 %v", todayByAccount, wantToday)
	}
	yesterdayByAccount, err := database.SumConsumptionByAccount(ctx, model.PlatformKimi, yesterdayStart, todayStart.Add(-time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	wantYesterday := map[ConsumptionKey]int64{
		{
			AccountID: firstToken.AccountID,
			Currency:  model.CurrencyCNY,
		}: 10_000_000,
		{
			AccountID: secondToken.AccountID,
			Currency:  model.CurrencyCNY,
		}: 5_000_000,
	}
	if !maps.Equal(yesterdayByAccount, wantYesterday) {
		t.Fatalf("重开后各账号昨日消耗 = %v，期望 %v", yesterdayByAccount, wantYesterday)
	}
}

func TestSuccessfulHistorySurvivesReopen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := testdb.DSN(t)
	database, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if database != nil {
			_ = database.Close()
		}
	})
	token, err := database.AddToken(ctx, "sk-abcd****5678", []byte("hash"), []byte("cipher"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	firstTime := time.Date(2026, 11, 21, 1, 0, 0, 0, time.UTC)
	firstBalance := model.Balance{
		AvailableMicros: 50_000_000,
		VoucherMicros:   20_000_000,
		CashMicros:      30_000_000,
	}
	if previous, err := database.RecordSuccess(ctx, token.AccountID, &token.ID, firstTime, cnyBatch(firstBalance)); err != nil || previous[model.CurrencyCNY] != nil {
		t.Fatalf("首次查询记录错误: previous=%+v, err=%v", previous, err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}

	database, err = Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	previous, err := database.RecordSuccess(ctx, token.AccountID, &token.ID, firstTime.Add(10*time.Minute), cnyBatch(firstBalance))
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot := previous[model.CurrencyCNY]
	if oldSnapshot == nil || !oldSnapshot.CheckedAt.Equal(firstTime) || oldSnapshot.Balance != firstBalance {
		t.Fatalf("重新打开数据库后未恢复上一次成功快照: %+v", previous)
	}
}

func TestMalformedDSNDoesNotReachLogs(t *testing.T) {
	const marker = "test-private-dsn-marker"
	_, err := Open(t.Context(), "postgres://tester:"+marker+"@localhost/%zz")
	if err == nil || strings.Contains(err.Error(), marker) || !strings.Contains(err.Error(), "database.dsn") {
		t.Fatal("invalid DSN must identify the setting without echoing credentials")
	}
}

func TestGroupedMigrationUsesExplicitTokenGroups(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := testdb.DSN(t)
	legacy, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := legacy.Exec(`
		CREATE TABLE tokens (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL, token_hash BYTEA NOT NULL CONSTRAINT uni_tokens_token_hash UNIQUE,
			token_ciphertext BYTEA NOT NULL, remark TEXT NOT NULL DEFAULT '', created_at BIGINT NOT NULL,
			monitoring_enabled BOOLEAN NOT NULL DEFAULT TRUE);
		CREATE TABLE balance_records (id BIGSERIAL PRIMARY KEY, token_id BIGINT NOT NULL REFERENCES tokens(id) ON DELETE CASCADE,
			checked_at BIGINT NOT NULL, available_micros BIGINT, voucher_micros BIGINT, cash_micros BIGINT,
			error TEXT NOT NULL DEFAULT '');
		CREATE INDEX idx_balance_records_latest ON balance_records(token_id,id DESC);
		CREATE INDEX idx_balance_records_latest_success ON balance_records(token_id,id DESC) WHERE error='';
		CREATE TABLE notification_parts (id BIGSERIAL PRIMARY KEY, batch TEXT NOT NULL, part INT NOT NULL,
			total INT NOT NULL, sent_at TIMESTAMPTZ NOT NULL, content TEXT NOT NULL, UNIQUE(batch,part));
		INSERT INTO tokens(id,name,token_hash,token_ciphertext,remark,created_at,monitoring_enabled) VALUES
			(1,'sk-a','h1','c1','同账号主 Key',1000,TRUE),
			(2,'sk-b','h2','c2','另一账号',1001,TRUE),
			(3,'sk-c','h3','c3','同账号备用',1002,TRUE);
		INSERT INTO balance_records(id,token_id,checked_at,available_micros,voucher_micros,cash_micros,error) VALUES
			(1,1,10000,100000000,0,100000000,''), (2,3,10000,100000000,0,100000000,''),
			(3,2,10000,50000000,0,50000000,''), (4,1,20000,90000000,0,90000000,''),
			(5,3,20000,90000000,0,90000000,''), (6,2,20000,45000000,0,45000000,'');
	`).Error; err != nil {
		t.Fatal(err)
	}
	if err := legacy.Exec(groupedMigrationScript(t, "(1, ARRAY[1, 3]::bigint[]), (2, ARRAY[2]::bigint[])")).Error; err != nil {
		t.Fatalf("执行显式分组迁移失败: %v", err)
	}
	sqlDB, err := legacy.DB()
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	database, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	accounts, err := database.ListAccounts(ctx, new(model.PlatformKimi), false)
	if err != nil || len(accounts) != 2 || len(accounts[0].Keys) != 2 || len(accounts[1].Keys) != 1 {
		t.Fatalf("显式账号分组错误: %+v, %v", accounts, err)
	}
	consumption, err := database.SumConsumptionByAccount(ctx, model.PlatformKimi, time.UnixMilli(0), time.UnixMilli(30000))
	if err != nil {
		t.Fatal(err)
	}
	want := map[ConsumptionKey]int64{
		{
			AccountID: 1,
			Currency:  model.CurrencyCNY,
		}: 10_000_000,
		{
			AccountID: 2,
			Currency:  model.CurrencyCNY,
		}: 5_000_000,
	}
	if !maps.Equal(consumption, want) {
		t.Fatalf("同账号历史重复快照未被消除: got=%v want=%v", consumption, want)
	}
	var duplicates int
	if err := database.db.Raw("SELECT count(*) FROM balance_records WHERE error LIKE '历史同账号同轮重复快照%'").Scan(&duplicates).Error; err != nil || duplicates != 2 {
		t.Fatalf("应保留并标记两条重复快照: count=%d, err=%v", duplicates, err)
	}
}
