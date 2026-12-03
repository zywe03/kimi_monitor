package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

type accountRecord struct {
	ID                  int64  `gorm:"primaryKey;autoIncrement"`
	Platform            string `gorm:"not null;uniqueIndex:idx_accounts_platform_name,where:archived_at IS NULL,priority:1"`
	Name                string `gorm:"not null;uniqueIndex:idx_accounts_platform_name,where:archived_at IS NULL,priority:2"`
	Remark              string `gorm:"not null;default:''"`
	CreatedAt           int64  `gorm:"not null"`
	MonitoringEnabled   bool   `gorm:"not null;default:true"`
	ArchivedAt          *int64
	MergedIntoAccountID *int64
}

func (accountRecord) TableName() string { return "accounts" }

type tokenRecord struct {
	ID                int64  `gorm:"primaryKey;autoIncrement"`
	AccountID         int64  `gorm:"not null;index"`
	Name              string `gorm:"not null"`
	TokenHash         []byte `gorm:"not null;uniqueIndex"`
	TokenCiphertext   []byte
	Remark            string `gorm:"not null;default:''"`
	CreatedAt         int64  `gorm:"not null"`
	MonitoringEnabled bool   `gorm:"not null;default:true"`
	ArchivedAt        *int64
	Account           *accountRecord `gorm:"foreignKey:AccountID;constraint:OnUpdate:RESTRICT,OnDelete:RESTRICT"`
}

func (tokenRecord) TableName() string { return "tokens" }

type balanceRecord struct {
	ID              int64   `gorm:"primaryKey;autoIncrement;index:idx_balance_records_latest_success,where:error = '',sort:desc,priority:3;index:idx_balance_records_latest,sort:desc,priority:2"`
	AccountID       int64   `gorm:"not null;index:idx_balance_records_latest_success,where:error = '',priority:1;index:idx_balance_records_latest,priority:1"`
	SourceKeyID     *int64  `gorm:"index"`
	CheckedAt       int64   `gorm:"not null;index:idx_balance_records_checked_at"`
	Currency        *string `gorm:"index:idx_balance_records_latest_success,where:error = '',priority:2"`
	AvailableMicros *int64
	VoucherMicros   *int64
	CashMicros      *int64
	SpentMicros     *int64
	IsAvailable     *bool
	Error           string         `gorm:"not null;default:''"`
	Account         *accountRecord `gorm:"foreignKey:AccountID;constraint:OnUpdate:RESTRICT,OnDelete:RESTRICT"`
	SourceKey       *tokenRecord   `gorm:"foreignKey:SourceKeyID;constraint:OnUpdate:RESTRICT,OnDelete:SET NULL"`
}

func (balanceRecord) TableName() string { return "balance_records" }

// Store 使用 GORM 将账号、凭据密文和查询记录持久化到 PostgreSQL。
type Store struct {
	db *gorm.DB
}

// Open 连接 PostgreSQL。老库的账号回填只能由一次性 SQL 手工完成。
func Open(ctx context.Context, dsn string) (*Store, error) {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil, fmt.Errorf("PostgreSQL DSN 不能为空")
	}
	gormDB, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger:         gormlogger.Default.LogMode(gormlogger.Silent),
		TranslateError: true,
	})
	if err != nil {
		if _, ok := errors.AsType[*pgconn.ParseConfigError](err); ok {
			return nil, errors.New("解析 database.dsn 失败，请检查连接串格式及 URL 转义")
		}
		return nil, fmt.Errorf("打开 PostgreSQL 失败: %w", err)
	}
	sqlDB, err := gormDB.DB()
	if err != nil {
		return nil, fmt.Errorf("获取 PostgreSQL 连接失败: %w", err)
	}
	closeOnError := func(err error) (*Store, error) {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := sqlDB.PingContext(ctx); err != nil {
		return closeOnError(fmt.Errorf("连接 PostgreSQL 失败: %w", err))
	}
	needsMigration, err := needsManualMigration(ctx, gormDB)
	if err != nil {
		return closeOnError(err)
	}
	if needsMigration {
		return closeOnError(errors.New("检测到旧版单平台数据库，请先备份、停服，按 Token ID 分组后手工执行 scripts/migrate_to_multi_platform_grouped.sql；程序不会自动回填账号历史"))
	}
	if err := gormDB.WithContext(ctx).AutoMigrate(
		&accountRecord{}, &tokenRecord{}, &balanceRecord{}, &webhookSetting{}, &notificationPart{}, &runtimeSetting{},
	); err != nil {
		return closeOnError(fmt.Errorf("迁移数据库结构失败: %w", err))
	}
	// 手工迁移脚本创建的 CHECK 约束不在 GORM 管理范围，需在此放宽以允许 glm。
	if err := gormDB.WithContext(ctx).Exec(`DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'accounts'::regclass AND conname = 'chk_accounts_platform') THEN
			ALTER TABLE accounts DROP CONSTRAINT chk_accounts_platform,
				ADD CONSTRAINT chk_accounts_supported_platform CHECK (platform IN ('kimi', 'deepseek', 'glm'));
		END IF;
	END $$`).Error; err != nil {
		return closeOnError(fmt.Errorf("迁移账号平台约束失败: %w", err))
	}
	return &Store{db: gormDB}, nil
}

