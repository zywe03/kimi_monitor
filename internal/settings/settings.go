// Package settings 统一管理 YAML 兜底和数据库覆盖的运行参数。
package settings

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
)

const (
	SourceDatabase = "database"
	SourceConfig   = "config"
)

type Snapshot struct {
	Interval          time.Duration
	LowBalanceMicros  int64
	Concurrency       int
	USDToCNYMicros    int64
	IntervalSource    string
	LowBalanceSource  string
	ConcurrencySource string
	USDToCNYSource    string
}

type Store interface {
	RuntimeSettings(ctx context.Context) (map[string]string, error)
	SaveRuntimeSettings(ctx context.Context, values map[string]string) error
	ClearRuntimeSettings(ctx context.Context) error
}

type Manager struct {
	store    Store
	fallback Snapshot
	current  atomic.Pointer[Snapshot]
	updates  chan struct{}
	mu       sync.Mutex
}

func NewManager(ctx context.Context, store Store, cfg config.Config) (*Manager, error) {
	manager := &Manager{
		store: store,
		fallback: Snapshot{
			Interval:          cfg.Monitor.Interval.Duration,
			LowBalanceMicros:  cfg.LowBalanceMicros(),
			Concurrency:       cfg.Monitor.Concurrency,
			USDToCNYMicros:    cfg.USDToCNYMicros(),
			IntervalSource:    SourceConfig,
			LowBalanceSource:  SourceConfig,
			ConcurrencySource: SourceConfig,
			USDToCNYSource:    SourceConfig,
		},
		updates: make(chan struct{}, 1),
	}
	manager.current.Store(new(manager.fallback))
	if err := manager.Reload(ctx); err != nil {
		return nil, err
	}
	return manager, nil
}

func (m *Manager) Current() Snapshot { return *m.current.Load() }

func (m *Manager) Updates() <-chan struct{} { return m.updates }

// Reload 保留最后一份良好快照；只有完整读取和校验成功才发布新值。
func (m *Manager) Reload(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.reloadLocked(ctx)
	return err
}

func (m *Manager) reloadLocked(ctx context.Context) (Snapshot, error) {
	values, err := m.store.RuntimeSettings(ctx)
	if err != nil {
		return m.Current(), err
	}
	snapshot, err := m.resolve(values)
	if err != nil {
		return m.Current(), err
	}
	m.current.Store(&snapshot)
	return snapshot, nil
}

func (m *Manager) resolve(values map[string]string) (Snapshot, error) {
	snapshot := m.fallback
	if value, ok := values[config.SettingInterval]; ok {
		interval, err := time.ParseDuration(value)
		if err != nil || interval <= 0 {
			return Snapshot{}, errors.New("数据库 monitor.interval 必须是大于 0 的 duration")
		}
		snapshot.Interval = interval
		snapshot.IntervalSource = SourceDatabase
	}
	if value, ok := values[config.SettingLowBalance]; ok {
		micros, err := model.ParseMicros(value)
		if err != nil || micros < 0 {
			return Snapshot{}, errors.New("数据库 monitor.low_balance 必须是非负、最多六位小数的金额")
		}
		snapshot.LowBalanceMicros = micros
		snapshot.LowBalanceSource = SourceDatabase
	}
	if value, ok := values[config.SettingConcurrency]; ok {
		concurrency, err := strconv.Atoi(value)
		if err != nil || concurrency <= 0 {
			return Snapshot{}, errors.New("数据库 monitor.concurrency 必须是正整数")
		}
		snapshot.Concurrency = concurrency
		snapshot.ConcurrencySource = SourceDatabase
	}
	if value, ok := values[config.SettingUSDToCNY]; ok {
		micros, err := model.ParseMicros(value)
		if err != nil || micros <= 0 {
			return Snapshot{}, errors.New("数据库 monitor.usd_cny_rate 必须是大于 0、最多六位小数的汇率")
		}
		snapshot.USDToCNYMicros = micros
		snapshot.USDToCNYSource = SourceDatabase
	}
	return snapshot, nil
}

func (m *Manager) Save(ctx context.Context, intervalSeconds int64, lowBalance string, concurrency int, usdToCNY string) (Snapshot, error) {
	const maxDurationSeconds = int64((time.Duration(1<<63 - 1)) / time.Second)
	if intervalSeconds <= 0 || intervalSeconds > maxDurationSeconds {
		return m.Current(), errors.New("interval_seconds 必须是大于 0 的有效秒数")
	}
	micros, err := model.ParseMicros(lowBalance)
	if err != nil || micros < 0 {
		return m.Current(), errors.New("low_balance 必须是非负、最多六位小数的金额")
	}
	if concurrency <= 0 {
		return m.Current(), errors.New("concurrency 必须是正整数")
	}
	rateMicros, err := model.ParseMicros(usdToCNY)
	if err != nil || rateMicros <= 0 {
		return m.Current(), errors.New("usd_cny_rate 必须是大于 0、最多六位小数的汇率")
	}
	values := map[string]string{
		config.SettingInterval:    (time.Duration(intervalSeconds) * time.Second).String(),
		config.SettingLowBalance:  model.Decimal(micros),
		config.SettingConcurrency: strconv.Itoa(concurrency),
		config.SettingUSDToCNY:    model.Decimal(rateMicros),
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.SaveRuntimeSettings(ctx, values); err != nil {
		return m.Current(), err
	}
	snapshot, err := m.reloadLocked(ctx)
	if err != nil {
		return m.Current(), err
	}
	m.notify()
	return snapshot, nil
}

func (m *Manager) Clear(ctx context.Context) (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.ClearRuntimeSettings(ctx); err != nil {
		return m.Current(), err
	}
	m.current.Store(new(m.fallback))
	m.notify()
	return m.fallback, nil
}

func (m *Manager) notify() {
	select {
	case m.updates <- struct{}{}:
	default:
	}
}
