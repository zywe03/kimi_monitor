package bigmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

const (
	maxResponseBytes = 1 << 20
	maxErrorBody     = 64 << 10
	balanceURL       = "https://www.bigmodel.cn/api/biz/account/query-customer-account-report"
)

// Client 调用智谱开放平台固定官方余额端点。
type Client struct {
	endpoint   string
	httpClient *http.Client
}

func NewClient(httpClient *http.Client) *Client { return newClient(balanceURL, httpClient) }

// newClient 只供包内测试替换端点，不作为运行时配置暴露。
func newClient(endpoint string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	client := *httpClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Client{
		endpoint:   endpoint,
		httpClient: &client,
	}
}

type balanceResponse struct {
	Code    *int   `json:"code"`
	Msg     string `json:"msg"`
	Success *bool  `json:"success"`
	Data    *struct {
		CreditStatus           *string          `json:"creditStatus"`
		AvailableBalance       *json.RawMessage `json:"availableBalance"`
		AvailableCreditBalance *json.RawMessage `json:"availableCreditBalance"`
		TotalSpendAmount       *json.RawMessage `json:"totalSpendAmount"`
	} `json:"data"`
}

// FetchBalance 查询账号余额；信用模式读可用信用额度，否则读账户可用余额。
func (c *Client) FetchBalance(ctx context.Context, token string) (model.BalanceBatch, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return model.BalanceBatch{}, fmt.Errorf("创建余额请求失败: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "balancescope/1.0")

	response, err := c.httpClient.Do(request)
	if err != nil {
		if urlError, ok := errors.AsType[*url.Error](err); ok {
			err = urlError.Err
		}
		if message := redactToken(err.Error(), token); message != err.Error() {
			err = errors.New(message)
		}
		return model.BalanceBatch{}, fmt.Errorf("请求 GLM 余额接口失败: %w", err)
	}
	defer response.Body.Close()

	body := io.LimitReader(response.Body, maxResponseBytes+1)
	if response.StatusCode != http.StatusOK {
		limited, readErr := io.ReadAll(io.LimitReader(body, maxErrorBody+1))
		if readErr != nil || len(limited) > maxErrorBody {
			return model.BalanceBatch{}, fmt.Errorf("GLM API 返回 HTTP %d，错误详情读取不完整", response.StatusCode)
		}
		var payload struct {
			Msg string `json:"msg"`
		}
		_ = json.Unmarshal(limited, &payload)
		message := "无错误详情"
		if payload.Msg != "" {
			message = payload.Msg
		} else if text := strings.TrimSpace(string(limited)); text != "" {
			message = text
		}
		return model.BalanceBatch{}, fmt.Errorf("GLM API 返回 HTTP %d: %s",
			response.StatusCode, truncateRunes(redactToken(message, token), 256))
	}

	raw, err := io.ReadAll(body)
	if err != nil {
		return model.BalanceBatch{}, fmt.Errorf("读取 GLM 余额响应失败: %s", redactToken(err.Error(), token))
	}
	if len(raw) > maxResponseBytes {
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应超过 %d 字节大小限制", maxResponseBytes)
	}
	var payload balanceResponse
	if err := json.Unmarshal(raw, &payload); err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 GLM 余额响应失败: %s", redactToken(err.Error(), token))
	}
	if payload.Code == nil {
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应缺少 code 字段")
	}
	if *payload.Code != 200 || (payload.Success != nil && !*payload.Success) {
		return model.BalanceBatch{}, fmt.Errorf("GLM API 业务错误(code=%d): %s",
			*payload.Code, truncateRunes(redactToken(payload.Msg, token), 256))
	}
	if payload.Success == nil {
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应缺少 success 字段")
	}
	if payload.Data == nil {
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应缺少 data 字段")
	}

	availableField := "availableBalance"
	availableValue := payload.Data.AvailableBalance
	if payload.Data.CreditStatus == nil {
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应缺少 creditStatus 字段")
	}
	switch *payload.Data.CreditStatus {
	case "ENABLE":
		availableField = "availableCreditBalance"
		availableValue = payload.Data.AvailableCreditBalance
	case "NOT_OPEN":
	default:
		return model.BalanceBatch{}, fmt.Errorf("GLM 余额响应 creditStatus 无效: %q",
			truncateRunes(redactToken(*payload.Data.CreditStatus, token), 64))
	}
	// 先确认是 JSON 数字，避免把字符串金额报成笼统的解析失败。
	for _, field := range []struct {
		name  string
		value *json.RawMessage
	}{
		{"totalSpendAmount", payload.Data.TotalSpendAmount},
		{"availableBalance", payload.Data.AvailableBalance},
		{"availableCreditBalance", payload.Data.AvailableCreditBalance},
	} {
		if field.value == nil {
			continue
		}
		if text := string(*field.value); text[0] != '-' && (text[0] < '0' || text[0] > '9') {
			return model.BalanceBatch{}, fmt.Errorf("解析 GLM 余额响应失败: 字段 %s 必须是 JSON 数字", field.name)
		}
	}
	spent, err := amountMicros("totalSpendAmount", payload.Data.TotalSpendAmount, token)
	if err != nil {
		return model.BalanceBatch{}, err
	}
	available, err := amountMicros(availableField, availableValue, token)
	if err != nil {
		return model.BalanceBatch{}, err
	}

	return model.BalanceBatch{
		Balances: []model.CurrencyBalance{{
			Currency: model.CurrencyCNY,
			Balance: model.Balance{
				AvailableMicros: available,
				SpentMicros:     spent,
			},
		}},
	}, nil
}

// amountMicros 将上游裸数字四舍五入到微单位，.5 向远离零的方向取整。
func amountMicros(field string, value *json.RawMessage, token string) (int64, error) {
	if value == nil {
		return 0, fmt.Errorf("GLM 余额响应缺少 %s 字段", field)
	}
	literal := strings.TrimSpace(string(*value))
	r, ok := new(big.Rat).SetString(literal)
	if !ok {
		return 0, fmt.Errorf("解析 GLM 余额字段 %s 失败: 无效金额 %q", field, truncateRunes(redactToken(literal, token), 256))
	}
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt64(model.MicrosPerUnit))
	if !scaled.IsInt() {
		micros, remainder := new(big.Int), new(big.Int)
		micros.QuoRem(scaled.Num(), scaled.Denom(), remainder)
		twiceRemainder := new(big.Int).Abs(remainder)
		twiceRemainder.Lsh(twiceRemainder, 1)
		if twiceRemainder.Cmp(scaled.Denom()) >= 0 {
			if scaled.Sign() < 0 {
				micros.Sub(micros, big.NewInt(1))
			} else {
				micros.Add(micros, big.NewInt(1))
			}
		}
		scaled.SetInt(micros)
	}
	if !scaled.Num().IsInt64() {
		return 0, fmt.Errorf("GLM 余额字段 %s 金额 %q 超出支持范围", field, truncateRunes(redactToken(literal, token), 256))
	}
	return scaled.Num().Int64(), nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	return string(runes[:min(len(runes), limit)])
}

func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[已隐藏]")
}
