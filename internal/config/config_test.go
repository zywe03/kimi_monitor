package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, directory, body string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(directory, "config.yaml")
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	path := writeConfig(t, directory, `
database:
  dsn: "postgres://kimi_monitor:secret@127.0.0.1:5432/kimi_monitor?sslmode=disable"
security:
  master_key: "unused-in-this-test"
kimi:
  api_base_url: https://api.moonshot.cn
monitor:
  interval: 10m
  low_balance: 12.5
  concurrency: 3
  usd_cny_rate: 7.25
wecom:
  webhook_url: "https://example.invalid/webhook"
`, 0o600)
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	expectedDSN := "postgres://kimi_monitor:secret@127.0.0.1:5432/kimi_monitor?sslmode=disable"
	if config.Database.DSN != expectedDSN {
		t.Fatalf("数据库 DSN = %s，期望 %s", config.Database.DSN, expectedDSN)
	}
	if config.SourcePath != path {
		t.Fatalf("配置源路径 = %s，期望 %s", config.SourcePath, path)
	}
	if config.Monitor.Interval.Duration != 10*time.Minute || config.Monitor.Concurrency != 3 {
		t.Fatalf("监控配置解析错误: %+v", config.Monitor)
	}
	if config.LowBalanceMicros() != 12_500_000 || config.USDToCNYMicros() != 7_250_000 {
		t.Fatalf("预警线或汇率 = %d / %d，期望 12500000 / 7250000", config.LowBalanceMicros(), config.USDToCNYMicros())
	}
	if len(config.Warnings) != 1 || !strings.Contains(config.Warnings[0], "api_base_url") {
		t.Fatalf("旧官方 API 地址应产生弃用警告: %v", config.Warnings)
	}
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()
	path := writeConfig(t, t.TempDir(), "database:\n  dsn: postgres://localhost/kimi_monitor\nsecurity:\n  master_key: test\n", 0o600)
	config, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.Monitor.Interval.Duration != 10*time.Minute || config.Monitor.Concurrency != 4 || config.LowBalanceMicros() != 10_000_000 ||
		config.USDToCNYMicros() != 7_000_000 {
		t.Fatalf("默认监控配置错误: %+v", config.Monitor)
	}
	if config.Kimi.APIBaseURL != "" {
		t.Fatalf("运行时配置不应再暴露 API 地址: %s", config.Kimi.APIBaseURL)
	}
	if len(config.Warnings) != 0 {
		t.Fatalf("未配置旧 API 地址时不应产生警告: %v", config.Warnings)
	}
}

func TestLoadRejectsUnsafeOrInvalidConfig(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name     string
		body     string
		mode     os.FileMode
		contains string
	}{
		{
			name:     "未知字段",
			body:     "unknown: true\n",
			mode:     0o600,
			contains: "field unknown not found",
		},
		{
			name:     "权限过宽",
			body:     "{}",
			mode:     0o644,
			contains: "chmod 600",
		},
		{
			name:     "缺少 DSN",
			body:     "database:\n  dsn: '  '\n",
			mode:     0o600,
			contains: "database.dsn 不能为空",
		},
		{
			name:     "无效间隔",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  interval: soon\n",
			mode:     0o600,
			contains: "无效时间间隔",
		},
		{
			name:     "负数预警线",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  low_balance: -1\n",
			mode:     0o600,
			contains: "不能为负数",
		},
		{
			name:     "零并发",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  concurrency: 0\n",
			mode:     0o600,
			contains: "必须大于 0",
		},
		{
			name:     "零汇率",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  usd_cny_rate: 0\n",
			mode:     0o600,
			contains: "usd_cny_rate 必须大于 0",
		},
		{
			name:     "负汇率",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  usd_cny_rate: -1\n",
			mode:     0o600,
			contains: "usd_cny_rate 必须大于 0",
		},
		{
			name:     "汇率精度过高",
			body:     "database:\n  dsn: postgres://localhost/test\nmonitor:\n  usd_cny_rate: 7.0000001\n",
			mode:     0o600,
			contains: "小数精度超过 6 位",
		},
		{
			name:     "自定义旧 API 地址",
			body:     "database:\n  dsn: postgres://localhost/test\nkimi:\n  api_base_url: https://proxy.example.com\n",
			mode:     0o600,
			contains: "已不再支持",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := writeConfig(t, t.TempDir(), test.body, test.mode)
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("Load 错误 = %v，期望包含 %q", err, test.contains)
			}
		})
	}
}
