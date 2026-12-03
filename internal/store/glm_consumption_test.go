package store

import (
	"maps"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
)

func TestGLMConsumptionUsesSpentDelta(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, config.CST())
	nextDay := day.AddDate(0, 0, 1)

	glmAccount, err := db.CreateAccount(ctx, model.PlatformGLM, "GLM 账号", "", day)
	if err != nil {
		t.Fatal(err)
	}
	glmKey, err := db.AddKey(ctx, glmAccount.ID, "glm****0000", "", []byte("glm-hash"), []byte("glm-cipher"), day)
	if err != nil {
		t.Fatal(err)
	}
	recordGLM := func(at time.Time, available, spent int64) map[model.Currency]*model.Snapshot {
		t.Helper()
		previous, err := db.RecordSuccess(ctx, glmAccount.ID, &glmKey.ID, at, model.BalanceBatch{
			Balances: []model.CurrencyBalance{{
				Currency: model.CurrencyCNY,
				Balance: model.Balance{
					AvailableMicros: available,
					SpentMicros:     spent,
				},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return previous
	}

	recordGLM(day.Add(23*time.Hour), 50_000_000, 100_000_000)
	previous := recordGLM(nextDay.Add(time.Hour), 50_000_000, 130_000_000)
	if previous[model.CurrencyCNY] == nil || previous[model.CurrencyCNY].Balance.SpentMicros != 100_000_000 {
		t.Fatalf("GLM 累计消费未持久化: %+v", previous)
	}

	// 累计值首轮没有前驱，接入前的历史消费不得计入当日消耗。
	consumption, err := db.SumConsumptionByAccount(ctx, model.PlatformGLM, day, nextDay.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	wantGLM := map[ConsumptionKey]int64{{
		AccountID: glmAccount.ID,
		Currency:  model.CurrencyCNY,
	}: 30_000_000}
	if !maps.Equal(consumption, wantGLM) {
		t.Fatalf("GLM 消耗应按累计消费增量计算: got=%v want=%v", consumption, wantGLM)
	}
	daily, err := db.DailyConsumption(ctx, model.PlatformGLM, day, nextDay.AddDate(0, 0, 1))
	if err != nil || len(daily) != 2 {
		t.Fatalf("GLM 每日消耗应覆盖两天: %+v, %v", daily, err)
	}
	// 明细按日期倒序：daily[0] 为次日增量，daily[1] 为首日快照，无前驱故为空。
	if daily[0].Date != "2026-12-03" || daily[0].ConsumptionMicros == nil || *daily[0].ConsumptionMicros != 30_000_000 {
		t.Fatalf("GLM 次日消耗错误: %+v", daily[0])
	}
	if daily[1].Date != "2026-12-02" || daily[1].ConsumptionMicros != nil {
		t.Fatalf("GLM 首轮快照不应产生消耗: %+v", daily[1])
	}
}

func TestGLMUpgradesPreviouslyMigratedAccounts(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx := t.Context()
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.db.Exec(`ALTER TABLE accounts ADD CONSTRAINT chk_accounts_platform CHECK (platform IN ('kimi', 'deepseek'))`).Error; err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.CreateAccount(ctx, model.PlatformGLM, "GLM", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := db.db.Exec(`UPDATE accounts SET platform = 'invalid' WHERE platform = 'glm'`).Error; err == nil {
		t.Fatal("迁移不应移除平台约束")
	}
}

func TestGLMConsumptionDistinguishesUnknownAndZero(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	day := time.Date(2025, 1, 1, 0, 0, 0, 0, config.CST())
	account, err := db.CreateAccount(ctx, model.PlatformGLM, "GLM", "", day)
	if err != nil {
		t.Fatal(err)
	}
	key := ConsumptionKey{AccountID: account.ID, Currency: model.CurrencyCNY}
	record := func(at time.Time, spent int64) {
		t.Helper()
		if _, err := db.RecordSuccess(ctx, account.ID, nil, at, cnyBatch(model.Balance{AvailableMicros: 42_000_000, SpentMicros: spent})); err != nil {
			t.Fatal(err)
		}
	}
	check := func(start, end time.Time, want map[ConsumptionKey]int64) {
		t.Helper()
		got, err := db.SumConsumptionByAccount(ctx, model.PlatformGLM, start, end)
		if err != nil || !maps.Equal(got, want) {
			t.Fatalf("消耗 = %v, %v; want %v", got, err, want)
		}
	}
	record(day, 100_000_000)
	check(day, day, nil)
	if err := db.RecordFailure(ctx, account.ID, nil, day.Add(time.Minute), "查询失败"); err != nil {
		t.Fatal(err)
	}
	record(day.Add(2*time.Minute), 100_000_000)
	check(day, day.Add(2*time.Minute), map[ConsumptionKey]int64{key: 0})
	record(day.Add(3*time.Minute), 80_000_000)
	check(day.Add(3*time.Minute), day.Add(3*time.Minute), map[ConsumptionKey]int64{key: 0})
	record(day.Add(4*time.Minute), 90_000_000)
	check(day.Add(4*time.Minute), day.Add(4*time.Minute), map[ConsumptionKey]int64{key: 10_000_000})
}
