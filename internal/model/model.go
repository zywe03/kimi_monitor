package model

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

// MicrosPerUnit 表示一个币种主单位对应的微单位数。
const MicrosPerUnit int64 = 1_000_000

// MicrosPerYuan 保留旧名称，避免无关代码因金额泛化而修改。
const MicrosPerYuan = MicrosPerUnit

// DefaultUSDToCNYMicros 表示默认 1 USD = 7 CNY。
const DefaultUSDToCNYMicros int64 = 7 * MicrosPerUnit

// Platform 是受支持的上游平台，账号创建后不可修改。
type Platform string

const (
	PlatformKimi     Platform = "kimi"
	PlatformDeepSeek Platform = "deepseek"
	PlatformGLM      Platform = "glm"
)

var Platforms = []Platform{PlatformKimi, PlatformDeepSeek, PlatformGLM}

func ParsePlatform(value string) (Platform, error) {
	platform := Platform(value)
	switch platform {
	case PlatformKimi, PlatformDeepSeek, PlatformGLM:
		return platform, nil
	default:
		return "", fmt.Errorf("不支持的平台 %q", value)
	}
}

func (p Platform) DisplayName() string {
	switch p {
	case PlatformGLM:
		return "GLM"
	case PlatformDeepSeek:
		return "DeepSeek"
	default:
		return "Kimi"
	}
}

// Currency 使用 ISO 4217 代码；当前上游文档只支持 CNY 和 USD。
type Currency string

const (
	CurrencyCNY Currency = "CNY"
	CurrencyUSD Currency = "USD"
)

func ParseCurrency(value string) (Currency, error) {
	currency := Currency(value)
	switch currency {
	case CurrencyCNY, CurrencyUSD:
		return currency, nil
	default:
		return "", fmt.Errorf("不支持的币种 %q", value)
	}
}

// Balance 使用整数微单位保存余额，避免浮点运算造成环比误差。
type Balance struct {
	AvailableMicros int64
	VoucherMicros   int64
	CashMicros      int64
	// SpentMicros 是上游累计消费；仅 GLM 使用，Kimi/DeepSeek 恒为 0。
	SpentMicros int64
}

// CurrencyBalance 是同一账号在一种币种下的余额。
type CurrencyBalance struct {
	Currency Currency
	Balance  Balance
}

// BalanceBatch 是一次账号查询的完整结果；可选可用状态不修改金额。
type BalanceBatch struct {
	Balances    []CurrencyBalance
	IsAvailable *bool
}

// Account 是本地监控账号，Key 只作为它的凭据。
type Account struct {
	ID                  int64
	Platform            Platform
	Name                string
	Remark              string
	CreatedAt           time.Time
	MonitoringEnabled   bool
	ArchivedAt          *time.Time
	MergedIntoAccountID *int64
	Keys                []Token
}

// Token 是数据库中的 API Key 记录，Ciphertext 不包含明文。
type Token struct {
	ID                int64
	AccountID         int64
	Platform          Platform
	Name              string
	Remark            string
	Ciphertext        []byte
	CreatedAt         time.Time
	MonitoringEnabled bool
	ArchivedAt        *time.Time
}

// Snapshot 是一次成功余额查询中一个币种的结果。
type Snapshot struct {
	ID          int64
	AccountID   int64
	SourceKeyID *int64
	CheckedAt   time.Time
	Currency    Currency
	Balance     Balance
	IsAvailable *bool
}

// BalanceResult 包含一种币种的本轮结果、上次成功快照和消耗估算。
type BalanceResult struct {
	Currency                   Currency
	Current                    *Snapshot
	Previous                   *Snapshot
	TodayConsumptionMicros     int64
	YesterdayConsumptionMicros int64
}

// AccountResult 是账号级采集结果，多币种按 Currency 排序。
type AccountResult struct {
	AccountID   int64
	Platform    Platform
	Name        string
	Remark      string
	KeyCount    int
	UsedKeyName string
	Balances    []BalanceResult
	Today       map[Currency]int64
	Yesterday   map[Currency]int64
	Err         error
}

// CurrencyConsumption 是单币种消耗汇总，禁止跨币种相加。
type CurrencyConsumption struct {
	Currency        Currency
	TodayMicros     int64
	YesterdayMicros int64
}

// ConsumptionSummary 保存报告所需的分币种消耗。
type ConsumptionSummary struct {
	Items []CurrencyConsumption
}

// Health 表示余额和上游账号的可用状态。
type Health string

const (
	HealthNormal      Health = "normal"
	HealthLow         Health = "low"
	HealthExhausted   Health = "exhausted"
	HealthUnavailable Health = "unavailable"
	HealthError       Health = "error"
)

var healthRank = map[Health]int{
	HealthNormal:      0,
	HealthLow:         1,
	HealthExhausted:   2,
	HealthUnavailable: 3,
	HealthError:       4,
}

func (r AccountResult) Health(lowThresholdMicros, usdToCNYMicros int64) Health {
	if r.Err != nil || len(r.Balances) == 0 {
		return HealthError
	}
	health := HealthNormal
	for _, item := range r.Balances {
		candidate := item.Health(lowThresholdMicros, usdToCNYMicros)
		if healthRank[candidate] > healthRank[health] {
			health = candidate
		}
	}
	return health
}

func (r BalanceResult) Health(lowThresholdMicros, usdToCNYMicros int64) Health {
	if r.Current == nil {
		return HealthError
	}
	if r.Current.IsAvailable != nil && !*r.Current.IsAvailable {
		return HealthUnavailable
	}
	return BalanceHealth(r.Currency, r.Current.Balance.AvailableMicros, lowThresholdMicros, usdToCNYMicros)
}

