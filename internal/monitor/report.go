package monitor

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/AyakuraYuki/balancescope/internal/config"
	"github.com/AyakuraYuki/balancescope/internal/model"
	"github.com/AyakuraYuki/balancescope/internal/wecom"
)

// BuildMessages 按平台生成报告，超出限制时以完整账号块拆分。
func BuildMessages(platform model.Platform, results []model.AccountResult, checkedAt time.Time, lowThresholdMicros, usdToCNYMicros int64, consumption model.ConsumptionSummary) []string {
	title := "## BalanceScope · " + platform.DisplayName()
	header := buildHeader(title, results, checkedAt, lowThresholdMicros, usdToCNYMicros)
	continuationHeader := buildHeader(title+"（续）", results, checkedAt, lowThresholdMicros, usdToCNYMicros)
	footer := buildConsumptionFooter(consumption, checkedAt)
	if len(results) == 0 {
		return []string{strings.TrimSpace(header + "\n暂无已配置的账号。\n\n" + footer)}
	}

	blocks := make([]string, 0, len(results))
	includeYesterday := shouldIncludeYesterday(checkedAt)
	for _, result := range results {
		if !includeYesterday {
			clear(result.Yesterday)
			for index := range result.Balances {
				result.Balances[index].YesterdayConsumptionMicros = 0
			}
		}
		blocks = append(blocks, buildAccountBlock(platform, result, lowThresholdMicros, usdToCNYMicros))
	}
	messages := make([]string, 0, 1)
	current := header
	hasBlocks := false
	for _, block := range blocks {
		if hasBlocks && len(current)+len(block) > wecom.MaxMarkdownBytes {
			messages = append(messages, strings.TrimSpace(current))
			current = continuationHeader
			hasBlocks = false
		}
		if len(current)+len(block) > wecom.MaxMarkdownBytes {
			block = truncateUTF8(block, wecom.MaxMarkdownBytes-len(current))
		}
		current += block
		hasBlocks = true
	}
	if hasBlocks && len(current)+len(footer) > wecom.MaxMarkdownBytes {
		messages = append(messages, strings.TrimSpace(current))
		current = continuationHeader
	}
	current += footer
	messages = append(messages, strings.TrimSpace(current))
	return messages
}

func buildConsumptionFooter(consumption model.ConsumptionSummary, checkedAt time.Time) string {
	localTime := checkedAt.In(config.CST())
	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, "### 消耗估算（北京时间）\n> 统计截至：%s\n", localTime.Format("15:04:05"))
	for _, item := range consumption.Items {
		_, _ = fmt.Fprintf(&builder, "> %s 今日：**%s**\n", item.Currency, model.FormatCompact(item.Currency, item.TodayMicros))
		if shouldIncludeYesterday(checkedAt) {
			_, _ = fmt.Fprintf(&builder, "> %s 昨日（%s）：**%s**\n",
				item.Currency, localTime.AddDate(0, 0, -1).Format(time.DateOnly), model.FormatCompact(item.Currency, item.YesterdayMicros))
		}
	}
	builder.WriteString("> 口径：余额快照或累计消费增量估算，非官方账单。\n")
	return builder.String()
}

func shouldIncludeYesterday(checkedAt time.Time) bool {
	switch checkedAt.In(config.CST()).Hour() {
	case 8, 11, 15:
		return true
	default:
		return false
	}
}

func buildHeader(title string, results []model.AccountResult, checkedAt time.Time, lowThresholdMicros, usdToCNYMicros int64) string {
	counts := map[model.Health]int{}
	totals := map[model.Currency]int64{}
	keys := 0
	for _, result := range results {
		counts[result.Health(lowThresholdMicros, usdToCNYMicros)]++
		keys += result.KeyCount
		for _, item := range result.Balances {
			if item.Current != nil {
				totals[item.Currency] += item.Current.Balance.AvailableMicros
			}
		}
	}
	statusParts := []string{fmt.Sprintf("🟢 %d", counts[model.HealthNormal])}
	if counts[model.HealthLow] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("🟡 %d", counts[model.HealthLow]))
	}
	if counts[model.HealthExhausted] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("🔴 %d", counts[model.HealthExhausted]))
	}
	if counts[model.HealthUnavailable] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("⛔ %d", counts[model.HealthUnavailable]))
	}
	if counts[model.HealthError] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("⚠️ %d", counts[model.HealthError]))
	}
	threshold := strings.TrimSuffix(strings.TrimRight(model.Decimal(lowThresholdMicros), "0"), ".")
	rate := strings.TrimSuffix(strings.TrimRight(model.Decimal(usdToCNYMicros), "0"), ".")

	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, `%s
> 检查：%s
> 账号：%d ｜ Key：%d
> 状态：%s
`, title, checkedAt.In(config.CST()).Format("01-02 15:04"), len(results), keys, strings.Join(statusParts, " ｜ "))
	for _, currency := range slices.Sorted(maps.Keys(totals)) {
		_, _ = fmt.Fprintf(&builder, "> %s 可用合计：**%s**\n", currency, model.FormatCompact(currency, totals[currency]))
	}
	_, _ = fmt.Fprintf(&builder, "> 低余额阈值：CNY %s\n> 汇率：人民币 %s:1 美元\n\n", threshold, rate)
	return builder.String()
}

