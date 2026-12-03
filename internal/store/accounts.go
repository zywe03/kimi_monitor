package store

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

var (
	ErrDuplicateToken   = errors.New("令牌已存在，不可重复添加")
	ErrTokenNotFound    = errors.New("令牌不存在或已归档")
	ErrAmbiguousToken   = errors.New("打码名称对应多个令牌，请使用 ID 操作")
	ErrAccountNotFound  = errors.New("账号不存在或已归档")
	ErrDuplicateAccount = errors.New("同平台下账号名称已存在")
	ErrInvalidAccount   = errors.New("账号平台不一致或状态不允许该操作")
)

func (s *Store) CreateAccount(ctx context.Context, platform model.Platform, name, remark string, now time.Time) (model.Account, error) {
	if _, err := model.ParsePlatform(string(platform)); err != nil {
		return model.Account{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return model.Account{}, errors.New("账号名称不能为空")
	}
	record := accountRecord{
		Platform:          string(platform),
		Name:              name,
		Remark:            strings.TrimSpace(remark),
		CreatedAt:         now.UTC().UnixMilli(),
		MonitoringEnabled: true,
	}
	if err := s.db.WithContext(ctx).Create(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "unique") {
			return model.Account{}, ErrDuplicateAccount
		}
		return model.Account{}, fmt.Errorf("保存账号失败: %w", err)
	}
	return accountFromRecord(record), nil
}

// AddKey 在账号下新增凭据；账号平台由数据库决定，不信任调用方另行传入的平台。
func (s *Store) AddKey(ctx context.Context, accountID int64, name, remark string, digest, ciphertext []byte, now time.Time) (model.Token, error) {
	var created tokenRecord
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var account accountRecord
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&account, accountID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrAccountNotFound
			}
			return err
		}
		if account.ArchivedAt != nil {
			return ErrAccountNotFound
		}
		created = tokenRecord{
			AccountID:         accountID,
			Name:              name,
			TokenHash:         digest,
			TokenCiphertext:   ciphertext,
			Remark:            strings.TrimSpace(remark),
			CreatedAt:         now.UTC().UnixMilli(),
			MonitoringEnabled: true,
		}
		if err := tx.Create(&created).Error; err != nil {
			return translateTokenError(err)
		}
		created.Account = &account
		return nil
	})
	if err != nil {
		return model.Token{}, err
	}
	return tokenFromRecord(created), nil
}

// AddToken 保留旧 CLI/测试入口：为单 Key 创建一个独立 Kimi 账号。
func (s *Store) AddToken(ctx context.Context, name string, digest, ciphertext []byte, now time.Time) (model.Token, error) {
	return s.AddTokenWithRemark(ctx, name, "", digest, ciphertext, now)
}

func (s *Store) AddTokenWithRemark(ctx context.Context, name, remark string, digest, ciphertext []byte, now time.Time) (model.Token, error) {
	var created model.Token
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		suffix := hex.EncodeToString(digest)
		account := accountRecord{
			Platform:          string(model.PlatformKimi),
			Name:              "Kimi 账号 · " + name + " · " + suffix,
			Remark:            strings.TrimSpace(remark),
			CreatedAt:         now.UTC().UnixMilli(),
			MonitoringEnabled: true,
		}
		if err := tx.Create(&account).Error; err != nil {
			if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrDuplicateToken
			}
			return fmt.Errorf("保存账号失败: %w", err)
		}
		key := tokenRecord{
			AccountID:         account.ID,
			Name:              name,
			TokenHash:         digest,
			TokenCiphertext:   ciphertext,
			Remark:            strings.TrimSpace(remark),
			CreatedAt:         now.UTC().UnixMilli(),
			MonitoringEnabled: true,
		}
		if err := tx.Create(&key).Error; err != nil {
			return translateTokenError(err)
		}
		key.Account = &account
		created = tokenFromRecord(key)
		return nil
	})
	return created, err
}

