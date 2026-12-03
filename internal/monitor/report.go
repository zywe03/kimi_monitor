package monitor

import (
	"fmt"
	"math/big"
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
	footer := buildConsumptionFooter(consumption, checkedAt, usdToCNYMicros)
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
		blocks = append(blocks, buildAccountBlock(result, lowThresholdMicros, usdToCNYMicros))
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

func buildConsumptionFooter(consumption model.ConsumptionSummary, checkedAt time.Time, usdToCNYMicros int64) string {
	localTime := checkedAt.In(config.CST())
	var todayMicros, yesterdayMicros int64
	for _, item := range consumption.Items {
		todayMicros += toCNYMicros(item.Currency, item.TodayMicros, usdToCNYMicros)
		yesterdayMicros += toCNYMicros(item.Currency, item.YesterdayMicros, usdToCNYMicros)
	}

	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, "### 消耗统计（北京时间）\n> 今日累计消耗（00:00 至 %s）：**%s**\n",
		localTime.Format("15:04:05"), model.FormatCNY(todayMicros))
	if shouldIncludeYesterday(checkedAt) {
		_, _ = fmt.Fprintf(&builder, "> 昨日总消耗（%s）：**%s**\n",
			localTime.AddDate(0, 0, -1).Format(time.DateOnly), model.FormatCNY(yesterdayMicros))
	}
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
	var totalAvailableMicros int64
	keys := 0
	for _, result := range results {
		counts[result.Health(lowThresholdMicros, usdToCNYMicros)]++
		keys += result.KeyCount
		for _, item := range result.Balances {
			if item.Current != nil {
				totalAvailableMicros += toCNYMicros(item.Currency, item.Current.Balance.AvailableMicros, usdToCNYMicros)
			}
		}
	}
	statusParts := []string{fmt.Sprintf("🟢 正常 %d", counts[model.HealthNormal])}
	if counts[model.HealthLow] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("🟡 预警 %d", counts[model.HealthLow]))
	}
	if counts[model.HealthExhausted] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("🔴 用尽 %d", counts[model.HealthExhausted]))
	}
	if counts[model.HealthUnavailable] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("⛔ 不可用 %d", counts[model.HealthUnavailable]))
	}
	if counts[model.HealthError] > 0 {
		statusParts = append(statusParts, fmt.Sprintf("⚠️ 异常 %d", counts[model.HealthError]))
	}

	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, `%s
> 检查时间：%s
> 账号：%d 个 ｜ Key：%d 个 ｜ %s
> 可用余额合计：**%s**
> 低余额预警线：%s

`, title, checkedAt.In(config.CST()).Format(time.DateTime), len(results), keys, strings.Join(statusParts, " | "),
		model.FormatCNY(totalAvailableMicros), formatWarningThresholdCNY(lowThresholdMicros))
	return builder.String()
}

// formatWarningThresholdCNY 将预警线向上取整到分，固定保留两位小数。
func formatWarningThresholdCNY(micros int64) string {
	const microsPerCent = model.MicrosPerUnit / 100
	cents := micros / microsPerCent
	if micros%microsPerCent > 0 {
		cents++
	}
	sign := ""
	if cents < 0 {
		sign = "-"
		cents = -cents
	}
	return fmt.Sprintf("%s¥%d.%02d", sign, cents/100, cents%100)
}

func buildAccountBlock(result model.AccountResult, lowThresholdMicros, usdToCNYMicros int64) string {
	var builder strings.Builder
	_, _ = fmt.Fprintf(&builder, "### #%d `%s`\n", result.AccountID, markdownText(result.Name))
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

	health := result.Health(lowThresholdMicros, usdToCNYMicros)
	if health == model.HealthError {
		builder.WriteString("<font color=\"warning\">⚠️ 查询异常</font>\n")
		_, _ = fmt.Fprintf(&builder, "> 错误：%s\n", markdownText(errorMessage(result.Err)))
		writeConsumption(&builder, accountTodayConsumptionCNY(result, usdToCNYMicros), "当日总消耗")
		writeConsumption(&builder, accountYesterdayConsumptionCNY(result, usdToCNYMicros), "昨日总消耗")
		builder.WriteString("\n")
		return builder.String()
	}

	consumption := summarizeAccountConsumption(result, usdToCNYMicros)
	available := currentAvailableCNY(result, usdToCNYMicros)
	if !consumption.detected {
		_, _ = fmt.Fprintf(&builder, "%s　可用余额：**%s**\n\n", statusText(health), model.FormatCNY(available))
		return builder.String()
	}

	_, _ = fmt.Fprintf(&builder, "%s　可用余额：**%s**\n", statusText(health), model.FormatCNY(available))
	_, _ = fmt.Fprintf(&builder, "> 📉 消耗 **%s**\n", model.FormatCNY(consumption.consumedMicros))
	_, _ = fmt.Fprintf(&builder, "> 当日总消耗：**%s**\n", model.FormatCNY(consumption.todayMicros))
	if consumption.previousCheckedAt.IsZero() {
		_, _ = fmt.Fprintf(&builder, "> 上次可用：%s\n", model.FormatCNY(consumption.previousMicros))
	} else {
		_, _ = fmt.Fprintf(&builder, "> 上次可用：%s（%s）\n", model.FormatCNY(consumption.previousMicros),
			consumption.previousCheckedAt.In(config.CST()).Format(time.DateTime))
	}
	builder.WriteString("\n")
	return builder.String()
}

