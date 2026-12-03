package monitor

import (
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/store"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
)

func TestCheckAllSkipsPausedAccounts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	api := &recordingAPI{calls: make(map[string]int)}
	service, database := newIntegrationService(t, api)
	const plaintext = "sk-abcdefghijklmnop12345678"

	firstRound, err := service.CheckAll(ctx)
	if err != nil || len(firstRound) != 1 || api.callCount(plaintext) != 1 {
		t.Fatalf("首轮采集错误: results=%+v, calls=%d, err=%v", firstRound, api.callCount(plaintext), err)
	}
	before, err := database.LatestAccounts(ctx, model.PlatformKimi)
	if err != nil || len(before) != 1 || before[0].CheckedAt == nil {
		t.Fatalf("读取首轮采集时间失败: %+v, %v", before, err)
	}
	if err := database.SetAccountMonitoring(ctx, firstRound[0].AccountID, false); err != nil {
		t.Fatal(err)
	}
	pausedRound, err := service.CheckAll(ctx)
	if err != nil || len(pausedRound) != 0 || api.callCount(plaintext) != 1 {
		t.Fatalf("暂停后不应调用额度 API: results=%+v, calls=%d, err=%v", pausedRound, api.callCount(plaintext), err)
	}
	after, err := database.LatestAccounts(ctx, model.PlatformKimi)
	if err != nil || len(after) != 1 || after[0].Account.MonitoringEnabled || after[0].Error != "" ||
		after[0].CheckedAt == nil || !after[0].CheckedAt.Equal(*before[0].CheckedAt) {
		t.Fatalf("暂停不应生成失败记录: before=%+v, after=%+v, err=%v", before[0], after, err)
	}
	if err := database.SetAccountMonitoring(ctx, firstRound[0].AccountID, true); err != nil {
		t.Fatal(err)
	}
	resumedRound, err := service.CheckAll(ctx)
	if err != nil || len(resumedRound) != 1 || api.callCount(plaintext) != 2 {
		t.Fatalf("恢复后应重新采集: results=%+v, calls=%d, err=%v", resumedRound, api.callCount(plaintext), err)
	}
}

func TestNewRoundReadsAccountsFromIndependentManagementConnection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dsn := testdb.DSN(t)
	runningStore, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer runningStore.Close()
	managementStore, err := store.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer managementStore.Close()
	cipher := testCipher(t)
	addToken := func(plaintext string) model.Token {
		t.Helper()
		name, err := secrets.MaskToken(plaintext)
		if err != nil {
			t.Fatal(err)
		}
		ciphertext, err := cipher.Encrypt(plaintext)
		if err != nil {
			t.Fatal(err)
		}
		token, err := managementStore.AddToken(ctx, name, cipher.Digest(plaintext), ciphertext, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	first := addToken("sk-firsttoken1234567890")
	api := &recordingAPI{calls: make(map[string]int)}
	service := &Service{
		Store:       runningStore,
		Clients:     map[model.Platform]BalanceClient{model.PlatformKimi: api},
		Cipher:      cipher,
		MaxParallel: 2,
	}
	firstRound, err := service.CheckAll(ctx)
	if err != nil || len(firstRound) != 1 || firstRound[0].AccountID != first.AccountID {
		t.Fatalf("第一轮账号列表错误: %+v, %v", firstRound, err)
	}

	second := addToken("sk-secondtoken1234567890")
	secondRound, err := service.CheckAll(ctx)
	if err != nil || len(secondRound) != 2 || secondRound[0].AccountID != first.AccountID || secondRound[1].AccountID != second.AccountID {
		t.Fatalf("第二轮未读取新账号: %+v, %v", secondRound, err)
	}
	if api.callCount("sk-firsttoken1234567890") != 2 || api.callCount("sk-secondtoken1234567890") != 1 {
		t.Fatalf("查询次数错误: %+v", api.calls)
	}

	if err := managementStore.ArchiveAccount(ctx, first.AccountID, time.Now()); err != nil {
		t.Fatal(err)
	}
	thirdRound, err := service.CheckAll(ctx)
	if err != nil || len(thirdRound) != 1 || thirdRound[0].AccountID != second.AccountID {
		t.Fatalf("第三轮未反映账号归档: %+v, %v", thirdRound, err)
	}
	if api.callCount("sk-firsttoken1234567890") != 2 || api.callCount("sk-secondtoken1234567890") != 2 {
		t.Fatalf("归档后查询次数错误: %+v", api.calls)
	}
}