func translateTokenError(err error) error {
	if errors.Is(err, gorm.ErrDuplicatedKey) || strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrDuplicateToken
	}
	return fmt.Errorf("保存令牌失败: %w", err)
}

// GetAccount 返回单个活跃账号及未归档 Key。
func (s *Store) GetAccount(ctx context.Context, id int64) (model.Account, error) {
	var record accountRecord
	if err := s.db.WithContext(ctx).Where("id = ? AND archived_at IS NULL", id).Take(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return model.Account{}, ErrAccountNotFound
		}
		return model.Account{}, fmt.Errorf("读取账号失败: %w", err)
	}
	account := accountFromRecord(record)
	var keys []tokenRecord
	if err := s.db.WithContext(ctx).Where("account_id = ? AND archived_at IS NULL", id).Order("id").Find(&keys).Error; err != nil {
		return model.Account{}, err
	}
	for _, key := range keys {
		item := tokenFromRecord(key)
		item.Platform = account.Platform
		account.Keys = append(account.Keys, item)
	}
	return account, nil
}

// ListAccounts 返回账号及未归档 Key。platform 为空时返回所有平台。
func (s *Store) ListAccounts(ctx context.Context, platform *model.Platform, includeArchived bool) ([]model.Account, error) {
	db := s.db.WithContext(ctx)
	if platform != nil {
		db = db.Where("platform = ?", string(*platform))
	}
	if !includeArchived {
		db = db.Where("archived_at IS NULL")
	}
	var records []accountRecord
	if err := db.Order("id").Find(&records).Error; err != nil {
		return nil, fmt.Errorf("读取账号列表失败: %w", err)
	}
	accounts := make([]model.Account, len(records))
	ids := make([]int64, len(records))
	for index, record := range records {
		accounts[index] = accountFromRecord(record)
		ids[index] = record.ID
	}
	if len(ids) == 0 {
		return accounts, nil
	}
	var keys []tokenRecord
	if err := s.db.WithContext(ctx).Where("account_id IN ? AND archived_at IS NULL", ids).Order("id").Find(&keys).Error; err != nil {
		return nil, fmt.Errorf("读取账号 Key 列表失败: %w", err)
	}
	byAccount := make(map[int64][]model.Token, len(ids))
	for _, key := range keys {
		item := tokenFromRecord(key)
		item.Platform = model.Platform(recordsPlatform(records, key.AccountID))
		byAccount[key.AccountID] = append(byAccount[key.AccountID], item)
	}
	for index := range accounts {
		accounts[index].Keys = byAccount[accounts[index].ID]
	}
	return accounts, nil
}

func recordsPlatform(records []accountRecord, id int64) string {
	for _, record := range records {
		if record.ID == id {
			return record.Platform
		}
	}
	return ""
}

// ListTokens 保留旧管理命令，结果不包含已归档 Key。
func (s *Store) ListTokens(ctx context.Context) ([]model.Token, error) {
	var records []tokenRecord
	if err := s.db.WithContext(ctx).Preload("Account").Where("archived_at IS NULL").Order("id").Find(&records).Error; err != nil {
		return nil, fmt.Errorf("读取令牌列表失败: %w", err)
	}
	tokens := make([]model.Token, 0, len(records))
	for _, record := range records {
		tokens = append(tokens, tokenFromRecord(record))
	}
	return tokens, nil
}

func (s *Store) UpdateAccount(ctx context.Context, id int64, name, remark string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("账号名称不能为空")
	}
	result := s.db.WithContext(ctx).Model(&accountRecord{}).Where("id = ? AND archived_at IS NULL", id).
		Updates(map[string]any{
			"name":   name,
			"remark": strings.TrimSpace(remark),
		})
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrDuplicatedKey) {
			return ErrDuplicateAccount
		}
		return fmt.Errorf("保存账号失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrAccountNotFound
	}
	return nil
}