type accountConsumption struct {
	detected          bool
	consumedMicros    int64
	previousMicros    int64
	todayMicros       int64
	previousCheckedAt time.Time
}

func summarizeAccountConsumption(result model.AccountResult, usdToCNYMicros int64) accountConsumption {
	summary := accountConsumption{todayMicros: accountTodayConsumptionCNY(result, usdToCNYMicros)}
	for _, item := range result.Balances {
		if item.Current == nil {
			continue
		}
		previousAvailable := item.Current.Balance.AvailableMicros
		if item.Previous != nil {
			previousAvailable = item.Previous.Balance.AvailableMicros
			if item.Previous.CheckedAt.After(summary.previousCheckedAt) {
				summary.previousCheckedAt = item.Previous.CheckedAt
			}
		}
		summary.previousMicros += toCNYMicros(item.Currency, previousAvailable, usdToCNYMicros)
		if item.Change() != model.ChangeConsumption {
			continue
		}
		delta, _ := item.DeltaMicros()
		summary.consumedMicros += toCNYMicros(item.Currency, -delta, usdToCNYMicros)
		summary.detected = true
	}
	return summary
}

func currentAvailableCNY(result model.AccountResult, usdToCNYMicros int64) int64 {
	var total int64
	for _, item := range result.Balances {
		if item.Current != nil {
			total += toCNYMicros(item.Currency, item.Current.Balance.AvailableMicros, usdToCNYMicros)
		}
	}
	return total
}

func accountTodayConsumptionCNY(result model.AccountResult, usdToCNYMicros int64) int64 {
	if result.Today != nil {
		return currencyMapTotalCNY(result.Today, usdToCNYMicros)
	}
	var total int64
	for _, item := range result.Balances {
		total += toCNYMicros(item.Currency, item.TodayConsumptionMicros, usdToCNYMicros)
	}
	return total
}

func accountYesterdayConsumptionCNY(result model.AccountResult, usdToCNYMicros int64) int64 {
	if result.Yesterday != nil {
		return currencyMapTotalCNY(result.Yesterday, usdToCNYMicros)
	}
	var total int64
	for _, item := range result.Balances {
		total += toCNYMicros(item.Currency, item.YesterdayConsumptionMicros, usdToCNYMicros)
	}
	return total
}

func currencyMapTotalCNY(values map[model.Currency]int64, usdToCNYMicros int64) int64 {
	var total int64
	for currency, micros := range values {
		total += toCNYMicros(currency, micros, usdToCNYMicros)
	}
	return total
}

func writeConsumption(builder *strings.Builder, micros int64, label string) {
	if micros > 0 {
		_, _ = fmt.Fprintf(builder, "> %s：**%s**\n", label, model.FormatCNY(micros))
	}
}

// toCNYMicros 将金额折算为 CNY 微单位，中间计算使用大整数并四舍五入。
func toCNYMicros(currency model.Currency, micros, usdToCNYMicros int64) int64 {
	if currency != model.CurrencyUSD {
		return micros
	}
	unit := big.NewInt(model.MicrosPerUnit)
	product := new(big.Int).Mul(big.NewInt(micros), big.NewInt(usdToCNYMicros))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(product, unit, remainder)
	twiceRemainder := new(big.Int).Lsh(new(big.Int).Abs(remainder), 1)
	if twiceRemainder.Cmp(unit) >= 0 {
		if product.Sign() < 0 {
			quotient.Sub(quotient, big.NewInt(1))
		} else {
			quotient.Add(quotient, big.NewInt(1))
		}
	}
	return quotient.Int64()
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
