package kimi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

const (
	maxResponseBytes = 1 << 20
	balanceURL       = "https://api.moonshot.cn/v1/users/me/balance"
)

// Client 调用 Kimi 开放平台固定官方余额端点。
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
	Type    string `json:"type"`
	Code    string `json:"code"`
}

type balanceResponse struct {
	Code   *int         `json:"code"`
	Status *bool        `json:"status"`
	Scode  string       `json:"scode"`
	Error  *errorDetail `json:"error"`
	Data   *struct {
		Available json.Number `json:"available_balance"`
		Voucher   json.Number `json:"voucher_balance"`
		Cash      json.Number `json:"cash_balance"`
	} `json:"data"`
}

// FetchBalance 查询账号余额，并将 API 数字转换为整数微单位。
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
		return model.BalanceBatch{}, fmt.Errorf("请求 Kimi 余额接口失败: %w", err)
	}
	defer response.Body.Close()

	body := io.LimitReader(response.Body, maxResponseBytes)
	if response.StatusCode != http.StatusOK {
		const maxErrorBody = 64 << 10
		limited, readErr := io.ReadAll(io.LimitReader(body, maxErrorBody+1))
		if readErr != nil || len(limited) > maxErrorBody {
			return model.BalanceBatch{}, fmt.Errorf("Kimi API 返回 HTTP %d，错误详情读取不完整", response.StatusCode)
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
		return model.BalanceBatch{}, fmt.Errorf("Kimi API 返回 HTTP %d: %s", response.StatusCode, string(runes[:min(len(runes), 256)]))
	}

	var payload balanceResponse
	decoder := json.NewDecoder(body)
	if err := decoder.Decode(&payload); err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 Kimi 余额响应失败: %s", redactToken(err.Error(), token))
	}
	if payload.Code == nil || payload.Status == nil {
		return model.BalanceBatch{}, fmt.Errorf("Kimi 余额响应缺少 code 或 status 字段")
	}
	if *payload.Code != 0 || !*payload.Status {
		message := "未知业务错误"
		if payload.Error != nil && payload.Error.Message != "" {
			message = payload.Error.Message
		}
		return model.BalanceBatch{}, fmt.Errorf("Kimi API 业务错误(code=%d, scode=%s): %s",
			*payload.Code, redactToken(payload.Scode, token), redactToken(message, token))
	}
	if payload.Data == nil {
		return model.BalanceBatch{}, fmt.Errorf("Kimi 余额响应缺少 data 字段")
	}

	available, err := model.ParseMicros(payload.Data.Available.String())
	if err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 available_balance 失败: %w", err)
	}
	voucher, err := model.ParseMicros(payload.Data.Voucher.String())
	if err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 voucher_balance 失败: %w", err)
	}
	cash, err := model.ParseMicros(payload.Data.Cash.String())
	if err != nil {
		return model.BalanceBatch{}, fmt.Errorf("解析 cash_balance 失败: %w", err)
	}
	return model.BalanceBatch{
		Balances: []model.CurrencyBalance{
			{
				Currency: model.CurrencyCNY,
				Balance: model.Balance{
					AvailableMicros: available,
					VoucherMicros:   voucher,
					CashMicros:      cash,
				},
			},
		},
	}, nil
}

func redactToken(text, token string) string {
	if token == "" {
		return text
	}
	return strings.ReplaceAll(text, token, "[已隐藏]")
}
