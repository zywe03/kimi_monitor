package bigmodel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

const testToken = "glm-test-token"

const (
	responseEmpty   = `{"code":200,"msg":"操作成功","data":{"balance":0E-9,"rechargeAmount":0.000000,"giveAmount":0.000000,"totalSpendAmount":0E-9,"todaySpendAmount":null,"availableBalance":0E-9,"frozenBalance":0E-9,"creditBalance":null,"availableCreditBalance":null,"creditStatus":"NOT_OPEN","modelSpendAmountList":null,"isKA":false},"success":true}`
	responseCredit  = `{"code":200,"msg":"操作成功","data":{"balance":-248657.053289808,"rechargeAmount":0.000000,"giveAmount":20.364234,"totalSpendAmount":248677.417523808,"todaySpendAmount":null,"availableBalance":-248657.053289808,"frozenBalance":0E-9,"creditBalance":911906.915928778,"availableCreditBalance":911906.915928778,"creditStatus":"ENABLE","modelSpendAmountList":null,"isKA":true},"success":true}`
	responseBalance = `{"code":200,"msg":"操作成功","data":{"balance":29.938992400,"rechargeAmount":31.000000,"giveAmount":0.000000,"totalSpendAmount":1.061007600,"todaySpendAmount":null,"availableBalance":29.938992400,"frozenBalance":0E-9,"creditBalance":null,"availableCreditBalance":null,"creditStatus":"NOT_OPEN","modelSpendAmountList":null,"isKA":false},"success":true}`
)

func TestClientDefaults(t *testing.T) {
	t.Parallel()
	client := NewClient(nil)
	if client.endpoint != balanceURL {
		t.Fatalf("默认端点 = %q", client.endpoint)
	}
	if client.httpClient.Timeout != 20*time.Second {
		t.Fatalf("默认超时 = %s", client.httpClient.Timeout)
	}
	request, err := http.NewRequest(http.MethodGet, balanceURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.httpClient.CheckRedirect(request, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Fatalf("默认重定向策略 = %v", err)
	}

	// CLI 各平台客户端共用同一个 http.Client，构造时不得修改调用方配置。
	original := &http.Client{Timeout: 3 * time.Second}
	copied := NewClient(original)
	if copied.httpClient == original || original.CheckRedirect != nil || copied.httpClient.Timeout != 3*time.Second {
		t.Fatal("NewClient 应复制 http.Client 且不修改调用方配置")
	}
}

func TestFetchBalanceRealResponses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		body      string
		available int64
		spent     int64
	}{
		{name: "零余额", body: responseEmpty, available: 0, spent: 0},
		{name: "信用模式", body: responseCredit, available: 911_906_915_929, spent: 248_677_417_524},
		{name: "余额模式", body: responseBalance, available: 29_938_992, spent: 1_061_008},
		{name: "大小恰好达到上限", body: responseBalance + strings.Repeat(" ", maxResponseBytes-len(responseBalance)), available: 29_938_992, spent: 1_061_008},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			client := newTestClient(t, test.body)
			batch, err := client.FetchBalance(t.Context(), testToken)
			if err != nil {
				t.Fatal(err)
			}
			if len(batch.Balances) != 1 || batch.Balances[0].Currency != "CNY" {
				t.Fatalf("GLM 应返回单条 CNY 余额: %+v", batch)
			}
			got := batch.Balances[0].Balance
			if got.AvailableMicros != test.available || got.SpentMicros != test.spent ||
				got.CashMicros != 0 || got.VoucherMicros != 0 {
				t.Fatalf("余额转换错误: %+v", got)
			}
		})
	}
}

func TestFetchBalanceErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		body     string
		contains []string
	}{
		{
			name:     "业务错误且无 data",
			body:     `{"code":1000,"msg":"身份验证失败。","success":false}`,
			contains: []string{"1000", "身份验证失败"},
		},
		{
			name:     "业务状态失败但含有效金额",
			body:     `{"code":200,"msg":"失败","success":false,"data":{"creditStatus":"NOT_OPEN","availableBalance":1,"totalSpendAmount":2}}`,
			contains: []string{"业务错误"},
		},
		{
			name:     "未知信用状态",
			body:     `{"code":200,"success":true,"data":{"creditStatus":"UNKNOWN","availableBalance":1,"availableCreditBalance":20,"totalSpendAmount":2}}`,
			contains: []string{"creditStatus"},
		},
		{
			name:     "缺少信用状态",
			body:     `{"code":200,"success":true,"data":{"availableBalance":1,"totalSpendAmount":2}}`,
			contains: []string{"creditStatus"},
		},
		{
			name:     "业务错误脱敏",
			body:     `{"code":401,"success":false,"msg":"` + testToken + `"}`,
			contains: []string{"[已隐藏]"},
		},
		{
			name:     "信用模式缺少可用信用额度",
			body:     `{"code":200,"msg":"ok","success":true,"data":{"creditStatus":"ENABLE","availableBalance":1,"availableCreditBalance":null,"totalSpendAmount":2}}`,
			contains: []string{"availableCreditBalance"},
		},
		{
			name:     "余额模式缺少可用余额",
			body:     `{"code":200,"msg":"ok","success":true,"data":{"creditStatus":"NOT_OPEN","totalSpendAmount":2}}`,
			contains: []string{"availableBalance"},
		},
		{
			name:     "缺少累计消费",
			body:     `{"code":200,"msg":"ok","success":true,"data":{"creditStatus":"NOT_OPEN","availableBalance":1}}`,
			contains: []string{"totalSpendAmount"},
		},
		{
			name:     "数字字符串金额",
			body:     `{"code":200,"msg":"ok","success":true,"data":{"creditStatus":"NOT_OPEN","availableBalance":"29.938992400","totalSpendAmount":"1.061007600"}}`,
			contains: []string{"必须是 JSON 数字"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			client := newTestClient(t, test.body)
			batch, err := client.FetchBalance(t.Context(), testToken)
			if err == nil {
				t.Fatal("期望请求失败")
			}
			for _, want := range test.contains {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("错误 %q 未包含 %q", err, want)
				}
			}
			if strings.Contains(err.Error(), testToken) {
				t.Fatal("错误不得包含 API Key")
			}
			if len(batch.Balances) != 0 {
				t.Fatalf("失败时不得返回部分结果: %+v", batch)
			}
		})
	}
}

func TestHTTPErrorRedactsTokenAndTruncates(t *testing.T) {
	t.Parallel()
	const token = "glm-credential-never-in-a-report"
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(writer, `{"msg":"身份验证失败：%s %s"}`, token, strings.Repeat("长", 300))
	}))
	t.Cleanup(server.Close)
	client := newClient(server.URL+"/balance", server.Client())
	batch, err := client.FetchBalance(context.Background(), token)
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "[已隐藏]") ||
		strings.Contains(err.Error(), token) {
		t.Fatalf("HTTP 错误应脱敏: %v", err)
	}
	if len(batch.Balances) != 0 {
		t.Fatalf("失败时不得返回部分结果: %+v", batch)
	}
	_, message, ok := strings.Cut(err.Error(), ": ")
	if !ok || utf8.RuneCountInString(message) > 256 {
		t.Fatalf("错误详情应截断到 256 rune: %q", message)
	}
}

func TestBalanceDoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/balance" {
			t.Error("余额端点重定向后不应再次请求")
			writer.WriteHeader(http.StatusNoContent)
			return
		}
		http.Redirect(writer, request, "/other", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	client := newClient(server.URL+"/balance", server.Client())
	if _, err := client.FetchBalance(t.Context(), "test-only"); err == nil || !strings.Contains(err.Error(), "307") {
		t.Fatal("应返回初始重定向状态")
	}
}

func TestAmountMicrosRoundsHalfAwayFromZero(t *testing.T) {
	t.Parallel()
	tests := []struct {
		literal string
		want    int64
		wantErr bool
	}{
		{literal: "29.938992400", want: 29_938_992},
		{literal: "1.061007600", want: 1_061_008},
		{literal: "248677.417523808", want: 248_677_417_524},
		{literal: "0.0000005", want: 1},
		{literal: "-0.0000005", want: -1},
		{literal: "0E-9", want: 0},
		{literal: "1e-6", want: 1},
		{literal: "1e30", wantErr: true},
		{literal: "not-a-number", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.literal, func(t *testing.T) {
			t.Parallel()
			number := json.RawMessage(test.literal)
			got, err := amountMicros("availableBalance", &number, "")
			if test.wantErr {
				if err == nil || !strings.Contains(err.Error(), "availableBalance") {
					t.Fatalf("期望带字段名的错误，实际 = %v", err)
				}
				return
			}
			if err != nil || got != test.want {
				t.Fatalf("amountMicros(%q) = %d, %v，期望 %d", test.literal, got, err, test.want)
			}
		})
	}
}

func newTestClient(t *testing.T, body string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/biz/account/query-customer-account-report" {
			t.Errorf("请求路径 = %s", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("Authorization 请求头不正确")
		}
		if request.Header.Get("Accept") != "application/json" {
			t.Error("Accept 请求头不正确")
		}
		if request.Header.Get("User-Agent") != "balancescope/1.0" {
			t.Error("User-Agent 请求头不正确")
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(writer, body)
	}))
	t.Cleanup(server.Close)
	return newClient(server.URL+"/api/biz/account/query-customer-account-report", server.Client())
}
