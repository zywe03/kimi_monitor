package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"

	"github.com/AyakuraYuki/balancescope/internal/secrets"
	"github.com/AyakuraYuki/balancescope/internal/testdb"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) { return f(request) }

func testResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     make(http.Header),
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestCLIEndToEnd(t *testing.T) {
	dsn := testdb.DSN(t)
	const plaintext = "sk-abcdefghijklmnop12345678"
	var mutex sync.Mutex
	available := "50"
	messages := make(chan string, 2)
	transport := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		switch request.URL.Host {
		case "api.moonshot.cn":
			if request.URL.Path != "/v1/users/me/balance" || request.Header.Get("Authorization") != "Bearer "+plaintext {
				t.Errorf("Kimi 请求路径或凭据错误: %s", request.URL.Path)
			}
			mutex.Lock()
			value := available
			mutex.Unlock()
			return testResponse(fmt.Sprintf(`{"code":0,"status":true,"scode":"0x0","data":{"available_balance":%s,"voucher_balance":0,"cash_balance":%s}}`, value, value)), nil
		case "qyapi.weixin.qq.com":
			var payload struct {
				Msgtype  string `json:"msgtype"`
				Markdown struct {
					Content string `json:"content"`
				} `json:"markdown"`
			}
			if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
				t.Error(err)
			}
			if payload.Msgtype != "markdown" {
				t.Errorf("msgtype = %s", payload.Msgtype)
			}
			messages <- payload.Markdown.Content
			return testResponse(`{"errcode":0,"errmsg":"ok"}`), nil
		default:
			return nil, fmt.Errorf("测试禁止访问未声明的主机 %s", request.URL.Host)
		}
	})
	originalFactory := monitorHTTPClient
	monitorHTTPClient = func() *http.Client { return &http.Client{Transport: transport} }
	t.Cleanup(func() { monitorHTTPClient = originalFactory })

	masterKey, err := secrets.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	configBody := fmt.Sprintf(`
database:
  dsn: %q
security:
  master_key: %q
monitor:
  interval: 10m
  low_balance: 10
  concurrency: 4
wecom:
  webhook_url: %q
`, dsn, masterKey, "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=test-secret")
	if err := os.WriteFile(configPath, []byte(configBody), 0o600); err != nil {
		t.Fatal(err)
	}
	command := func(args ...string) []string { return append([]string{"--config", configPath}, args...) }

	var stdout bytes.Buffer
	logger := zerolog.New(&stdout).With().Timestamp().Logger()
	if code := Run(context.Background(), command("add", "--stdin"), strings.NewReader(plaintext+"\n"), &stdout, &logger); code != 0 {
		t.Fatalf("add 退出码 = %d，错误 = %s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), "sk-abcd****5678") || strings.Contains(stdout.String(), plaintext) {
		t.Fatalf("add 输出打码错误: %s", stdout.String())
	}
	stdout.Reset()
	if code := Run(context.Background(), command("remark", "1", "生产环境主账号"), nil, &stdout, &logger); code != 0 {
		t.Fatalf("remark 退出码 = %d，错误 = %s", code, stdout.String())
	}
	stdout.Reset()
	if code := Run(context.Background(), command("add", "--stdin"), strings.NewReader(plaintext), &stdout, &logger); code != 1 {
		t.Fatalf("重复 add 退出码 = %d，期望 1", code)
	}
	if !strings.Contains(stdout.String(), "不可重复添加") || strings.Contains(stdout.String(), plaintext) {
		t.Fatalf("重复添加错误日志不明确: %s", stdout.String())
	}

	for index, expected := range []string{"🟢 正常", "当日总消耗"} {
		if index == 1 {
			mutex.Lock()
			available = "5"
			mutex.Unlock()
		}
		stdout.Reset()
		if code := Run(context.Background(), command("run", "--once"), nil, &stdout, &logger); code != 0 {
			t.Fatalf("第 %d 轮 run 退出码 = %d，错误 = %s", index+1, code, stdout.String())
		}
		var roundLog struct {
			Level        string `json:"level"`
			AccountCount int    `json:"account_count"`
			FailureCount int    `json:"failure_count"`
			MessageCount int    `json:"message_count"`
			Message      string `json:"message"`
		}
		if err := json.Unmarshal(stdout.Bytes(), &roundLog); err != nil {
			t.Fatalf("第 %d 轮日志不是有效 JSON: %v，输出 = %s", index+1, err, stdout.String())
		}
		if roundLog.AccountCount != 1 || roundLog.FailureCount != 0 || roundLog.MessageCount != 1 || roundLog.Message != "本轮完成" {
			t.Fatalf("第 %d 轮结构化日志错误: %+v", index+1, roundLog)
		}
		message := <-messages
		for _, expectedText := range []string{"BalanceScope · Kimi", expected, "sk-abcd****5678", "备注：生产环境主账号", "### 消耗统计（北京时间）"} {
			if !strings.Contains(message, expectedText) {
				t.Fatalf("第 %d 轮报告缺少 %q: %s", index+1, expectedText, message)
			}
		}
		if strings.Contains(message, plaintext) {
			t.Fatal("报告泄露了令牌明文")
		}
		if index == 1 && (!strings.Contains(message, "余额不足") || !strings.Contains(message, "¥5.000000") || !strings.Contains(message, "> 当日总消耗：**¥45.000000**")) {
			t.Fatalf("低余额或消耗报告错误: %s", message)
		}
	}

	stdout.Reset()
	if code := Run(context.Background(), command("list"), nil, &stdout, &logger); code != 0 {
		t.Fatalf("list 失败: %s", stdout.String())
	}
	if strings.Contains(stdout.String(), plaintext) || !strings.Contains(stdout.String(), "sk-abcd****5678") || !strings.Contains(stdout.String(), "生产环境主账号") {
		t.Fatalf("list 输出错误: %s", stdout.String())
	}
	stdout.Reset()
	if code := Run(context.Background(), command("remove", "sk-abcd****5678"), nil, &stdout, &logger); code != 0 {
		t.Fatalf("remove 失败: %s", stdout.String())
	}
}