// BalanceHealth 以 CNY 预警线为基准，USD 按汇率折算后精确比较。
func BalanceHealth(currency Currency, available, lowThresholdMicros, usdToCNYMicros int64) Health {
	if available <= 0 {
		return HealthExhausted
	}
	if currency == CurrencyUSD {
		converted := new(big.Int).Mul(big.NewInt(available), big.NewInt(usdToCNYMicros))
		threshold := new(big.Int).Mul(big.NewInt(lowThresholdMicros), big.NewInt(MicrosPerUnit))
		if converted.Cmp(threshold) <= 0 {
			return HealthLow
		}
	} else if available <= lowThresholdMicros {
		return HealthLow
	}
	return HealthNormal
}

// Change 表示与上一次同账号、同币种成功查询相比的变动。
type Change string

const (
	ChangeFirst       Change = "first"
	ChangeConsumption Change = "consumption"
	ChangeReplenished Change = "replenished"
	ChangeUnchanged   Change = "unchanged"
	ChangeUnavailable Change = "unavailable"
)

func (r BalanceResult) Change() Change {
	if r.Current == nil {
		return ChangeUnavailable
	}
	if r.Previous == nil {
		return ChangeFirst
	}
	delta := r.Current.Balance.AvailableMicros - r.Previous.Balance.AvailableMicros
	switch {
	case delta > 0:
		return ChangeReplenished
	case delta < 0:
		return ChangeConsumption
	default:
		return ChangeUnchanged
	}
}

func (r BalanceResult) DeltaMicros() (int64, bool) {
	if r.Current == nil || r.Previous == nil {
		return 0, false
	}
	return r.Current.Balance.AvailableMicros - r.Previous.Balance.AvailableMicros, true
}

// ErrStaleResult 表示采集期间账号被归并/归档或 Key 被移动，应丢弃本轮结果。
var ErrStaleResult = errors.New("账号或 Key 归属已变化，本轮结果已丢弃")

// ParseMicros 将十进制金额转换为微单位。
// 正数必须精确到微单位；接口返回的负数欠费允许更高精度，并四舍五入到微单位。
func ParseMicros(value string) (int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, fmt.Errorf("金额不能为空")
	}
	r, ok := new(big.Rat).SetString(value)
	if !ok {
		return 0, fmt.Errorf("无效金额 %q", value)
	}
	scaled := new(big.Rat).Mul(r, big.NewRat(MicrosPerUnit, 1))
	if !scaled.IsInt() {
		if scaled.Sign() >= 0 {
			return 0, fmt.Errorf("金额 %q 的小数精度超过 6 位", value)
		}
		micros, remainder := new(big.Int), new(big.Int)
		micros.QuoRem(scaled.Num(), scaled.Denom(), remainder)
		twiceRemainder := new(big.Int).Lsh(new(big.Int).Abs(remainder), 1)
		if twiceRemainder.Cmp(scaled.Denom()) >= 0 {
			micros.Sub(micros, big.NewInt(1))
		}
		scaled.SetInt(micros)
	}
	if !scaled.Num().IsInt64() {
		return 0, fmt.Errorf("金额 %q 超出支持范围", value)
	}
	return scaled.Num().Int64(), nil
}

// Decimal 保留六位小数，供 API 和 CSV 精确交换金额。
func Decimal(micros int64) string {
	sign, absolute := absoluteMicros(micros)
	return fmt.Sprintf("%s%d.%06d", sign, absolute/uint64(MicrosPerUnit), absolute%uint64(MicrosPerUnit))
}

// DecimalCNY 保留旧函数名；返回值只是通用精确十进制金额。
func DecimalCNY(micros int64) string { return Decimal(micros) }

// Format 将微单位格式化为带币种符号的精确金额。
func Format(currency Currency, micros int64) string {
	amount := Decimal(micros)
	if negative, ok := strings.CutPrefix(amount, "-"); ok {
		return "-" + currencySymbol(currency) + negative
	}
	return currencySymbol(currency) + amount
}

func FormatCNY(micros int64) string { return Format(CurrencyCNY, micros) }

// FormatCompact 用于窄屏通知：千分位分组、去尾随零，至少保留两位小数。
func FormatCompact(currency Currency, micros int64) string {
	sign, absolute := absoluteMicros(micros)
	whole := grouped(uint64(absolute / uint64(MicrosPerUnit)))
	fraction := fmt.Sprintf("%06d", absolute%uint64(MicrosPerUnit))
	fraction = strings.TrimRight(fraction, "0")
	if len(fraction) < 2 {
		fraction += strings.Repeat("0", 2-len(fraction))
	}
	return sign + currencySymbol(currency) + whole + "." + fraction
}

func absoluteMicros(micros int64) (string, uint64) {
	if micros < 0 {
		return "-", uint64(-(micros + 1)) + 1
	}
	return "", uint64(micros)
}

func currencySymbol(currency Currency) string {
	switch currency {
	case CurrencyCNY:
		return "¥"
	case CurrencyUSD:
		return "US$"
	default:
		return string(currency) + " "
	}
}

func grouped(whole uint64) string {
	digits := fmt.Sprintf("%d", whole)
	for index := len(digits) - 3; index > 0; index -= 3 {
		digits = digits[:index] + "," + digits[index:]
	}
	return digits
}