func needsManualMigration(ctx context.Context, db *gorm.DB) (bool, error) {
	var tokensExists bool
	if err := db.WithContext(ctx).Raw(`SELECT to_regclass('tokens') IS NOT NULL`).Scan(&tokensExists).Error; err != nil {
		return false, fmt.Errorf("检查 tokens 表失败: %w", err)
	}
	if !tokensExists {
		return false, nil
	}
	var ready bool
	if err := db.WithContext(ctx).Raw(`SELECT to_regclass('accounts') IS NOT NULL AND EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'tokens' AND column_name = 'account_id'
	)`).Scan(&ready).Error; err != nil {
		return false, fmt.Errorf("检查账号迁移状态失败: %w", err)
	}
	return !ready, nil
}

func (s *Store) Close() error {
	sqlDB, err := s.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

func lockActiveAccount(tx *gorm.DB, accountID int64, sourceKeyID *int64) error {
	var account accountRecord
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account, accountID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ErrStaleResult
		}
		return fmt.Errorf("锁定账号失败: %w", err)
	}
	if account.ArchivedAt != nil {
		return model.ErrStaleResult
	}
	if sourceKeyID == nil {
		return nil
	}
	var key tokenRecord
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&key, *sourceKeyID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.ErrStaleResult
		}
		return fmt.Errorf("锁定来源 Key 失败: %w", err)
	}
	if key.AccountID != accountID || key.ArchivedAt != nil || !key.MonitoringEnabled {
		return model.ErrStaleResult
	}
	return nil
}

