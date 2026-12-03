package deepseek

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

const (
	maxResponseBytes = 1 << 20
	maxErrorBody     = 64 << 10
	balanceURL       = "https://api.deepseek.com/user/balance"
)

// Client 调用 DeepSeek 开放平台固定官方余额端点。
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

type errorDetail struct {
	Message string `json:"message"`
}

type balanceResponse struct {
	IsAvailable  *bool         `json:"is_available"`
	BalanceInfos []balanceInfo `json:"balance_infos"`
}

type balanceInfo struct {
	Currency        string  `json:"currency"`
	TotalBalance    *string `json:"total_balance"`
	GrantedBalance  *string `json:"granted_balance"`
	ToppedUpBalance *string `json:"topped_up_balance"`
}

// FetchBalance 查询账号余额，并将 API 字符串金额转换为整数微单位。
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
		return model.BalanceBatch{}, fmt.Errorf("请求 DeepSeek 余额接口失败: %w", err)
	}
	defer response.Body.Close()

	body := io.LimitReader(response.Body, maxResponseBytes)
	if response.StatusCode != http.StatusOK {
		limited, readErr := io.ReadAll(io.LimitReader(body, maxErrorBody+1))
		// 部分响应可能正好在令牌中间结束，不能作为可安全脱敏的完整文本。
		if readErr != nil || len(limited) > maxErrorBody {
			return model.BalanceBatch{}, fmt.Errorf("DeepSeek API 返回 HTTP %d，错误详情读取不完整", response.StatusCode)
		}
		var payload struct {
			Error *errorDetail `json:"error"`
		}
		_ = json.Unmarshal(limited, &payload)
		message := "无错误详情"
		if payload.Error != nil && payload.Error.Message != "" {
			message = payload.Error.Message
		} else if text := strings.TrimSpace(string(limited)); text != "" {
			message = text
		}
		runes := []rune(redactToken(message, token))
		return model.BalanceBatch{}, fmt.Errorf("DeepSeek API 返回 HTTP %d: %s", response.StatusCode, string(runes[:min(len(runes), 256)]))
	}

	var payload balanceResponse
	if err := json.UnmarshalRead(body, &payload); err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 DeepSeek 余额响应失败: %s", redactToken(err.Error(), token))
	}
	if len(payload.BalanceInfos) == 0 {
		return model.BalanceBatch{}, fmt.Errorf("DeepSeek 余额响应至少需要一条 balance_infos")
	}

	seen := make(map[model.Currency]struct{}, len(payload.BalanceInfos))
	balances := make([]model.CurrencyBalance, 0, len(payload.BalanceInfos))
	for index, info := range payload.BalanceInfos {
		currency, err := model.ParseCurrency(info.Currency)
		if err != nil {
			return model.BalanceBatch{}, fmt.Errorf("DeepSeek 第 %d 条余额币种无效: %s", index+1, redactToken(err.Error(), token))
		}
		if _, ok := seen[currency]; ok {
			return model.BalanceBatch{}, fmt.Errorf("DeepSeek 余额响应包含重复币种 %s", currency)
		}
		seen[currency] = struct{}{}

		available, err := parseAmount("total_balance", info.TotalBalance, token)
		if err != nil {
			return model.BalanceBatch{}, err
		}
		voucher, err := parseAmount("granted_balance", info.GrantedBalance, token)
		if err != nil {
			return model.BalanceBatch{}, err
		}
		cash, err := parseAmount("topped_up_balance", info.ToppedUpBalance, token)
		if err != nil {
			return model.BalanceBatch{}, err
		}
		balances = append(balances, model.CurrencyBalance{
			Currency: currency,
			Balance: model.Balance{
				AvailableMicros: available,
				VoucherMicros:   voucher,
				CashMicros:      cash,
			},
		})
	}
	slices.SortFunc(balances, func(a, b model.CurrencyBalance) int {
		return cmp.Compare(a.Currency, b.Currency)
	})
	return model.BalanceBatch{
		Balances:    balances,
		IsAvailable: payload.IsAvailable,
	}, nil
}

func parseAmount(field string, value *string, token string) (int64, error) {
	if value == nil {
		return 0, fmt.Errorf("DeepSeek 余额响应缺少 %s 字段", field)
	}
	micros, err := model.ParseMicros(*value)
	if err != nil {
		return 0, fmt.Errorf("解析 %s 失败: %s", field, redactToken(err.Error(), token))
	}
	return micros, nil
}

// redactToken 防止异常的上游错误响应把 Authorization 令牌回显到日志或报告。
func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[已隐藏]")
}
