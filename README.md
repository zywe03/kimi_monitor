# BalanceScope

BalanceScope 是一个使用 Go 和 Vue 编写的 AI 平台余额监控服务。当前支持 **Kimi**、**DeepSeek** 与 **GLM（智谱开放平台）**，按平台账号查询余额，将加密 API Key、分币种余额快照和通知原文保存到 PostgreSQL，并通过企业微信群机器人发送适合窄屏阅读的 Markdown 报告。

## 功能

- **平台分类**：Kimi、DeepSeek、GLM 的账号、余额、消耗估算、每日明细、CSV 和通知历史相互隔离。
- **同账号多 Key**：一个账号可绑定多个 API Key；正常一轮只查询一次，失败时依次尝试备用 Key，余额不会因 Key 数重复汇总。
- **多币种**：DeepSeek 的 CNY、USD 分别保存、计算和展示，不跨币种求和；Kimi 与 GLM 固定使用 CNY。控制台分币种展示，企业微信报告按可配置汇率统一折算为 CNY 汇总。
- **消耗估算**：Kimi、DeepSeek 按同账号、同币种相邻成功快照的可用余额下降量估算；GLM 按上游累计消费字段的增量估算，均明确标记为非官方账单。
- **账号管理**：控制台支持账号与 Key 的新增、编辑、启停、移动、归并和归档；归档清除凭据密文但保留历史。
- **运行参数**：控制台可调整查询间隔、CNY `low_balance`、全局 `concurrency` 和 `usd_cny_rate`，数据库优先、YAML 逐项兜底，无需重启。
- **安全**：API Key 使用 AES-256-GCM 加密；去重使用独立派生密钥的 HMAC-SHA256；接口只返回打码名称。
- **控制台**：Gin + Vue，支持本地密码和 authentik OIDC，静态资源随 Go 二进制嵌入。
- **企业微信**：按平台生成报告，按完整账号块拆分，单段不超过 4096 字节；保留实际发送成功的原文。

## 构建

需要 Go 1.27 或更新版本、Bun，以及可访问的 PostgreSQL。数据库使用 GORM 和纯 Go pgx 驱动，不依赖 CGO。

```bash
make build
```

构建会先安装前端依赖并生成 `internal/web/static`，再通过 `go:embed` 编译到 `bin/balancescope`。前端产物不纳入版本控制；修改前端后可执行：

```bash
bun test --cwd web
bun run --cwd web typecheck
make frontend
```

本地调试界面时，先运行 `go run ./cmd/balancescope run`，再另开终端执行 `make dev`。Vite 将 `/api`、`/auth` 代理到 `127.0.0.1:8080`。控制台使用严格 CSP，请不要引入内联脚本或内联样式。

## 测试

```bash
go test ./...
go vet ./...
```

PostgreSQL 集成测试使用独立随机 schema，结束后自动删除。请使用专用测试数据库，不要指向生产库：

```bash
BALANCESCOPE_TEST_POSTGRES_DSN='postgres://test_user:test_password@127.0.0.1:5432/test_db?sslmode=disable' go test -race ./...
```

旧变量 `KIMI_MONITOR_TEST_POSTGRES_DSN` 仍兼容。未设置任一变量时，数据库集成测试会明确跳过；测试账号需要创建和删除 schema 的权限。

## YAML 配置

程序不读取环境变量作为服务配置，默认加载当前目录的 `config.yaml`，也可通过 `--config` 指定。先复制示例并生成主密钥：

```bash
cp config.example.yaml config.yaml
./bin/balancescope generate-key
chmod 600 config.yaml
```

将生成的密钥填入 `security.master_key`。核心配置如下：

```yaml
database:
  dsn: "postgres://balancescope:替换为数据库密码@127.0.0.1:5432/balancescope?sslmode=disable"

security:
  master_key: "替换为32字节主密钥的Base64或十六进制表示"

monitor:
  # 数据库无覆盖记录时的兜底值
  interval: "10m"
  low_balance: 10
  concurrency: 4
  usd_cny_rate: 7

wecom:
  webhook_url: ""

web:
  enabled: true
  listen: "127.0.0.1:8080"
  username: "admin"
  password_hash: "使用 balancescope hash-password 生成"
```

