package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
)

type Overview struct {
	Accounts     []AccountOverview
	Consumption  map[ConsumptionKey]int64
	Notification *Notification
}

type BalanceOverview struct {
	Currency        model.Currency
	BalanceAt       *time.Time
	AvailableMicros *int64
	VoucherMicros   *int64
	CashMicros      *int64
	IsAvailable     *bool
}

type AccountOverview struct {
	Account   model.Account
	CheckedAt *time.Time
	Error     string
	Balances  []BalanceOverview
}

// Overview 从同一 PostgreSQL 快照读取单平台账号、余额、消耗和通知。
func (s *Store) Overview(ctx context.Context, platform model.Platform, start, now time.Time) (Overview, error) {
	var overview Overview
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		view := &Store{db: tx}
		var err error
		if overview.Accounts, err = view.LatestAccounts(ctx, platform); err != nil {
			return err
		}
		if overview.Consumption, err = view.SumConsumptionByAccount(ctx, platform, start, now); err != nil {
			return err
		}
		overview.Notification, err = view.LatestNotification(ctx, platform)
		return err
	}, &sql.TxOptions{
		Isolation: sql.LevelRepeatableRead,
		ReadOnly:  true,
	})
	return overview, err
}

func (s *Store) LatestAccounts(ctx context.Context, platform model.Platform) ([]AccountOverview, error) {
	accounts, err := s.ListAccounts(ctx, &platform, false)
	if err != nil {
		return nil, err
	}
	result := make([]AccountOverview, len(accounts))
	byID := make(map[int64]int, len(accounts))
	for index, account := range accounts {
		result[index].Account = account
		byID[account.ID] = index
	}
	if len(accounts) == 0 {
		return result, nil
	}

	const query = `
SELECT a.id AS account_id,
	to_timestamp(attempt.checked_at / 1000.0) AS checked_at, coalesce(attempt.error, '') AS error,
	balance.currency, to_timestamp(balance.checked_at / 1000.0) AS balance_at,
	balance.available_micros, balance.voucher_micros, balance.cash_micros, balance.is_available
FROM accounts a
LEFT JOIN LATERAL (
	SELECT checked_at, error FROM balance_records WHERE account_id = a.id ORDER BY id DESC LIMIT 1
) attempt ON TRUE
LEFT JOIN LATERAL (
	SELECT max(checked_at) AS checked_at FROM balance_records WHERE account_id = a.id AND error = ''
) latest_success ON TRUE
LEFT JOIN balance_records balance ON balance.account_id = a.id AND balance.error = ''
	AND balance.checked_at = latest_success.checked_at
WHERE a.platform = ? AND a.archived_at IS NULL
ORDER BY a.id, balance.currency`
	var rows []struct {
		AccountID       int64 `gorm:"column:account_id"`
		CheckedAt       *time.Time
		Error           string
		Currency        *model.Currency
		BalanceAt       *time.Time
		AvailableMicros *int64
		VoucherMicros   *int64
		CashMicros      *int64
		IsAvailable     *bool
	}
	if err := s.db.WithContext(ctx).Raw(query, string(platform)).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("读取账号监控概览失败: %w", err)
	}
	for _, row := range rows {
		index, ok := byID[row.AccountID]
		if !ok {
			continue
		}
		result[index].CheckedAt = row.CheckedAt
		result[index].Error = row.Error
		if row.Currency != nil {
			result[index].Balances = append(result[index].Balances, BalanceOverview{
				Currency:        *row.Currency,
				BalanceAt:       row.BalanceAt,
				AvailableMicros: row.AvailableMicros,
				VoucherMicros:   row.VoucherMicros,
				CashMicros:      row.CashMicros,
				IsAvailable:     row.IsAvailable,
			})
		}
	}
	return result, nil
}

type DailyRow struct {
	Date              string
	Platform          model.Platform
	AccountID         int64
	Name              string
	Remark            string
	Currency          model.Currency
	ConsumptionMicros *int64
}

