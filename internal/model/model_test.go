package model

import (
	"errors"
	"testing"
	"time"
)

func TestParseMicrosAndFormatCNY(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input  string
		micros int64
		text   string
	}{
		{
			input:  "49.58894",
			micros: 49_588_940,
			text:   "¥49.588940",
		},
		{
			input:  "1",
			micros: 1_000_000,
			text:   "¥1.000000",
		},
		{
			input:  "0.000001",
			micros: 1,
			text:   "¥0.000001",
		},
		{
			input:  "1e-6",
			micros: 1,
			text:   "¥0.000001",
		},
		{
			input:  "-3.00001",
			micros: -3_000_010,
			text:   "-¥3.000010",
		},
		{
			input:  "-6.4044504",
			micros: -6_404_450,
			text:   "-¥6.404450",
		},
		{
			input:  "-0.0000005",
			micros: -1,
			text:   "-¥0.000001",
		},
	}
	for _, test := range tests {
		micros, err := ParseMicros(test.input)
		if err != nil {
			t.Fatalf("ParseMicros(%q) 返回错误: %v", test.input, err)
		}
		if micros != test.micros {
			t.Errorf("ParseMicros(%q) = %d，期望 %d", test.input, micros, test.micros)
		}
		if got := FormatCNY(micros); got != test.text {
			t.Errorf("FormatCNY(%d) = %q，期望 %q", micros, got, test.text)
		}
	}
	if _, err := ParseMicros("0.0000001"); err == nil {
		t.Fatal("超过 6 位小数的金额应当返回错误")
	}
}

func TestHealthAndChangeAreIndependent(t *testing.T) {
	t.Parallel()
	previous := &Snapshot{Balance: Balance{AvailableMicros: 20_000_000}}
	current := &Snapshot{Balance: Balance{AvailableMicros: 8_000_000}}
	result := BalanceResult{
		Current:  current,
		Previous: previous,
	}
	if got := result.Health(10_000_000, DefaultUSDToCNYMicros); got != HealthLow {
		t.Fatalf("低余额状态 = %s，期望 %s", got, HealthLow)
	}
	if got := result.Change(); got != ChangeConsumption {
		t.Fatalf("余额变动 = %s，期望 %s", got, ChangeConsumption)
	}

	result.Previous = &Snapshot{Balance: Balance{AvailableMicros: 3_000_000}}
	if got := result.Change(); got != ChangeReplenished {
		t.Fatalf("补充后仍低于预警线时变动 = %s，期望 %s", got, ChangeReplenished)
	}
	if got := result.Health(10_000_000, DefaultUSDToCNYMicros); got != HealthLow {
		t.Fatalf("补充后仍应预警，实际状态 = %s", got)
	}

	result.Previous = &Snapshot{Balance: Balance{AvailableMicros: -3_000_000}}
	result.Current = &Snapshot{Balance: Balance{AvailableMicros: 0}}
	if got := result.Health(10_000_000, DefaultUSDToCNYMicros); got != HealthExhausted {
		t.Fatalf("零余额状态 = %s，期望 %s", got, HealthExhausted)
	}
	if got := result.Change(); got != ChangeReplenished {
		t.Fatalf("从零以下补充到零仍应识别补充，实际 = %s", got)
	}

	account := AccountResult{
		Balances: []BalanceResult{result},
		Err:      errors.New("查询失败"),
	}
	if got := account.Health(10_000_000, DefaultUSDToCNYMicros); got != HealthError {
		t.Fatalf("查询异常应优先于余额状态，实际 = %s", got)
	}
	result.Current = nil
	if got := result.Change(); got != ChangeUnavailable {
		t.Fatalf("没有当前快照不应产生环比，实际 = %s", got)
	}
}

func TestBalanceHealthConvertsUSDToCNY(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		available int64
		rate      int64
		want      Health
	}{
		{name: "低于默认汇率预警线", available: 1_000_000, rate: DefaultUSDToCNYMicros, want: HealthLow},
		{name: "高于默认汇率预警线", available: 2_000_000, rate: DefaultUSDToCNYMicros, want: HealthNormal},
		{name: "自定义汇率边界", available: 1_250_000, rate: 8_000_000, want: HealthLow},
		{name: "微单位精度", available: 1_250_001, rate: 8_000_000, want: HealthNormal},
		{name: "欠费不受汇率影响", available: -1, rate: 8_000_000, want: HealthExhausted},
		{name: "乘法不溢出", available: 1<<63 - 1, rate: 1<<63 - 1, want: HealthNormal},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := BalanceHealth(CurrencyUSD, test.available, 10_000_000, test.rate); got != test.want {
				t.Fatalf("USD 状态 = %s，期望 %s", got, test.want)
			}
		})
	}
	if got := BalanceHealth(CurrencyCNY, 8_000_000, 10_000_000, 8_000_000); got != HealthLow {
		t.Fatalf("CNY 不应重复换算，状态 = %s", got)
	}
}

func TestFirstAndUnchanged(t *testing.T) {
	t.Parallel()
	now := time.Now()
	current := &Snapshot{
		CheckedAt: now,
		Balance:   Balance{AvailableMicros: 100},
	}
	result := BalanceResult{Current: current}
	if result.Change() != ChangeFirst {
		t.Fatal("没有历史记录时应标记首次记录")
	}
	result.Previous = &Snapshot{Balance: current.Balance}
	if result.Change() != ChangeUnchanged {
		t.Fatal("相同余额应标记持平")
	}
}

func TestAccountHealthAndCompactCurrencyFormat(t *testing.T) {
	t.Parallel()
	unavailable := false
	account := AccountResult{Balances: []BalanceResult{
		{
			Currency: CurrencyCNY,
			Current:  &Snapshot{Balance: Balance{AvailableMicros: 100_000_000}},
		},
		{
			Currency: CurrencyUSD,
			Current: &Snapshot{
				IsAvailable: &unavailable,
				Balance:     Balance{AvailableMicros: 100_000_000},
			},
		},
	}}
	if got := account.Health(10_000_000, DefaultUSDToCNYMicros); got != HealthUnavailable {
		t.Fatalf("平台不可用应优先于余额状态，实际 = %s", got)
	}
	if got := FormatCompact(CurrencyCNY, 433256_456_100); got != "¥433,256.4561" {
		t.Fatalf("紧凑人民币格式 = %q", got)
	}
	if got := FormatCompact(CurrencyUSD, 20_000_000); got != "US$20.00" {
		t.Fatalf("紧凑美元格式 = %q", got)
	}
}