| 配置项 | 必填 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `security.master_key` | 是 | 无 | 32 字节主密钥的 Base64 或十六进制表示 |
| `database.dsn` | 是 | 无 | 已存在且可写的 PostgreSQL DSN |
| `monitor.interval` | 否 | `10m` | YAML 查询间隔兜底值，Go duration 格式 |
| `monitor.low_balance` | 否 | `10` | CNY 低余额预警线；USD 按汇率折算为 CNY 后比较 |
| `monitor.concurrency` | 否 | `4` | Kimi、DeepSeek、GLM 合计的账号任务并发上限 |
| `monitor.usd_cny_rate` | 否 | `7` | 人民币 7:1 美元，即 1 USD = 7 CNY；大于 0，最多六位小数 |
| `wecom.webhook_url` | 否 | 无 | 默认机器人地址，控制台数据库覆盖值优先 |
| `web.listen` | 否 | `127.0.0.1:8080` | 管理控制台监听地址 |

配置文件必须设置为 `0600`，YAML 严格拒绝未知字段。主密钥不会写入数据库；丢失后历史密文无法解密，必须重新添加凭据。不要在同一个数据库上随意更换主密钥。

### 固定上游端点

不再需要配置 `api_base_url`：

- Kimi：`https://api.moonshot.cn/v1/users/me/balance`
- DeepSeek：`https://api.deepseek.com/user/balance`
- GLM：`https://www.bigmodel.cn/api/biz/account/query-customer-account-report`

旧 YAML 中等于 `https://api.moonshot.cn` 的 `kimi.api_base_url` 会产生弃用警告并被忽略；自定义地址会明确报错，请删除该字段。当前版本只使用上述 Kimi 国内官方端点，不再通过配置区分国际站或代理。

## 从旧版单平台数据库升级

**新数据库不需要执行迁移 SQL，AutoMigrate 会直接创建当前结构。**

旧版 `tokens` / `balance_records` 单平台库需要先备份并停止旧服务，再由管理员手工执行 `scripts/migrate_to_multi_platform_grouped.sql`。

先通过 `balancescope list` 确认 Token ID，然后只编辑 SQL 顶部的分组示例：

```sql
-- Token 1、3、6 属于同一上游账号；Token 2 属于另一账号。
-- 第一个数字是新建本地账号 ID，建议使用该组最小 Token ID。
VALUES (1, ARRAY[1, 3, 6]::bigint[]), (2, ARRAY[2]::bigint[]);
```

**所有旧 Token 必须且只能出现一次。** 未分组、重复分组或包含不存在的 Token 都会报错并回滚，不会自动猜测账号关系。确认分组后执行：

```bash
psql -v ON_ERROR_STOP=1 \
  --dbname 'postgres://test_user:test_password@127.0.0.1:5432/test_db?sslmode=disable' \
  --file scripts/migrate_to_multi_platform_grouped.sql
```

脚本特性：

- 单事务执行，完成结构检查、账号创建、历史归属回填、约束调整、序列修正和结果校验。
- 同账号旧 Key 归入同一个确认的账号，保留 Token ID、快照 ID、金额、时间、密文和 HMAC 摘要。
- 同账号同轮的旧成功快照只保留最后写入的一条参与消耗估算；其余记录不删除、不改金额，只标记为“历史同账号同轮重复快照”，避免重复计算。
- 旧成功快照币种为 CNY，旧 Kimi `is_available` 保持未知。
- 不创建 `schema_migrations` 或运行版本状态，不提供自动 down migration；成功后由新二进制的 AutoMigrate 继续处理适合它的结构。

`migrate_to_multi_platform.sql` 是早期的“一 Token 一账号”版本，已弃用，请不要执行。

升级后请在“账号与 Key”页面检查分组。运行期间的“归并账号”仍然只移动活跃 Key 并归档源账号，不改写已有历史；只有这次由您明确指定 Token 分组的一次性 SQL 会按确认关系回填老数据。

