package deepseek

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/AyakuraYuki/balancescope/internal/model"
)

func TestNewClientUsesProductionDefaults(t *testing.T) {
	t.Parallel()
	client := NewClient(nil)
	if client.endpoint != "https://api.deepseek.com/user/balance" {
		t.Fatalf("生产端点 = %q", client.endpoint)
	}
	if client.httpClient.Timeout != 20*time.Second {
		t.Fatalf("默认超时 = %v", client.httpClient.Timeout)
	}
	if client.httpClient.CheckRedirect == nil {
		t.Fatal("必须显式禁止自动跟随重定向")
	}
}

func TestFetchBalanceDocumentExampleAndHeaders(t *testing.T) {
	t.Parallel()
	const token = "sk-deepseek-document-example"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodGet {
			t.Errorf("请求方法 = %s", request.Method)
		}
		if request.URL.Path != "/user/balance" {
			t.Errorf("请求路径 = %s", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer "+token {
			t.Error("Authorization 请求头不正确")
		}
		if request.Header.Get("Accept") != "application/json" {
			t.Errorf("Accept 请求头 = %q", request.Header.Get("Accept"))
		}
		if request.Header.Get("User-Agent") != "balancescope/1.0" {
			t.Errorf("User-Agent 请求头 = %q", request.Header.Get("User-Agent"))
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(writer, `{
			"is_available": true,
			"balance_infos": [{
				"currency": "CNY",
				"total_balance": "110.00",
				"granted_balance": "10.00",
				"topped_up_balance": "100.00"
			}]
		}`)
	}))
	t.Cleanup(server.Close)

	batch, err := newClient(server.URL+"/user/balance", server.Client()).FetchBalance(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	want := model.BalanceBatch{
		Balances: []model.CurrencyBalance{{
			Currency: model.CurrencyCNY,
			Balance: model.Balance{
				AvailableMicros: 110_000_000,
				VoucherMicros:   10_000_000,
				CashMicros:      100_000_000,
			},
		}},
		IsAvailable: new(true),
	}
	if !reflect.DeepEqual(batch, want) {
		t.Fatalf("文档示例解析结果 = %+v，期望 %+v", batch, want)
	}
}

func TestFetchBalanceSortsCurrencies(t *testing.T) {
	t.Parallel()
	client := newBalanceTestClient(t, http.StatusOK, `{
		"is_available": true,
		"balance_infos": [
			{"currency":"USD","total_balance":"20.000001","granted_balance":"1","topped_up_balance":"19.000001"},
			{"currency":"CNY","total_balance":"10.5","granted_balance":"0.5","topped_up_balance":"10"}
		]
	}`)
	batch, err := client.FetchBalance(t.Context(), "test-token")
	if err != nil {
		t.Fatal(err)
	}
	want := []model.CurrencyBalance{
		{
			Currency: model.CurrencyCNY,
			Balance: model.Balance{
				AvailableMicros: 10_500_000,
				VoucherMicros:   500_000,
				CashMicros:      10_000_000,
			},
		},
		{
			Currency: model.CurrencyUSD,
			Balance: model.Balance{
				AvailableMicros: 20_000_001,
				VoucherMicros:   1_000_000,
				CashMicros:      19_000_001,
			},
		},
	}
	if !reflect.DeepEqual(batch.Balances, want) {
		t.Fatalf("多币种结果 = %+v，期望按币种排序为 %+v", batch.Balances, want)
	}
}

func TestFetchBalancePreservesAvailability(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		availability string
		want         *bool
	}{
		{
			name:         "false",
			availability: `"is_available":false,`,
			want:         new(false),
		},
		{
			name: "missing",
			want: nil,
		},
		{
			name:         "null",
			availability: `"is_available":null,`,
			want:         nil,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := `{` + test.availability + `"balance_infos":[{"currency":"CNY","total_balance":"1","granted_balance":"2","topped_up_balance":"3"}]}`
			client := newBalanceTestClient(t, http.StatusOK, body)
			batch, err := client.FetchBalance(t.Context(), "test-token")
			if err != nil {
				t.Fatalf("is_available=false 或 nil 不是查询错误: %v", err)
			}
			if !reflect.DeepEqual(batch.IsAvailable, test.want) {
				t.Fatalf("is_available = %v，期望 %v", batch.IsAvailable, test.want)
			}
			if len(batch.Balances) != 1 {
				t.Fatalf("可用状态不应改变成功余额: %+v", batch)
			}
		})
	}
}