func buildAccountBlock(platform model.Platform, result model.AccountResult, lowThresholdMicros, usdToCNYMicros int64) string {
	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, "### #%d %s\n", result.AccountID, markdownText(result.Name))
	if remark := strings.TrimSpace(result.Remark); remark != "" {
		_, _ = fmt.Fprintf(&builder, "> 备注：%s\n", markdownText(remark))
	}
	if result.UsedKeyName != "" {
		_, _ = fmt.Fprintf(&builder, "> Key：`%s`", markdownText(result.UsedKeyName))
		if result.KeyCount > 1 {
			_, _ = fmt.Fprintf(&builder, " 等 %d 个", result.KeyCount)
		}
		builder.WriteString("\n")
	}
	if result.Health(lowThresholdMicros, usdToCNYMicros) == model.HealthError {
		builder.WriteString("<font color=\"warning\">⚠️ 查询异常</font>\n")
		_, _ = fmt.Fprintf(&builder, "> 错误：%s\n", markdownText(errorMessage(result.Err)))
		writeCurrencyConsumption(&builder, result.Today, "今日估算")
		writeCurrencyConsumption(&builder, result.Yesterday, "昨日估算")
		builder.WriteString("\n")
		return builder.String()
	}

	builder.WriteString(statusText(result.Health(lowThresholdMicros, usdToCNYMicros)) + "\n")
	availableLabel, cashLabel, voucherLabel := "可用", "现金", "代金券"
	switch platform {
	case model.PlatformDeepSeek:
		availableLabel, cashLabel, voucherLabel = "总余额", "充值", "赠金"
	case model.PlatformGLM:
		availableLabel, cashLabel, voucherLabel = "可用额度", "充值", "赠金"
	}
	for _, item := range result.Balances {
		currency := item.Currency
		_, _ = fmt.Fprintf(&builder, "> %s %s：**%s**\n", currency, availableLabel,
			model.FormatCompact(currency, item.Current.Balance.AvailableMicros))
		if item.Current.Balance.CashMicros != 0 {
			_, _ = fmt.Fprintf(&builder, "> %s %s：%s\n", currency, cashLabel, model.FormatCompact(currency, item.Current.Balance.CashMicros))
		}
		if item.Current.Balance.VoucherMicros != 0 {
			_, _ = fmt.Fprintf(&builder, "> %s %s：%s\n", currency, voucherLabel, model.FormatCompact(currency, item.Current.Balance.VoucherMicros))
		}
		if text := changeText(item); text != "" {
			_, _ = fmt.Fprintf(&builder, "> %s 环比：%s\n", currency, text)
		}
		if item.TodayConsumptionMicros > 0 {
			_, _ = fmt.Fprintf(&builder, "> %s 今日估算：**%s**\n", currency, model.FormatCompact(currency, item.TodayConsumptionMicros))
		}
		if item.YesterdayConsumptionMicros > 0 {
			_, _ = fmt.Fprintf(&builder, "> %s 昨日估算：**%s**\n", currency, model.FormatCompact(currency, item.YesterdayConsumptionMicros))
		}
	}
	builder.WriteString("\n")
	return builder.String()
}

func writeCurrencyConsumption(builder *strings.Builder, values map[model.Currency]int64, label string) {
	for _, currency := range slices.Sorted(maps.Keys(values)) {
		if values[currency] > 0 {
			_, _ = fmt.Fprintf(builder, "> %s %s：**%s**\n", currency, label, model.FormatCompact(currency, values[currency]))
		}
	}
}

func statusText(health model.Health) string {
	switch health {
	case model.HealthNormal:
		return `<font color="info">🟢 正常</font>`
	case model.HealthLow:
		return `<font color="warning">🟡 余额不足</font>`
	case model.HealthExhausted:
		return `<font color="warning">🔴 已用尽</font>`
	case model.HealthUnavailable:
		return `<font color="warning">⛔ 平台不可用</font>`
	default:
		return `<font color="warning">⚠️ 查询异常</font>`
	}
}

func changeText(result model.BalanceResult) string {
	switch result.Change() {
	case model.ChangeReplenished:
		delta, _ := result.DeltaMicros()
		suffix := ""
		if result.Current.Balance.AvailableMicros <= 0 {
			suffix = "（仍不可用）"
		} else if result.Previous.Balance.AvailableMicros <= 0 {
			suffix = "（已恢复可用）"
		}
		return "📈 补充 **" + model.FormatCompact(result.Currency, delta) + "**" + suffix
	case model.ChangeConsumption:
		delta, _ := result.DeltaMicros()
		return "📉 **" + model.FormatCompact(result.Currency, -delta) + "**"
	default:
		return ""
	}
}

func errorMessage(err error) string {
	if err == nil {
		return "未生成余额快照"
	}
	return err.Error()
}

func markdownText(text string) string {
	text = strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;", "`", "'", "\r", " ", "\n", " ",
	).Replace(text)
	runes := []rune(text)
	if len(runes) > 120 {
		return string(runes[:120]) + "……"
	}
	return text
}

func truncateUTF8(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	const suffix = "\n> ……（内容已截断）\n"
	if maxBytes <= len(suffix) {
		return "……"
	}
	end := maxBytes - len(suffix)
	for end > 0 && !utf8.ValidString(text[:end]) {
		end--
	}
	return text[:end] + suffix
}