回滚请使用兼容代码或恢复备份，不要让旧二进制直接写入新结构。

## 管理控制台

启用 `web.enabled` 后运行：

```bash
./bin/balancescope --config config.yaml run
```

本机打开 `http://127.0.0.1:8080`。本地密码使用 `balancescope hash-password` 生成，支持 12 至 72 个 UTF-8 字节，密码管理器或管道可使用 `hash-password --stdin`。

### 平台与账号

- 概览、账号与 Key、每日明细使用可分享的 hash 链接，例如 `#overview?platform=deepseek`；缺少平台参数的旧链接默认打开 Kimi。
- **监控概览**按账号展示状态、Key 数、最近采集和各币种余额；账号卡片可选择每行 1–3 张并记住浏览器偏好，窄屏自动使用单列。汇总直接使用后端分币种 `totals`，不在浏览器跨币种相加。
- **账号与 Key**支持同账号多 Key、启停、移动、归并和归档。归档不再级联删除历史；重新使用已归档 Key 前需由管理员处理旧记录。
- **每日明细**按北京时间、账号和币种展示估算；起止日期均包含，最多 366 天。无成功采样为 `NULL`/CSV 留空，有采样但未观察到下降为 0。
- CSV 文件名包含平台与 `consumption-estimate`，金额保留精确十进制字符串，用户文本继续防护电子表格公式注入。
- **系统设置**显示四项运行参数的来源，可保存数据库覆盖或恢复 YAML。interval 等待期间会重置 timer，concurrency、low_balance 和 usd_cny_rate 从下一轮生效；YAML 文件本身不热加载。顶栏展示当前 USD/CNY 汇率。
- Webhook 仍是独立的全局设置，下一轮推送读取最新值；已保存的地址和密钥不会通过 GET 回显。

### authentik OIDC

在 authentik 创建 Confidential OAuth2/OpenID Provider，启用 `openid`、`profile`，使用 Authorization Code + PKCE S256，并为每个公开入口登记严格回调地址 `/auth/oidc/callback`。通过应用的 Group/Policy Binding 限制可登录用户。

```yaml
web:
  enabled: true
  listen: "127.0.0.1:8080"
  username: ""
  password_hash: ""
  oidc:
    issuer: "https://sso.example.com/application/o/balancescope/"
    client_id: "应用的 Client ID"
    client_secret: "应用的 Client Secret"
```

登录成功的用户都拥有账号、Key、运行参数和通知管理权限。会话在单个服务实例内保存，8 小时后到期，重启后失效。

使用 nginx 等反向代理时，由代理终止 HTTPS，保留包含端口的原始 `Host`，并用 `$scheme` 覆盖单个 `X-Forwarded-Proto`。应通过防火墙或容器网络限制谁能直接访问后端端口。远程浏览器使用 HTTPS，本机回环可使用 HTTP。

## CLI

CLI 保留旧版单 Token 管理入口，新增 Token 会创建一个独立的单 Key Kimi 账号。DeepSeek、GLM 和复杂的账号归并请在控制台管理。

推荐使用标准输入，避免明文进入 shell 历史：

```bash
printf '%s\n' 'sk-实际令牌' | ./bin/balancescope add --stdin
./bin/balancescope list
./bin/balancescope remark 1 '生产环境主账号'
./bin/balancescope remark 1 ''
./bin/balancescope remove 1   # 归档并清除密文，保留历史
```

服务运行期间可使用另一终端执行这些命令；下一轮会重新读取账号和 Key。归档最迟下一轮停止采集，移动或归并后的新数据使用新归属。

持续运行或只执行一轮：

```bash
./bin/balancescope run
./bin/balancescope run --once
```

没有启用账号时跳过查询和推送。单账号失败不中断其他账号；`run --once` 在存储或推送等整体失败时返回非零退出码。日志为单行 JSON，单轮完成使用 `account_count`、`failure_count`、`message_count` 字段。

## 消耗估算口径

Kimi、DeepSeek、GLM 的余额接口都不能提供本地逐笔官方账单。Kimi、DeepSeek 对每个 `account_id + currency` 的相邻成功快照计算：

