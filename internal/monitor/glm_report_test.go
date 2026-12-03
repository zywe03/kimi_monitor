package monitor

import (
	"strings"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

func TestBuildMessagesUsesGLMLabels(t *testing.T) {
	t.Parallel()
	glm := model.AccountResult{
		AccountID: 1,
		Platform:  model.PlatformGLM,
		Name:      "GLM 账号",
		Balances: []model.BalanceResult{{
			Currency: model.CurrencyCNY,
			Current: &model.Snapshot{Balance: model.Balance{
				AvailableMicros: 911_906_915_929,
				SpentMicros:     248_677_417_524,
			}},
		}},
	}
	messages := BuildMessages(model.PlatformGLM, []model.AccountResult{glm}, time.Now(), 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{})
	text := strings.Join(messages, "\n")
	if !strings.Contains(text, "BalanceScope · GLM") || !strings.Contains(text, "可用额度") {
		t.Fatalf("GLM 报告文案错误: %s", text)
	}

	deepSeek := model.AccountResult{
		AccountID: 2,
		Platform:  model.PlatformDeepSeek,
		Name:      "DeepSeek 账号",
		Balances: []model.BalanceResult{{
			Currency: model.CurrencyCNY,
			Current:  &model.Snapshot{Balance: model.Balance{AvailableMicros: 5_000_000}},
		}},
	}
	deepSeekText := strings.Join(BuildMessages(model.PlatformDeepSeek, []model.AccountResult{deepSeek}, time.Now(), 10_000_000, model.DefaultUSDToCNYMicros, model.ConsumptionSummary{}), "\n")
	if !strings.Contains(deepSeekText, "总余额") || strings.Contains(deepSeekText, "可用额度") {
		t.Fatalf("DeepSeek 报告文案不应受 GLM 影响: %s", deepSeekText)
	}
}