func TestReadTokenFromStdinReturnsAfterNewline(t *testing.T) {
	t.Parallel()
	reader, writer := io.Pipe()
	t.Cleanup(func() {
		_ = reader.Close()
		_ = writer.Close()
	})

	type readResult struct {
		token string
		err   error
	}
	resultChannel := make(chan readResult, 1)
	go func() {
		token, err := readTokenFromStdin(reader)
		resultChannel <- readResult{
			token: token,
			err:   err,
		}
	}()

	const plaintext = "sk-abcdefghijklmnop12345678"
	if _, err := fmt.Fprintln(writer, plaintext); err != nil {
		t.Fatal(err)
	}
	// 保持 writer 打开，模拟交互终端只按 Enter、不发送 EOF 的场景。
	select {
	case result := <-resultChannel:
		if result.err != nil || result.token != plaintext {
			t.Fatalf("读取结果 = %q, %v，期望 %q", result.token, result.err, plaintext)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("收到换行后仍在等待 EOF")
	}
}

func TestReadTokenFromStdinLengthLimit(t *testing.T) {
	t.Parallel()
	maximumToken := strings.Repeat("a", maxTokenBytes)
	for _, input := range []string{maximumToken, maximumToken + "\n", maximumToken + "\r\n"} {
		token, err := readTokenFromStdin(strings.NewReader(input))
		if err != nil || token != maximumToken {
			t.Fatalf("读取 4096 字节令牌失败: token 长度 = %d, err = %v", len(token), err)
		}
	}
	if _, err := readTokenFromStdin(strings.NewReader(strings.Repeat("a", maxTokenBytes+1) + "\n")); err == nil || !strings.Contains(err.Error(), "超过 4096 字节") {
		t.Fatalf("超长输入错误 = %v", err)
	}
}

func TestRootCommandConfigFlag(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "默认配置",
			args: []string{"generate-key"},
			want: "config.yaml",
		},
		{
			name: "长参数",
			args: []string{"--config=/tmp/test.yaml", "generate-key"},
			want: "/tmp/test.yaml",
		},
		{
			name: "短参数",
			args: []string{"-c", "/tmp/test.yaml", "generate-key"},
			want: "/tmp/test.yaml",
		},
		{
			name: "子命令后",
			args: []string{"generate-key", "--config", "/tmp/test.yaml"},
			want: "/tmp/test.yaml",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout bytes.Buffer
			logger := zerolog.Nop()
			root := newRootCommand(strings.NewReader(""), &stdout, &logger)
			root.SetArgs(test.args)
			if err := root.ExecuteContext(context.Background()); err != nil {
				t.Fatalf("执行 generate-key 失败: %v", err)
			}
			got, err := root.PersistentFlags().GetString("config")
			if err != nil {
				t.Fatal(err)
			}
			if got != test.want {
				t.Fatalf("config = %q，期望 %q", got, test.want)
			}
			if stdout.Len() == 0 {
				t.Fatal("generate-key 未输出主密钥")
			}
		})
	}
}

func TestCLIHelpAndMissingCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		args     []string
		wantCode int
	}{
		{
			name:     "无命令",
			wantCode: 2,
		},
		{
			name:     "help 命令",
			args:     []string{"help"},
			wantCode: 0,
		},
		{
			name:     "长帮助参数",
			args:     []string{"--help"},
			wantCode: 0,
		},
		{
			name:     "短帮助参数",
			args:     []string{"-h"},
			wantCode: 0,
		},
		{
			name:     "子命令帮助",
			args:     []string{"add", "--help"},
			wantCode: 0,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout bytes.Buffer
			logger := zerolog.New(&stdout)
			if code := Run(context.Background(), test.args, strings.NewReader(""), &stdout, &logger); code != test.wantCode {
				t.Fatalf("退出码 = %d，期望 %d，输出 = %s", code, test.wantCode, stdout.String())
			}
			if !strings.Contains(stdout.String(), "Usage:") {
				t.Fatalf("帮助输出缺少 Usage: %s", stdout.String())
			}
		})
	}
}

func TestCLIArgumentValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
	}{
		{
			name: "generate-key 多余参数",
			args: []string{"generate-key", "extra"},
		},
		{
			name: "add 缺少令牌",
			args: []string{"add"},
		},
		{
			name: "add stdin 与位置参数互斥",
			args: []string{"add", "--stdin", "extra"},
		},
		{
			name: "list 多余参数",
			args: []string{"list", "extra"},
		},
		{
			name: "remark 缺少备注",
			args: []string{"remark", "1"},
		},
		{
			name: "remark 参数过多",
			args: []string{"remark", "1", "备注", "extra"},
		},
		{
			name: "remove 缺少标识",
			args: []string{"remove"},
		},
		{
			name: "remove 参数过多",
			args: []string{"remove", "1", "2"},
		},
		{
			name: "run 多余参数",
			args: []string{"run", "extra"},
		},
		{
			name: "未知 flag",
			args: []string{"run", "--unknown"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var stdout bytes.Buffer
			logger := zerolog.New(&stdout)
			if code := Run(context.Background(), test.args, strings.NewReader(""), &stdout, &logger); code != 1 {
				t.Fatalf("退出码 = %d，期望 1，输出 = %s", code, stdout.String())
			}
			if !strings.Contains(stdout.String(), "命令执行失败") {
				t.Fatalf("缺少参数错误日志: %s", stdout.String())
			}
		})
	}
}

func TestHashPassword(t *testing.T) {
	const pass = "test-only-password"
	var out bytes.Buffer
	logger := zerolog.New(&out)
	if code := Run(t.Context(), []string{"hash-password", "--stdin"}, strings.NewReader(pass+"\n"), &out, &logger); code != 0 {
		t.Fatalf("hash-password returned %d", code)
	}
	if err := bcrypt.CompareHashAndPassword(bytes.TrimSpace(out.Bytes()), []byte(pass)); err != nil {
		t.Fatal("stdout should contain only the password hash")
	}
	for _, arg := range []string{pass, "--" + pass} {
		out.Reset()
		code := Run(t.Context(), []string{"hash-password", arg}, strings.NewReader(""), &out, &logger)
		if code == 0 || strings.Contains(out.String(), pass) {
			t.Fatal("unexpected password argument should be rejected without echoing it")
		}
	}
}