```text
max(上一次可用/总余额 - 当前可用/总余额, 0)
```

GLM 使用上游累计消费 `totalSpendAmount` 的增量：

```text
max(当前累计消费 - 上一次累计消费, 0)
```

增量归入后一次快照所在的北京时间自然日；前驱可以来自午夜之前。失败记录不参与比较，也不会打断成功历史。

余额快照口径下，同一采集间隔内充值与消费可能抵消；赠金到期、人工调账或平台修正也可能形成偏差。页面、JSON、CSV 和企业微信统一标记 `balance_snapshot_estimate` / “估算”，正式对账仍以平台账单为准。

DeepSeek 的 `is_available=false` 是有效业务状态，余额仍原样保存并显示“平台不可用”，不会改写为 0 或伪装成采集失败。

## 企业微信报告示例

```markdown
## BalanceScope · Kimi
> 检查时间：2026-12-02 23:39:34
> 账号：1 个 ｜ Key：2 个 ｜ 🟢 正常 1
> 可用余额合计：**¥3024.233000**
> 低余额预警线：¥400.00

### #1 `生产账号`
> 备注：主账号
> Key：`sk-abcd****5678` 等 2 个
<font color="info">🟢 正常</font>　可用余额：**¥3024.233000**
> 📉 消耗 **¥0.530000**
> 当日总消耗：**¥39.890000**
> 上次可用：¥3024.763000（2026-12-02 23:29:34）

### 消耗统计（北京时间）
> 今日累计消耗（00:00 至 23:39:34）：**¥39.890000**
```

每天 08、11、15 点时段还展示昨日汇总。Kimi 与 DeepSeek 分别发送，单个平台推送失败不阻止另一个平台；已确认发送的分片才写入通知历史。

## Supervisor 部署

模板位于 `deploy/supervisor/balancescope.conf`，默认路径：

| 用途 | 路径 |
| --- | --- |
| 二进制 | `/opt/balancescope/bin/balancescope` |
| YAML | `/etc/balancescope/config.yaml` |
| 日志 | `/var/log/balancescope/monitor.log` |
| 运行用户 | `balancescope` |

示例安装命令：

```bash
sudo useradd --system --home-dir /opt/balancescope --shell /usr/sbin/nologin balancescope
sudo install -d -o root -g root -m 0755 /opt/balancescope/bin
sudo install -o root -g root -m 0755 bin/balancescope /opt/balancescope/bin/balancescope
sudo install -d -o root -g balancescope -m 0750 /etc/balancescope
sudo install -d -o balancescope -g balancescope -m 0750 /var/log/balancescope
sudo install -o balancescope -g balancescope -m 0600 config.yaml /etc/balancescope/config.yaml

sudo install -o root -g root -m 0644 deploy/supervisor/balancescope.conf /etc/supervisor/conf.d/balancescope.conf
sudo supervisorctl reread
sudo supervisorctl update
sudo supervisorctl status balancescope
```

RHEL 系发行版通常使用 `/etc/supervisord.d/balancescope.ini`。模板设置 `numprocs=1`、SIGTERM、30 秒停止等待和日志轮转，避免多实例重复采集与推送。

## 数据设计与安全

- `accounts`：不可变平台、名称、备注、启停、归档和归并目标。
- `tokens`：Key 的账号归属、打码名称、备注、全局唯一 HMAC 摘要、可加密的密文和归档状态。
- `balance_records`：永久账号归属、可空来源 Key、采集时间、币种、整数微单位余额、可空累计消费（仅 GLM）、可选 `is_available` 和错误。失败不写零余额。
- `runtime_settings`：四项全局运行参数的数据库覆盖值。
- `webhook_settings`：加密后的全局机器人覆盖地址。
- `notification_parts`：平台、全局批次、分片序号和实际发送原文。

加密密钥派生和 AES-GCM 用途标签是持久化协议常量，不随产品品牌改名；旧密文和 digest 有固定 golden 测试。明文 Key 只在添加和上游请求时存在于进程内存，不写入日志、报告或数据库明文列。企业微信网络错误会移除完整 Webhook URL。
