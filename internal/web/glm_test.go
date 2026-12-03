package web

import (
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

func TestGLMOverviewConsumptionUnknownThenZero(t *testing.T) {
	h := newConsoleHarness(t)
	account := h.createAccount(model.PlatformGLM, "GLM", "")
	key := h.createKey(account, "glm-test-key-12345", "")
	now := time.Now().Add(-time.Millisecond)
	for _, sample := range []struct {
		at   time.Time
		want *string
	}{{now.Add(-time.Millisecond), nil}, {now, new("0.000000")}} {
		if _, err := h.db.RecordSuccess(t.Context(), account, &key, sample.at, model.BalanceBatch{Balances: []model.CurrencyBalance{{Currency: model.CurrencyCNY, Balance: model.Balance{AvailableMicros: 10_000_000, SpentMicros: 2_000_000}}}}); err != nil {
			t.Fatal(err)
		}
		view := h.overview("?platform=glm")
		if len(view.Accounts) != 1 || len(view.Accounts[0].Balances) != 1 || len(view.Totals) != 1 {
			t.Fatalf("概览缺少余额: %+v", view)
		}
		for _, got := range []*string{view.Accounts[0].Balances[0].TodayConsumption, view.Totals[0].TodayConsumption} {
			if (got == nil) != (sample.want == nil) || (got != nil && *got != *sample.want) {
				t.Fatalf("首轮未知、次轮零消耗应区分: got=%v want=%v", got, sample.want)
			}
		}
	}
}
