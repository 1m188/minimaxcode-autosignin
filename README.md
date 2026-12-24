# MiniMax Code 自动积分领取签到工具

轻量级、无需安装 MiniMax Code 客户端的命令行自动签到工具。通过官方 OAuth 2.0 Device Code 授权获取凭据，支持单账号 / 多账号目录批量签到、自动维护一次性轮换的 `refresh_token`，以及通知推送。

## 特性

- **极简依赖**：除 `gopkg.in/yaml.v3` 外全量使用 Go 标准库，单二进制可跨平台编译。
- **统一 YAML 配置**：每个账号对应一份独立 YAML 文件，`-c` 传入单文件即单账号签到，传入目录即自动遍历目录内所有账号。
- **安全处理 Token 轮换**：服务端对 `refresh_token` 采用一次性轮换 + 重放检测策略。程序未过期时优先复用 `access_token`，需要刷新时通过 `yaml.Node` 精准更新 `auth` 节点并原子写回，完整保留你的注释与排版。
- **幂等签到 + 钉钉通知**：今日已签自动跳过；每次执行按各账号独立配置发送钉钉 Markdown 通知（支持自定义关键词与 HMAC-SHA256 加签）。
- **官方客户端特征 + 领取校验**：请求固定使用官方桌面端 `User-Agent` 与设备特征（`uuid` / `device_id` / `user_id` 在 `login -c` 时一次性写入配置，之后保持不变），领取后再次查询签到状态确认真正生效，避免被服务端假成功响应误导。
- **按日落盘日志**：运行日志自动写入当前工作目录下的 `logs/YYYYMMDD.log`（如 `logs/20261208.log`），同日追加、跨日分文件，且不记录敏感 Token。
- **无内置调度**：专注 CLI 核心职责，定时调度直接交给系统 `cron`、`systemd timer` 或 Windows 任务计划程序。

## 编译

需要 Go 1.21+：

```bash
go build -o minimaxcode-autosignin ./cmd/minimaxcode-autosignin
```

Windows：

```powershell
go build -o minimaxcode-autosignin.exe ./cmd/minimaxcode-autosignin
```

## 快速开始

### 1. 创建账号配置

复制示例文件：

```bash
cp configs/account.example.yaml configs/alice.yaml
```

*(所有 `configs/*.yaml` 真实配置文件已在 `.gitignore` 中忽略，仅 `*.example.yaml` 会保留在仓库中。)*

### 2. 设备码登录授权

推荐直接配合 `-c` 自动写入凭据（会保留文件内原有注释与 `notify` 配置）：

```bash
./minimaxcode-autosignin login -c configs/alice.yaml
```

如果只想获取 `refresh_token` 而不写入磁盘，直接运行：

```bash
./minimaxcode-autosignin login
```

海外版账号可指定 `--region en`：

```bash
./minimaxcode-autosignin login --region en -c configs/overseas.yaml
```

### 3. 查询状态与执行签到

```bash
# 查询单个账号 7 天签到状态
./minimaxcode-autosignin status -c configs/alice.yaml

# 单个账号签到
./minimaxcode-autosignin signin -c configs/alice.yaml

# 遍历目录内所有 *.yaml / *.yml 账号批量签到（自动跳过 *.example.yaml）
./minimaxcode-autosignin signin -c configs/

# 手动强制刷新 Token 并写回
./minimaxcode-autosignin refresh -c configs/alice.yaml
```

## 配置文件说明

完整字段说明请参考 [`configs/account.example.yaml`](configs/account.example.yaml)：

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `name` | 否 | 账号备注名，用于日志和钉钉推送标题；留空默认取文件名 |
| `region` | 否 | 区域：`cn`（默认，国内版）或 `en`（海外版） |
| `auth.refresh_token` | 是 | OAuth `refresh_token`，每次刷新由服务端轮换并自动原子写回 |
| `auth.access_token` | 自动 | 短期 `access_token`（约 12 小时），未过期时自动复用 |
| `auth.expires_at` | 自动 | `access_token` 过期时间（RFC3339 格式） |
| `client.uuid` | 自动 | 账号固定的客户端 UUID（`login -c` 时生成写入，之后不变；已有值会保留） |
| `client.device_id` | 自动 | 账号固定的 8 位设备 ID（`login -c` 时生成写入，之后不变；已有值会保留） |
| `client.user_id` | 自动 | 账号真实用户 ID（`login -c` 时查询并写入，之后不变；获取失败时请求可不带该参数） |
| `notify.dingtalk.webhook` | 否 | 钉钉自定义机器人 Webhook，留空则不推送 |
| `notify.dingtalk.secret` | 否 | 钉钉机器人「加签」密钥（`SEC...`）；关键词模式留空即可 |

## 退出码

- `0`：全部账号执行成功（含今日已签到幂等跳过）
- `1`：配置解析、网络或接口异常
- `2`：至少一个账号的登录凭据已失效，需要重新执行 `login`

## 注意事项

- **账号静态身份在登录时初始化**：`client.uuid` / `client.device_id` / `client.user_id` 只在 `login -c` 时写入，日常 `signin` 只读取；旧配置若缺少 `client` 段，请重新执行一次 `login -c` 补齐，否则 `signin` 会报配置错误。
- **不要在多台机器共用同一份 `refresh_token`**：服务端开启了重放检测，一旦旧 `refresh_token` 被重复提交，整条授权链会被立即吊销。
- 本工具仅用于个人学习与日常便捷签到，请合理控制调用频率（建议每日一次）。