// RecordSuccess 在同一事务中锁定账号、读取各币种上次成功快照并保存完整结果。
func (s *Store) RecordSuccess(ctx context.Context, accountID int64, sourceKeyID *int64, checkedAt time.Time, batch model.BalanceBatch) (map[model.Currency]*model.Snapshot, error) {
	if len(batch.Balances) == 0 {
		return nil, errors.New("成功结果至少需要一个币种余额")
	}
	balances := slices.Clone(batch.Balances)
	slices.SortFunc(balances, func(a, b model.CurrencyBalance) int { return strings.Compare(string(a.Currency), string(b.Currency)) })
	seen := make(map[model.Currency]bool, len(balances))
	for _, item := range balances {
		if _, err := model.ParseCurrency(string(item.Currency)); err != nil {
			return nil, err
		}
		if seen[item.Currency] {
			return nil, fmt.Errorf("币种 %s 重复", item.Currency)
		}
		seen[item.Currency] = true
	}

	previous := make(map[model.Currency]*model.Snapshot, len(balances))
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockActiveAccount(tx, accountID, sourceKeyID); err != nil {
			return err
		}
		for _, item := range balances {
			before, err := latestSuccess(tx, accountID, item.Currency)
			if err != nil {
				return err
			}
			previous[item.Currency] = before
			currency := string(item.Currency)
			record := balanceRecord{
				AccountID:       accountID,
				SourceKeyID:     sourceKeyID,
				CheckedAt:       checkedAt.UTC().UnixMilli(),
				Currency:        &currency,
				AvailableMicros: new(item.Balance.AvailableMicros),
				VoucherMicros:   new(item.Balance.VoucherMicros),
				CashMicros:      new(item.Balance.CashMicros),
				SpentMicros:     new(item.Balance.SpentMicros),
				IsAvailable:     batch.IsAvailable,
			}
			if err := tx.Create(&record).Error; err != nil {
				return fmt.Errorf("保存余额快照失败: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return previous, nil
}

func latestSuccess(tx *gorm.DB, accountID int64, currency model.Currency) (*model.Snapshot, error) {
	var record balanceRecord
	err := tx.Where("account_id = ? AND currency = ? AND error = ''", accountID, string(currency)).Order("id DESC").Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取上一次成功快照失败: %w", err)
	}
	return snapshotFromRecord(record)
}

func snapshotFromRecord(record balanceRecord) (*model.Snapshot, error) {
	if record.AvailableMicros == nil || record.VoucherMicros == nil || record.CashMicros == nil || record.Currency == nil {
		return nil, fmt.Errorf("上一次成功快照缺少余额或币种字段")
	}
	currency, err := model.ParseCurrency(*record.Currency)
	if err != nil {
		return nil, err
	}
	spent := int64(0)
	if record.SpentMicros != nil {
		spent = *record.SpentMicros
	}
	return &model.Snapshot{
		ID:          record.ID,
		AccountID:   record.AccountID,
		SourceKeyID: record.SourceKeyID,
		CheckedAt:   time.UnixMilli(record.CheckedAt).UTC(),
		Currency:    currency,
		Balance: model.Balance{
			AvailableMicros: *record.AvailableMicros,
			VoucherMicros:   *record.VoucherMicros,
			CashMicros:      *record.CashMicros,
			SpentMicros:     spent,
		},
		IsAvailable: record.IsAvailable,
	}, nil
}

// RecordFailure 保存账号级查询异常；空余额确保异常不会被当成 0 余额。
func (s *Store) RecordFailure(ctx context.Context, accountID int64, sourceKeyID *int64, checkedAt time.Time, message string) error {
	message = strings.TrimSpace(message)
	if utf8.RuneCountInString(message) > 1000 {
		runes := []rune(message)
		message = string(runes[:1000])
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockActiveAccount(tx, accountID, sourceKeyID); err != nil {
			return err
		}
		record := balanceRecord{
			AccountID:   accountID,
			SourceKeyID: sourceKeyID,
			CheckedAt:   checkedAt.UTC().UnixMilli(),
			Error:       message,
		}
		if err := tx.Create(&record).Error; err != nil {
			return fmt.Errorf("保存查询异常失败: %w", err)
		}
		return nil
	})
}

// 区间只限制当前记录；前驱必须属于同一账号和同一币种，可位于区间开始前。
func snapshotChangesFor(platform model.Platform) string {
	consumed := "greatest(previous_record.available_micros::numeric - current_record.available_micros, 0)"
	// GLM 余额受信用额度影响，消耗只能取累计消费增量；缺前驱时返回 NULL 以区别于 0。
	if platform == model.PlatformGLM {
		consumed = `CASE WHEN current_record.spent_micros IS NULL OR previous_record.spent_micros IS NULL THEN NULL
		ELSE greatest(current_record.spent_micros::numeric - previous_record.spent_micros, 0) END`
	}
	return `SELECT current_record.account_id, current_record.currency, current_record.checked_at,
	` + consumed + ` AS consumed
FROM balance_records AS current_record
LEFT JOIN LATERAL (
	SELECT previous_record.available_micros, previous_record.spent_micros
	FROM balance_records AS previous_record
	WHERE previous_record.account_id = current_record.account_id
		AND previous_record.currency = current_record.currency
		AND previous_record.error = ''
		AND previous_record.id < current_record.id
	ORDER BY previous_record.id DESC
	LIMIT 1
) AS previous_record ON TRUE
WHERE current_record.error = ''
	AND current_record.checked_at >= ?
	AND current_record.checked_at <= ?`
}

// ConsumptionKey 防止账号或币种之间的消耗混合。
type ConsumptionKey struct {
	AccountID int64
	Currency  model.Currency
}

func (s *Store) SumConsumptionByAccount(ctx context.Context, platform model.Platform, start, end time.Time) (map[ConsumptionKey]int64, error) {
	// GLM 需要保留 0 值（已采集且无增量），与缺少累计值前驱的 NULL 区分。
	condition := "consumed > 0"
	if platform == model.PlatformGLM {
		condition = "consumed IS NOT NULL"
	}
	query := `SELECT changes.account_id, changes.currency, sum(consumed)::bigint AS consumption_micros FROM (` + snapshotChangesFor(platform) + `
	) changes JOIN accounts ON accounts.id = changes.account_id
	WHERE accounts.platform = ? AND ` + condition + ` GROUP BY changes.account_id, changes.currency`
	var rows []struct {
		AccountID         int64          `gorm:"column:account_id"`
		Currency          model.Currency `gorm:"column:currency"`
		ConsumptionMicros int64          `gorm:"column:consumption_micros"`
	}
	if err := s.db.WithContext(ctx).Raw(query, start.UTC().UnixMilli(), end.UTC().UnixMilli(), string(platform)).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("按账号汇总消耗失败: %w", err)
	}
	totals := make(map[ConsumptionKey]int64, len(rows))
	for _, row := range rows {
		totals[ConsumptionKey{
			AccountID: row.AccountID,
			Currency:  row.Currency,
		}] = row.ConsumptionMicros
	}
	return totals, nil
}
