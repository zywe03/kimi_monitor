package store

import (
	"errors"
	"maps"
	"strconv"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
)

func TestRecordSuccessStoresOneSnapshotSetForAccountWithMultipleKeys(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	now := time.Date(2026, 11, 25, 1, 0, 0, 0, time.UTC)
	account, err := db.CreateAccount(ctx, model.PlatformKimi, "共享账号", "", now)
	if err != nil {
		t.Fatal(err)
	}
	firstKey, err := db.AddKey(ctx, account.ID, "sk-first****0000", "", []byte("shared-hash-1"), []byte("shared-cipher-1"), now)
	if err != nil {
		t.Fatal(err)
	}
	secondKey, err := db.AddKey(ctx, account.ID, "sk-second****0000", "", []byte("shared-hash-2"), []byte("shared-cipher-2"), now)
	if err != nil {
		t.Fatal(err)
	}

	// 一轮采集可以依次尝试多个 Key，但成功后只为账号写一套快照。
	previous, err := db.RecordSuccess(ctx, account.ID, &secondKey.ID, now.Add(time.Minute), model.BalanceBatch{
		Balances: []model.CurrencyBalance{{
			Currency: model.CurrencyCNY,
			Balance: model.Balance{
				AvailableMicros: 88,
				VoucherMicros:   8,
				CashMicros:      80,
			},
		}},
		IsAvailable: new(true),
	})
	if err != nil || len(previous) != 1 || previous[model.CurrencyCNY] != nil {
		t.Fatalf("多 Key 账号首次记录失败: previous=%+v, err=%v", previous, err)
	}
	var records []balanceRecord
	if err := db.db.WithContext(ctx).Where("account_id = ?", account.ID).Order("id").Find(&records).Error; err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].SourceKeyID == nil || *records[0].SourceKeyID != secondKey.ID ||
		records[0].Currency == nil || *records[0].Currency != string(model.CurrencyCNY) {
		t.Fatalf("同账号一轮查询应只写一套快照并记录实际来源 Key: %+v", records)
	}
	latest, err := db.LatestAccounts(ctx, model.PlatformKimi)
	if err != nil || len(latest) != 1 || len(latest[0].Account.Keys) != 2 || len(latest[0].Balances) != 1 {
		t.Fatalf("多 Key 不应复制账号或余额概览: %+v, %v", latest, err)
	}
	if latest[0].Account.Keys[0].ID != firstKey.ID || latest[0].Account.Keys[1].ID != secondKey.ID {
		t.Fatalf("账号 Key 列表错误: %+v", latest[0].Account.Keys)
	}
}