func (s *Store) SetAccountMonitoring(ctx context.Context, id int64, enabled bool) error {
	result := s.db.WithContext(ctx).Model(&accountRecord{}).Where("id = ? AND archived_at IS NULL", id).
		Update("monitoring_enabled", enabled)
	if result.Error != nil {
		return fmt.Errorf("保存账号查询状态失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return ErrAccountNotFound
	}
	return nil
}

func (s *Store) ArchiveAccount(ctx context.Context, id int64, now time.Time) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		accounts, err := lockAccounts(tx, []int64{id})
		if err != nil {
			return err
		}
		account := accounts[id]
		if account.ArchivedAt != nil {
			return ErrAccountNotFound
		}
		millis := now.UTC().UnixMilli()
		if err := tx.Model(&tokenRecord{}).Where("account_id = ? AND archived_at IS NULL", id).
			Updates(map[string]any{
				"archived_at":        millis,
				"monitoring_enabled": false,
				"token_ciphertext":   nil,
			}).Error; err != nil {
			return err
		}
		return tx.Model(&accountRecord{}).Where("id = ?", id).Updates(map[string]any{
			"archived_at":        millis,
			"monitoring_enabled": false,
		}).Error
	})
}

func (s *Store) MoveToken(ctx context.Context, tokenID, targetAccountID int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 先读取归属，再按账号 ID 顺序加锁，最后锁 Key；与采集写入保持同一顺序。
		var key tokenRecord
		if err := tx.Take(&key, tokenID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTokenNotFound
			}
			return err
		}
		sourceAccountID := key.AccountID
		accounts, err := lockAccounts(tx, []int64{sourceAccountID, targetAccountID})
		if err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Take(&key, tokenID).Error; err != nil {
			return err
		}
		if key.ArchivedAt != nil {
			return ErrTokenNotFound
		}
		if key.AccountID != sourceAccountID {
			return model.ErrStaleResult
		}
		source, target := accounts[sourceAccountID], accounts[targetAccountID]
		if source.ArchivedAt != nil || target.ArchivedAt != nil || source.Platform != target.Platform {
			return ErrInvalidAccount
		}
		if sourceAccountID == targetAccountID {
			return nil
		}
		return tx.Model(&tokenRecord{}).Where("id = ?", tokenID).Update("account_id", targetAccountID).Error
	})
}

func (s *Store) MergeAccounts(ctx context.Context, sourceID, targetID int64, now time.Time) error {
	if sourceID == targetID {
		return ErrInvalidAccount
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		accounts, err := lockAccounts(tx, []int64{sourceID, targetID})
		if err != nil {
			return err
		}
		source, target := accounts[sourceID], accounts[targetID]
		if source.ArchivedAt != nil || target.ArchivedAt != nil || source.Platform != target.Platform {
			return ErrInvalidAccount
		}
		if err := tx.Model(&tokenRecord{}).Where("account_id = ? AND archived_at IS NULL", sourceID).
			Update("account_id", targetID).Error; err != nil {
			return err
		}
		millis := now.UTC().UnixMilli()
		return tx.Model(&accountRecord{}).Where("id = ?", sourceID).Updates(map[string]any{
			"archived_at":            millis,
			"monitoring_enabled":     false,
			"merged_into_account_id": targetID,
		}).Error
	})
}

func lockAccounts(tx *gorm.DB, ids []int64) (map[int64]accountRecord, error) {
	unique := make(map[int64]bool, len(ids))
	ordered := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !unique[id] {
			unique[id] = true
			ordered = append(ordered, id)
		}
	}
	var records []accountRecord
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ordered).Order("id").Find(&records).Error; err != nil {
		return nil, err
	}
	if len(records) != len(ordered) {
		return nil, ErrAccountNotFound
	}
	result := make(map[int64]accountRecord, len(records))
	for _, record := range records {
		result[record.ID] = record
	}
	return result, nil
}

