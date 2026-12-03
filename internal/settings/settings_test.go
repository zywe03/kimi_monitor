package settings

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/config"
)

type stubStore struct {
	values  map[string]string
	saveErr error
	saves   int
}

func (s *stubStore) RuntimeSettings(context.Context) (map[string]string, error) {
	return maps.Clone(s.values), nil
}

func (s *stubStore) SaveRuntimeSettings(_ context.Context, values map[string]string) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.saves++
	s.values = maps.Clone(values)
	return nil
}

func (s *stubStore) ClearRuntimeSettings(context.Context) error {
	clear(s.values)
	return nil
}

func testConfig(t *testing.T) config.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := "database:\n  dsn: postgres://localhost/test\nmonitor:\n  interval: 10m\n  low_balance: 5\n  concurrency: 2\n  usd_cny_rate: 6.5\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestManagerDatabaseOverrideSaveAndClear(t *testing.T) {
	t.Parallel()
	store := &stubStore{values: map[string]string{config.SettingLowBalance: "0"}}
	manager, err := NewManager(t.Context(), store, testConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	current := manager.Current()
	if current.Interval != 10*time.Minute || current.Concurrency != 2 || current.LowBalanceMicros != 0 || current.USDToCNYMicros != 6_500_000 {
		t.Fatalf("逐项兜底错误: %+v", current)
	}
	if current.IntervalSource != SourceConfig || current.LowBalanceSource != SourceDatabase || current.USDToCNYSource != SourceConfig {
		t.Fatalf("配置来源错误: %+v", current)
	}

	saved, err := manager.Save(t.Context(), 60, "12.5", 6, "7.25")
	if err != nil {
		t.Fatal(err)
	}
	if saved.Interval != time.Minute || saved.LowBalanceMicros != 12_500_000 || saved.Concurrency != 6 || saved.USDToCNYMicros != 7_250_000 {
		t.Fatalf("保存后快照错误: %+v", saved)
	}
	if store.values[config.SettingInterval] != "1m0s" || store.values[config.SettingUSDToCNY] != "7.250000" || store.saves != 1 {
		t.Fatalf("数据库值错误: %+v", store.values)
	}
	select {
	case <-manager.Updates():
	default:
		t.Fatal("保存后应唤醒调度器")
	}

	store.values[config.SettingInterval] = "invalid"
	if err := manager.Reload(t.Context()); err == nil {
		t.Fatal("非法外部数据库值应返回错误")
	}
	if manager.Current().Interval != time.Minute {
		t.Fatal("非法值不应覆盖最后良好快照")
	}
	store.values[config.SettingInterval] = "1m0s"
	store.values[config.SettingUSDToCNY] = "0"
	if err := manager.Reload(t.Context()); err == nil {
		t.Fatal("零汇率外部数据库值应返回错误")
	}
	if manager.Current().USDToCNYMicros != 7_250_000 {
		t.Fatal("非法汇率不应覆盖最后良好快照")
	}
	delete(store.values, config.SettingUSDToCNY)
	if _, err := manager.Save(t.Context(), 0, "12.5", 6, "7.25"); err == nil {
		t.Fatal("零间隔应被拒绝")
	}
	if _, err := manager.Save(t.Context(), 60, "12.5", 6, "0"); err == nil {
		t.Fatal("零汇率应被拒绝")
	}
	store.saveErr = errors.New("write failed")
	if _, err := manager.Save(t.Context(), 120, "12.5", 6, "7.25"); err == nil {
		t.Fatal("数据库保存失败应返回错误")
	}
	if manager.Current().Interval != time.Minute {
		t.Fatal("保存失败不应改变当前快照")
	}

	cleared, err := manager.Clear(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if cleared.Interval != 10*time.Minute || cleared.LowBalanceMicros != 5_000_000 || cleared.Concurrency != 2 || cleared.USDToCNYMicros != 6_500_000 {
		t.Fatalf("清除后未恢复 YAML: %+v", cleared)
	}
}