func TestConsumptionIsolatedByCurrency(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	day := time.Date(2026, 11, 26, 0, 0, 0, 0, config.CST())
	account, err := db.CreateAccount(ctx, model.PlatformKimi, "多币种账号", "", day.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	key, err := db.AddKey(ctx, account.ID, "sk-multi****0000", "", []byte("currency-hash"), []byte("currency-cipher"), day)
	if err != nil {
		t.Fatal(err)
	}
	batch := func(cny, usd int64) model.BalanceBatch {
		return model.BalanceBatch{Balances: []model.CurrencyBalance{
			{
				Currency: model.CurrencyCNY,
				Balance:  model.Balance{AvailableMicros: cny},
			},
			{
				Currency: model.CurrencyUSD,
				Balance:  model.Balance{AvailableMicros: usd},
			},
		}}
	}
	if _, err := db.RecordSuccess(ctx, account.ID, &key.ID, day, batch(100, 1_000)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSuccess(ctx, account.ID, &key.ID, day.Add(time.Hour), batch(90, 990)); err != nil {
		t.Fatal(err)
	}
	previous, err := db.RecordSuccess(ctx, account.ID, &key.ID, day.Add(2*time.Hour), batch(95, 970))
	if err != nil {
		t.Fatal(err)
	}
	if previous[model.CurrencyCNY] == nil || previous[model.CurrencyCNY].Balance.AvailableMicros != 90 ||
		previous[model.CurrencyUSD] == nil || previous[model.CurrencyUSD].Balance.AvailableMicros != 990 {
		t.Fatalf("上次快照应按币种分别读取: %+v", previous)
	}

	consumption, err := db.SumConsumptionByAccount(ctx, model.PlatformKimi, day, day.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want := map[ConsumptionKey]int64{
		{
			AccountID: account.ID,
			Currency:  model.CurrencyCNY,
		}: 10,
		{
			AccountID: account.ID,
			Currency:  model.CurrencyUSD,
		}: 30,
	}
	if !maps.Equal(consumption, want) {
		t.Fatalf("CNY/USD 消耗不应混算: got=%v want=%v", consumption, want)
	}
	daily, err := db.DailyConsumption(ctx, model.PlatformKimi, day, day.AddDate(0, 0, 1))
	if err != nil || len(daily) != 2 {
		t.Fatalf("每日消耗应按币种拆行: %+v, %v", daily, err)
	}
	for index, currency := range []model.Currency{model.CurrencyCNY, model.CurrencyUSD} {
		if daily[index].AccountID != account.ID || daily[index].Currency != currency || daily[index].ConsumptionMicros == nil ||
			*daily[index].ConsumptionMicros != want[ConsumptionKey{
				AccountID: account.ID,
				Currency:  currency,
			}] {
			t.Fatalf("每日多币种行错误: row=%+v currency=%s", daily[index], currency)
		}
	}
}

func TestMoveAndMergePreserveHistoricalAccountIDs(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	now := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	source, err := db.CreateAccount(ctx, model.PlatformKimi, "源账号", "", now)
	if err != nil {
		t.Fatal(err)
	}
	target, err := db.CreateAccount(ctx, model.PlatformKimi, "目标账号", "", now)
	if err != nil {
		t.Fatal(err)
	}
	movingKey, err := db.AddKey(ctx, source.ID, "sk-moving****0000", "", []byte("moving-hash"), []byte("moving-cipher"), now)
	if err != nil {
		t.Fatal(err)
	}
	remainingKey, err := db.AddKey(ctx, source.ID, "sk-remaining****0000", "", []byte("remaining-hash"), []byte("remaining-cipher"), now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSuccess(ctx, source.ID, &movingKey.ID, now.Add(time.Minute), cnyBatch(model.Balance{AvailableMicros: 100})); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSuccess(ctx, source.ID, &movingKey.ID, now.Add(2*time.Minute), cnyBatch(model.Balance{AvailableMicros: 90})); err != nil {
		t.Fatal(err)
	}
	var before []balanceRecord
	if err := db.db.WithContext(ctx).Where("account_id = ?", source.ID).Order("id").Find(&before).Error; err != nil || len(before) != 2 {
		t.Fatalf("读取移动前历史失败: %+v, %v", before, err)
	}

	if err := db.MoveToken(ctx, movingKey.ID, target.ID); err != nil {
		t.Fatal(err)
	}
	previous, err := db.RecordSuccess(ctx, target.ID, &movingKey.ID, now.Add(3*time.Minute), cnyBatch(model.Balance{AvailableMicros: 80}))
	if err != nil || previous[model.CurrencyCNY] != nil {
		t.Fatalf("移动 Key 不应把源账号历史作为目标账号前驱: previous=%+v, err=%v", previous, err)
	}
	if err := db.MergeAccounts(ctx, source.ID, target.ID, now.Add(4*time.Minute)); err != nil {
		t.Fatal(err)
	}

	var merged accountRecord
	if err := db.db.WithContext(ctx).Take(&merged, source.ID).Error; err != nil {
		t.Fatal(err)
	}
	if merged.ArchivedAt == nil || merged.MonitoringEnabled || merged.MergedIntoAccountID == nil || *merged.MergedIntoAccountID != target.ID {
		t.Fatalf("归并应归档源账号并记录目标账号: %+v", merged)
	}
	targetAccount, err := db.GetAccount(ctx, target.ID)
	if err != nil || len(targetAccount.Keys) != 2 {
		t.Fatalf("移动和归并后目标账号应有两个活跃 Key: %+v, %v", targetAccount, err)
	}
	gotKeyIDs := map[int64]bool{
		targetAccount.Keys[0].ID: true,
		targetAccount.Keys[1].ID: true,
	}
	if !gotKeyIDs[movingKey.ID] || !gotKeyIDs[remainingKey.ID] {
		t.Fatalf("目标账号 Key 列表错误: %+v", targetAccount.Keys)
	}

	var after []balanceRecord
	if err := db.db.WithContext(ctx).Where("id IN ?", []int64{before[0].ID, before[1].ID}).Order("id").Find(&after).Error; err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 || after[0].AccountID != source.ID || after[1].AccountID != source.ID {
		t.Fatalf("移动或归并不得重写历史 account_id: before=%+v after=%+v", before, after)
	}
	var targetRecords []balanceRecord
	if err := db.db.WithContext(ctx).Where("account_id = ?", target.ID).Find(&targetRecords).Error; err != nil || len(targetRecords) != 1 {
		t.Fatalf("目标账号只应拥有移动后新快照: %+v, %v", targetRecords, err)
	}
	consumption, err := db.SumConsumptionByAccount(ctx, model.PlatformKimi, now, now.Add(4*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	want := map[ConsumptionKey]int64{{
		AccountID: source.ID,
		Currency:  model.CurrencyCNY,
	}: 10}
	if !maps.Equal(consumption, want) {
		t.Fatalf("历史消耗应继续归属源账号: got=%v want=%v", consumption, want)
	}
}

func TestArchivedAccountHasNoFutureDailyRows(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, config.CST())
	account, err := db.CreateAccount(ctx, model.PlatformKimi, "归档账号", "", day)
	if err != nil {
		t.Fatal(err)
	}
	key, err := db.AddKey(ctx, account.ID, "sk-archive****0000", "", []byte("archive-hash"), []byte("archive-cipher"), day)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSuccess(ctx, account.ID, &key.ID, day.Add(time.Hour), cnyBatch(model.Balance{AvailableMicros: 100})); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordSuccess(ctx, account.ID, &key.ID, day.AddDate(0, 0, 1).Add(time.Hour), cnyBatch(model.Balance{AvailableMicros: 90})); err != nil {
		t.Fatal(err)
	}
	if err := db.ArchiveAccount(ctx, account.ID, day.AddDate(0, 0, 1).Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}

	rows, err := db.DailyConsumption(ctx, model.PlatformKimi, day, day.AddDate(0, 0, 5))
	if err != nil || len(rows) != 2 {
		t.Fatalf("归档后不应生成未来每日空行: %+v, %v", rows, err)
	}
	if rows[0].Date != "2026-01-02" || rows[0].AccountID != account.ID || rows[0].Currency != model.CurrencyCNY ||
		rows[0].ConsumptionMicros == nil || *rows[0].ConsumptionMicros != 10 || rows[1].Date != "2026-01-01" {
		t.Fatalf("归档日及之前的每日历史错误: %+v", rows)
	}
	var archivedKey tokenRecord
	if err := db.db.WithContext(ctx).Take(&archivedKey, key.ID).Error; err != nil {
		t.Fatal(err)
	}
	if archivedKey.ArchivedAt == nil || archivedKey.MonitoringEnabled || archivedKey.TokenCiphertext != nil {
		t.Fatalf("归档账号应归档 Key 并清除密文: %+v", archivedKey)
	}
	var historyCount int64
	if err := db.db.WithContext(ctx).Model(&balanceRecord{}).Where("account_id = ?", account.ID).Count(&historyCount).Error; err != nil || historyCount != 2 {
		t.Fatalf("归档账号不应删除历史: count=%d, err=%v", historyCount, err)
	}
	if _, err := db.RecordSuccess(ctx, account.ID, nil, day.AddDate(0, 0, 2), cnyBatch(model.Balance{AvailableMicros: 80})); !errors.Is(err, model.ErrStaleResult) {
		t.Fatalf("归档账号不应再写入新快照: %v", err)
	}
}

func TestRemoveTokenArchivesKeyAndPreservesHistory(t *testing.T) {
	t.Parallel()
	db, ctx := openTestStore(t), t.Context()
	now := time.Date(2026, 11, 28, 1, 0, 0, 0, time.UTC)
	account, err := db.CreateAccount(ctx, model.PlatformKimi, "删除 Key 账号", "", now)
	if err != nil {
		t.Fatal(err)
	}
	key, err := db.AddKey(ctx, account.ID, "sk-remove****0000", "", []byte("remove-hash"), []byte("remove-cipher"), now)
	if err != nil {
		t.Fatal(err)
	}
	for index, available := range []int64{100, 90} {
		if _, err := db.RecordSuccess(ctx, account.ID, &key.ID, now.Add(time.Duration(index+1)*time.Minute), cnyBatch(model.Balance{AvailableMicros: available})); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.RemoveToken(ctx, strconv.FormatInt(key.ID, 10)); err != nil {
		t.Fatal(err)
	}
	var archived tokenRecord
	if err := db.db.WithContext(ctx).Take(&archived, key.ID).Error; err != nil {
		t.Fatal(err)
	}
	if archived.ArchivedAt == nil || archived.MonitoringEnabled || archived.TokenCiphertext != nil {
		t.Fatalf("删除 Key 应仅归档并清除密文: %+v", archived)
	}
	var history []balanceRecord
	if err := db.db.WithContext(ctx).Where("account_id = ?", account.ID).Order("id").Find(&history).Error; err != nil || len(history) != 2 {
		t.Fatalf("删除 Key 不应删除历史: %+v, %v", history, err)
	}
	for _, record := range history {
		if record.SourceKeyID == nil || *record.SourceKeyID != key.ID {
			t.Fatalf("归档 Key 后历史来源不应改变: %+v", record)
		}
	}
	consumption, err := db.SumConsumptionByAccount(ctx, model.PlatformKimi, now, now.Add(2*time.Minute))
	if err != nil || !maps.Equal(consumption, map[ConsumptionKey]int64{{
		AccountID: account.ID,
		Currency:  model.CurrencyCNY,
	}: 10}) {
		t.Fatalf("归档 Key 后历史消耗应保留: %+v, %v", consumption, err)
	}
}