// DailyConsumption 返回单平台北京时间自然日估算；归档账号只保留归档日及之前的日期。
func (s *Store) DailyConsumption(ctx context.Context, platform model.Platform, start, endExclusive time.Time) ([]DailyRow, error) {
	query := `
WITH changes AS (` + snapshotChangesFor(platform) + `), totals AS (
	SELECT changes.account_id, changes.currency,
		(to_timestamp(changes.checked_at / 1000.0) AT TIME ZONE 'Asia/Shanghai')::date AS day,
		SUM(consumed)::bigint AS consumption_micros
	FROM changes JOIN accounts ON accounts.id = changes.account_id
	WHERE accounts.platform = ?
	GROUP BY changes.account_id, changes.currency, day
), days AS (
	SELECT day::date FROM generate_series(?::date::timestamp,
		LEAST(?::date, (CURRENT_TIMESTAMP AT TIME ZONE 'Asia/Shanghai')::date)::timestamp,
		interval '1 day') AS day
), account_currencies AS (
	SELECT a.id, a.name, a.remark, a.created_at, a.archived_at, currencies.currency
	FROM accounts a
	LEFT JOIN (
		SELECT DISTINCT account_id, currency FROM balance_records WHERE error = ''
	) currencies ON currencies.account_id = a.id
	WHERE a.platform = ?
)
SELECT to_char(days.day, 'YYYY-MM-DD') AS date, account_currencies.id AS account_id,
	account_currencies.name, account_currencies.remark, account_currencies.currency, totals.consumption_micros
FROM days JOIN account_currencies ON
	(to_timestamp(account_currencies.created_at / 1000.0) AT TIME ZONE 'Asia/Shanghai')::date <= days.day
	AND (account_currencies.archived_at IS NULL OR
		(to_timestamp(account_currencies.archived_at / 1000.0) AT TIME ZONE 'Asia/Shanghai')::date >= days.day)
LEFT JOIN totals ON totals.account_id = account_currencies.id AND totals.day = days.day
	AND totals.currency IS NOT DISTINCT FROM account_currencies.currency
ORDER BY days.day DESC, account_currencies.id, account_currencies.currency`
	end := endExclusive.Add(-time.Millisecond)
	var records []struct {
		Date              string
		AccountID         int64 `gorm:"column:account_id"`
		Name              string
		Remark            string
		Currency          *string
		ConsumptionMicros *int64 `gorm:"column:consumption_micros"`
	}
	if err := s.db.WithContext(ctx).Raw(query,
		start.UnixMilli(), end.UnixMilli(), string(platform),
		start.In(config.CST()).Format(time.DateOnly), end.In(config.CST()).Format(time.DateOnly), string(platform),
	).Scan(&records).Error; err != nil {
		return nil, fmt.Errorf("读取每日消耗失败: %w", err)
	}
	rows := make([]DailyRow, 0, len(records))
	for _, record := range records {
		row := DailyRow{
			Date:              record.Date,
			Platform:          platform,
			AccountID:         record.AccountID,
			Name:              record.Name,
			Remark:            record.Remark,
			ConsumptionMicros: record.ConsumptionMicros,
		}
		if record.Currency != nil {
			currency, err := model.ParseCurrency(*record.Currency)
			if err != nil {
				return nil, fmt.Errorf("历史快照币种无效: %w", err)
			}
			row.Currency = currency
		}
		rows = append(rows, row)
	}
	return rows, nil
}

// webhook_settings 只保存界面配置的覆盖值。缺少该行时使用 YAML。
type webhookSetting struct {
	ID         int    `gorm:"primaryKey;autoIncrement:false"`
	Ciphertext []byte `gorm:"not null"`
}

func (s *Store) WebhookOverride(ctx context.Context) ([]byte, error) {
	var row webhookSetting
	err := s.db.WithContext(ctx).Take(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取企业微信配置失败: %w", err)
	}
	return row.Ciphertext, nil
}

func (s *Store) SetWebhookOverride(ctx context.Context, ciphertext []byte) error {
	db := s.db.WithContext(ctx)
	if len(ciphertext) == 0 {
		return db.Delete(&webhookSetting{}, 1).Error
	}
	return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}},
		DoUpdates: clause.AssignmentColumns([]string{"ciphertext"}),
	}).Create(&webhookSetting{
		ID:         1,
		Ciphertext: ciphertext,
	}).Error
}

type notificationPart struct {
	ID       int64     `gorm:"primaryKey;index:idx_notification_platform_id,sort:desc,priority:2"`
	Platform string    `gorm:"not null;index:idx_notification_platform_id,sort:asc,priority:1"`
	Batch    string    `gorm:"not null;uniqueIndex:idx_notification_batch_part"`
	Part     int       `gorm:"not null;uniqueIndex:idx_notification_batch_part"`
	Total    int       `gorm:"not null"`
	SentAt   time.Time `gorm:"not null"`
	Content  string    `gorm:"not null"`
}

func (s *Store) RecordNotificationPart(ctx context.Context, platform model.Platform, batch string, part, total int, text string, sentAt time.Time) error {
	row := notificationPart{
		Platform: string(platform),
		Batch:    batch,
		Part:     part,
		Total:    total,
		Content:  text,
		SentAt:   sentAt,
	}
	return s.db.WithContext(ctx).Create(&row).Error
}

type Notification struct {
	SentAt    time.Time
	Text      string
	Delivered int
	Total     int
}

func (s *Store) LatestNotification(ctx context.Context, platform model.Platform) (*Notification, error) {
	const query = `SELECT max(sent_at) AS sent_at, string_agg(content, E'\n\n' ORDER BY part) AS text,
		count(*) AS delivered, max(total) AS total
		FROM notification_parts WHERE platform = ? AND batch = (
			SELECT batch FROM notification_parts WHERE platform = ? ORDER BY id DESC LIMIT 1
		) GROUP BY batch`
	var result Notification
	tx := s.db.WithContext(ctx).Raw(query, string(platform), string(platform)).Scan(&result)
	if tx.Error != nil {
		return nil, fmt.Errorf("读取最近一次企业微信通知失败: %w", tx.Error)
	}
	if tx.RowsAffected == 0 {
		return nil, nil
	}
	return &result, nil
}