func TestFetchBalanceRejectsInvalidResponses(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name string
		body string
	}{
		{
			name: "empty array",
			body: `{"balance_infos":[]}`,
		},
		{
			name: "missing array",
			body: `{}`,
		},
		{
			name: "duplicate currency",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"1","granted_balance":"2","topped_up_balance":"3"},{"currency":"CNY","total_balance":"4","granted_balance":"5","topped_up_balance":"6"}]}`,
		},
		{
			name: "unknown currency",
			body: `{"balance_infos":[{"currency":"EUR","total_balance":"1","granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "currency is case sensitive",
			body: `{"balance_infos":[{"currency":"cny","total_balance":"1","granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "missing currency",
			body: `{"balance_infos":[{"total_balance":"1","granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "missing total",
			body: `{"balance_infos":[{"currency":"CNY","granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "missing granted",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"1","topped_up_balance":"3"}]}`,
		},
		{
			name: "missing topped up",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"1","granted_balance":"2"}]}`,
		},
		{
			name: "null amount",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":null,"granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "invalid amount",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"not-a-number","granted_balance":"2","topped_up_balance":"3"}]}`,
		},
		{
			name: "excess precision",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"1","granted_balance":"0.0000001","topped_up_balance":"3"}]}`,
		},
		{
			name: "numeric amount",
			body: `{"balance_infos":[{"currency":"CNY","total_balance":"1","granted_balance":"2","topped_up_balance":3}]}`,
		},
		{
			name: "invalid JSON",
			body: `{"balance_infos":[`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newBalanceTestClient(t, http.StatusOK, test.body)
			batch, err := client.FetchBalance(t.Context(), "test-token")
			if err == nil {
				t.Fatalf("无效响应不应成功: %+v", batch)
			}
			if len(batch.Balances) != 0 || batch.IsAvailable != nil {
				t.Fatalf("失败时不得返回部分成功结果: %+v", batch)
			}
		})
	}
}

func TestFetchBalanceRedactsHTTPError(t *testing.T) {
	t.Parallel()
	const token = "sk-deepseek-secret-never-in-an-error"
	for _, test := range []struct {
		name            string
		body            string
		wantPlaceholder bool
	}{
		{
			name:            "JSON error",
			body:            `{"error":{"message":"令牌 ` + token + ` 无效"}}`,
			wantPlaceholder: true,
		},
		{
			name:            "plain error",
			body:            "authentication failed for " + token,
			wantPlaceholder: true,
		},
		{
			name:            "redact before truncation",
			body:            strings.Repeat("x", 250) + token,
			wantPlaceholder: true,
		},
		{
			name: "partial token beyond read limit",
			body: strings.Repeat("x", maxErrorBody-8) + token,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := newBalanceTestClient(t, http.StatusUnauthorized, test.body)
			_, err := client.FetchBalance(t.Context(), token)
			if err == nil || !strings.Contains(err.Error(), "401") {
				t.Fatalf("应保留 HTTP 401 错误: %v", err)
			}
			if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), token[:5]) {
				t.Fatalf("错误不得包含完整或半截令牌: %v", err)
			}
			if test.wantPlaceholder && !strings.Contains(err.Error(), "[已隐藏]") {
				t.Fatalf("完整错误正文应先脱敏: %v", err)
			}
		})
	}
}

func TestFetchBalanceRedactsJSONError(t *testing.T) {
	t.Parallel()
	const token = "sk-deepseek-json-error-token"
	client := newBalanceTestClient(t, http.StatusOK, `{"is_available":"`+token+`","balance_infos":[]}`)
	_, err := client.FetchBalance(t.Context(), token)
	if err == nil {
		t.Fatal("非法 JSON 字段类型应报错")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("JSON 解析错误不得回显令牌: %v", err)
	}
}

func TestFetchBalanceDoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/user/balance" {
			t.Errorf("重定向后不应请求 %s", request.URL.Path)
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(writer, request, "/other", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	client := newClient(server.URL+"/user/balance", server.Client())
	if _, err := client.FetchBalance(t.Context(), "test-only"); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatalf("应返回初始 307 响应错误: %v", err)
	}
}

func newBalanceTestClient(t *testing.T, status int, body string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(status)
		_, _ = fmt.Fprint(writer, body)
	}))
	t.Cleanup(server.Close)
	return newClient(server.URL+"/user/balance", server.Client())
}
