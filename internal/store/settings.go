package store

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/AyakuraYuki/balancescope/internal/config"
)

type runtimeSetting struct {
	Key       string `gorm:"primaryKey"`
	Value     string `gorm:"not null"`
	UpdatedAt int64  `gorm:"not null"`
}

func (runtimeSetting) TableName() string { return "runtime_settings" }

func (s *Store) RuntimeSettings(ctx context.Context) (map[string]string, error) {
	var records []runtimeSetting
	if err := s.db.WithContext(ctx).Where("key IN ?", []string{config.SettingInterval, config.SettingLowBalance, config.SettingConcurrency}).
		Find(&records).Error; err != nil {
		return nil, fmt.Errorf("读取运行参数失败: %w", err)
	}
	values := make(map[string]string, len(records))
	for _, record := range records {
		values[record.Key] = record.Value
	}
	return values, nil
}

// SaveRuntimeSettings 原子保存完整的三项覆盖值，避免部分生效。
func (s *Store) SaveRuntimeSettings(ctx context.Context, values map[string]string) error {
	now := time.Now().UTC().UnixMilli()
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, key := range []string{config.SettingInterval, config.SettingLowBalance, config.SettingConcurrency} {
			value, ok := values[key]
			if !ok {
				return fmt.Errorf("缺少运行参数 %s", key)
			}
			record := runtimeSetting{
				Key:       key,
				Value:     value,
				UpdatedAt: now,
			}
			if err := tx.Clauses(clause.OnConflict{
				Columns: []clause.Column{{Name: "key"}},
				DoUpdates: clause.Assignments(map[string]any{
					"value":      value,
					"updated_at": now,
				}),
			}).Create(&record).Error; err != nil {
				return fmt.Errorf("保存运行参数失败: %w", err)
			}
		}
		return nil
	})
}

func (s *Store) ClearRuntimeSettings(ctx context.Context) error {
	return s.db.WithContext(ctx).Where("key IN ?", []string{config.SettingInterval, config.SettingLowBalance, config.SettingConcurrency}).
		Delete(&runtimeSetting{}).Error
}