func (s *Store) RemoveToken(ctx context.Context, selector string) (string, error) {
	record, err := s.findToken(ctx, selector)
	if err != nil {
		return "", err
	}
	now := time.Now().UTC().UnixMilli()
	result := s.db.WithContext(ctx).Model(&tokenRecord{}).Where("id = ? AND archived_at IS NULL", record.ID).
		Updates(map[string]any{
			"archived_at":        now,
			"monitoring_enabled": false,
			"token_ciphertext":   nil,
		})
	if result.Error != nil {
		return "", fmt.Errorf("归档令牌失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return "", ErrTokenNotFound
	}
	return record.Name, nil
}

func (s *Store) SetTokenRemark(ctx context.Context, selector, remark string) (model.Token, error) {
	record, err := s.findToken(ctx, selector)
	if err != nil {
		return model.Token{}, err
	}
	remark = strings.TrimSpace(remark)
	result := s.db.WithContext(ctx).Model(&tokenRecord{}).Where("id = ?", record.ID).Update("remark", remark)
	if result.Error != nil {
		return model.Token{}, fmt.Errorf("保存令牌备注失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return model.Token{}, ErrTokenNotFound
	}
	record.Remark = remark
	return tokenFromRecord(*record), nil
}

func (s *Store) SetTokenMonitoring(ctx context.Context, selector string, enabled bool) (model.Token, error) {
	record, err := s.findToken(ctx, selector)
	if err != nil {
		return model.Token{}, err
	}
	result := s.db.WithContext(ctx).Model(&tokenRecord{}).Where("id = ?", record.ID).Update("monitoring_enabled", enabled)
	if result.Error != nil {
		return model.Token{}, fmt.Errorf("保存令牌查询状态失败: %w", result.Error)
	}
	if result.RowsAffected == 0 {
		return model.Token{}, ErrTokenNotFound
	}
	record.MonitoringEnabled = enabled
	return tokenFromRecord(*record), nil
}

func (s *Store) findToken(ctx context.Context, selector string) (*tokenRecord, error) {
	selector = strings.TrimSpace(selector)
	db := s.db.WithContext(ctx).Preload("Account").Where("archived_at IS NULL")
	if id, err := strconv.ParseInt(selector, 10, 64); err == nil && id > 0 {
		var record tokenRecord
		if err := db.Where("id = ?", id).Take(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrTokenNotFound
			}
			return nil, fmt.Errorf("查找令牌失败: %w", err)
		}
		return &record, nil
	}
	var records []tokenRecord
	if err := db.Where("name = ?", selector).Order("id").Limit(2).Find(&records).Error; err != nil {
		return nil, fmt.Errorf("查找令牌失败: %w", err)
	}
	if len(records) == 0 {
		return nil, ErrTokenNotFound
	}
	if len(records) > 1 {
		return nil, ErrAmbiguousToken
	}
	return &records[0], nil
}

func accountFromRecord(record accountRecord) model.Account {
	return model.Account{
		ID:                  record.ID,
		Platform:            model.Platform(record.Platform),
		Name:                record.Name,
		Remark:              record.Remark,
		CreatedAt:           time.UnixMilli(record.CreatedAt).UTC(),
		MonitoringEnabled:   record.MonitoringEnabled,
		ArchivedAt:          millisTime(record.ArchivedAt),
		MergedIntoAccountID: record.MergedIntoAccountID,
	}
}

func tokenFromRecord(record tokenRecord) model.Token {
	platform := model.Platform("")
	if record.Account != nil {
		platform = model.Platform(record.Account.Platform)
	}
	return model.Token{
		ID:                record.ID,
		AccountID:         record.AccountID,
		Platform:          platform,
		Name:              record.Name,
		Remark:            record.Remark,
		Ciphertext:        record.TokenCiphertext,
		CreatedAt:         time.UnixMilli(record.CreatedAt).UTC(),
		MonitoringEnabled: record.MonitoringEnabled,
		ArchivedAt:        millisTime(record.ArchivedAt),
	}
}

func millisTime(value *int64) *time.Time {
	if value == nil {
		return nil
	}
	result := time.UnixMilli(*value).UTC()
	return &result
}
