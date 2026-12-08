# Home Hub Cloud

Home Hub Cloud 为 ESP32 提供 AI 用量和 Vibe Light 会话状态。M3 内嵌中文 Web 管理台，可在手机或桌面查看实时额度和开发机会话、管理六家供应商的授权、配置代理与自动刷新。手机浏览器可将管理台添加到主屏幕。

## 启动统一服务

使用 Go 1.26 或以上版本。复制 `.env.example`，填写配置并将环境变量注入进程，再运行 `go run ./cmd/hub`。打开 `http://localhost:8080/` 登录管理台。SQLite 保存在 `HUB_DATA_DIR/hub.db`，迁移或重启时需要保留原来的 `HUB_MASTER_KEY`。 [配置示例](.env.example)

### 内嵌管理台构建

使用 Node.js 24 构建 React 19、Vite 6 和 TypeScript 管理台。

```sh
cd web
npm ci
npm run build
cd ..
go build ./cmd/hub
```

Vite 将产物写入 `internal/web/dist`，Go 编译时将整个目录嵌入可执行文件。该目录有可直接编译的 `index.html`。如果打开管理台时看到构建提示，请先运行以上构建步骤。设置 `HUB_STATIC_DIR` 可在启动时用本地目录覆盖内嵌资源。前端开发可在 `web/` 运行 `npm run dev`，开发代理将 `/api` 转发到 `http://localhost:8080`。

### 统一服务配置

| 环境变量 | 默认值 | 用途 |
| --- | --- | --- |
| `PORT` | `8080` | 监听端口或 `host:port`。显式设置时优先于 `ADDR` |
| `ADDR` | 空 | `PORT` 未设置时使用的监听地址 |
| `HUB_DATA_DIR` | `./data` | SQLite 目录，容器使用 `/data` |
| `HUB_MASTER_KEY` | 必填 | 凭据与代理配置的加密主密钥，建议用 `openssl rand -hex 32` 生成并妥善保存 |
| `HUB_ADMIN_PASSWORD_HASH` | 空 | 管理员密码的 bcrypt 哈希，优先于明文配置 |
| `HUB_ADMIN_PASSWORD` | 空 | 管理员密码。两种管理员密码配置均为空时关闭登录 |
| `HUB_DEVICE_TOKEN` | 依次回退到 `VIBE_VIEW_TOKEN`、`VIBE_TOKEN` | ESP32 查询、SSE 和手动刷新使用的 Bearer 密钥 |
| `HUB_INGEST_TOKEN` | 依次回退到 `VIBE_INGEST_TOKEN`、`VIBE_TOKEN` | Vibe 上报使用的 Bearer 密钥 |
| `HUB_OUTBOUND_PROXY` | 空 | 初始全局出站代理，支持 `http://`、`https://`、`socks5://`、`socks5h://` |
| `HUB_STATIC_DIR` | 空 | 可选的管理台静态目录，留空使用内嵌资源 |
| `AUTO_REFRESH_MINUTES` | `15` | 初始自动刷新间隔，单位为分钟 |
| `DEVICE_TTL_SECONDS` | `75` | 设备从最后一次上报到离线的秒数 |
| `SSE_HEARTBEAT_SECONDS` | `25` | SSE 空闲时的心跳间隔秒数 |

管理台使用 Session Cookie 鉴权。数据库中已保存的代理和自动刷新设置优先于环境变量中的初始值。

### AI 用量

| 请求 | 响应 |
| --- | --- |
| `GET /api/v1/usage/snapshot` | 带 ETag 的 Schema v2 快照，支持 `If-None-Match` |
| `POST /api/v1/usage/refresh` | 异步接受刷新，返回 `requestId` |
| `GET /api/v1/stream/usage` | 初始快照、刷新阶段、已提交的新快照和空闲心跳 |

刷新请求可留空，或传入 `providerId`、`accountId`。两者同时传入时以账号为准。服务由六家供应商适配器读取上游用量，设备视图按 Schema v2 裁剪，管理台展示完整额度。用量流先发送 `usage_snapshot`，然后补发最近 60 秒内的最新 `refresh_phase` 事件。该事件包含 `requestId` 和 `phase`。

### 管理接口

先向 `POST /api/admin/login` 提交 `{"password":"..."}`，随后携带响应中的 Session Cookie 访问其他管理接口。

- `GET /api/admin/providers` 返回 `providers` 列表，包含供应商中英文名称、品牌色、默认名称、认证方式及地区和工作区能力。Kimi 的地区 ID 为 `china` 和 `global`。认证选项中的 `api_key` 在账号响应中归为 `token`。
- `/api/admin/accounts` 支持列表、创建、更新和删除。创建时提交 `providerId`，可用 `apiKey` 或 `token` 提交手动凭据，也可以用 `authMode: "oauth"` 创建待授权账号。向 `/api/admin/accounts/reorder` 提交 `{"accountIds":["..."]}` 设置顺序。
- `POST /api/admin/oauth/start` 接受新账号的 `providerId` 或现有 `accountId`，并返回 `flowId`、`userCode`、`verificationUrl` 或 `verificationUrlComplete`。通过 `GET /api/admin/oauth/{flowId}` 轮询。状态为 `awaiting_org` 时，向 `POST /api/admin/oauth/{flowId}/select-org` 提交 `orgId`。也可向 `POST /api/admin/oauth/{flowId}/cancel` 取消授权。
- `/api/admin/usage/overview` 返回当前快照及账号完整额度和刷新状态。`POST /api/admin/refresh` 与 `POST /api/admin/usage/refresh` 使用同一个刷新处理器。`GET /api/admin/stream/usage` 使用与设备端相同的用量事件协议。
- `GET/PUT /api/admin/settings` 使用 `globalProxyUrl`、`autoRefreshEnabled`、`autoRefreshMinutes`。写入空代理地址会启用直连。界面更新设置时只需发送变更的字段，代理地址响应始终脱敏。
- `POST /api/admin/proxy/test` 接受 `targetUrl` 和可选 `proxyUrl` 进行连通性测试。账号可用 `inherit`、`direct` 或 `custom` 设置代理模式。
- `GET /api/admin/devices` 返回 Vibe 设备及其完整会话列表。`GET /api/admin/stream/devices` 通过 `snapshot` 事件实时发送相同结构。会话的 `stateSince` 是中继记录或从代理上报推断的当前状态开始时间，单位为 Unix 秒。`POST /api/admin/logout` 注销会话。

## 独立 Vibe Light 中转

仅部署中转时可运行 `go run ./cmd/relay`。统一服务使用相同的 Vibe 协议与 `vibe-agent` 配置。

```text
Codex / Antigravity → vibe-agent hook → Unix Socket → vibe-agent daemon
                                                             ↓ HTTPS PUT
ESP32 / 查看端 ← GET / SSE ← relay ←──────────────────────────┘
```

## 状态规则

| 状态 | 含义 |
| --- | --- |
| `waiting_input` | 有会话等待授权或回答，显示黄灯 |
| `running` | 有会话在运行，显示绿灯 |
| `idle` | 设备在线，当前无会话等待输入或运行 |
| `offline` | 设备尚未上报或上报已过期 |

在线时，以 `waiting_input`、`running`、`idle` 的顺序选取整机状态。`counts` 统计全部活跃会话。设备端详情按状态优先级、`updatedAt` 倒序、`sessionId` 升序展示最多 12 条。设备端列表按相同状态优先级排序，离线放在底部，同组按 `updatedAt` 倒序、`deviceId` 升序展示最多 16 台。管理台显示所有设备与活跃会话，以红、黄、绿、灰分别表示待确认、运行、空闲和离线。

设备名、项目名、标题和详情保留合法的中文字符。程序会清理控制字符、合并空白，并按字符边界限制长度。中转服务每 5 秒检查一次在线设备。设备超时后保留最近上报时间，计数归零，详情会话清空。设备和订阅保存在进程内存中，服务重启后由代理重新上报、查看端重新连接。

## 中转服务配置

| 环境变量 | 默认值 | 用途 |
| --- | --- | --- |
| `PORT` | `8080` | HTTP 监听端口 |
| `VIBE_TOKEN` | 空 | 上报和查看共用的密钥 |
| `VIBE_INGEST_TOKEN` | 回退到 `VIBE_TOKEN` | `PUT` 上报专用密钥 |
| `VIBE_VIEW_TOKEN` | 回退到 `VIBE_TOKEN` | `GET` 查询和 SSE 专用密钥 |
| `DEVICE_TTL_SECONDS` | `75` | 设备心跳超时秒数 |
| `SSE_HEARTBEAT_SECONDS` | `25` | SSE 空闲心跳秒数 |

启动时，上报端和查看端都必须能解析到密钥。分别配置两个专用密钥时可省略 `VIBE_TOKEN`。

## HTTP 和 SSE 接口

所有 `/api/v1/*` 请求都要携带 `Authorization: Bearer <token>`。设备标识是一个最多 128 字符的 URL 路径段，请对路径中的特殊字符做百分号编码。时间戳均为 Unix 秒。响应的 `devices`、`agents` 为空时为 `[]`。

| 方法与路径 | 权限 | 成功响应 |
| --- | --- | --- |
| `GET /healthz` | 公开 | `{"ok":true}` |
| `PUT /api/v1/devices/{deviceId}/report` | 上报 | `{"ok":true,"serverTime":1796700000}` |
| `GET /api/v1/devices` | 查看 | 包含 `serverTime` 和 `devices` 的快照 |
| `GET /api/v1/devices/{deviceId}` | 查看 | 含 `agents` 的设备详情快照 |
| `GET /api/v1/stream/devices` | 查看 | 设备列表 SSE |
| `GET /api/v1/stream/devices/{deviceId}` | 查看 | 单设备 SSE |

上报体为一个不超过 1 MiB 的 JSON 对象。代理发送全部活跃会话，服务端计算 `state` 和 `counts` 并记录收到报告的时间。

```json
{
  "deviceName": "开发机",
  "agents": [
    {
      "sessionId": "codex-a1b2",
      "harness": "codex",
      "project": "终端灯",
      "title": "红绿灯调研",
      "state": "waiting_input",
      "detail": "等待工具授权",
      "updatedAt": 1796699996
    }
  ]
}
```

列表响应示例

```json
{
  "serverTime": 1796700000,
  "devices": [
    {
      "deviceId": "macbook-pro",
      "deviceName": "开发机",
      "online": true,
      "state": "waiting_input",
      "counts": {"waiting": 1, "running": 0, "idle": 0},
      "updatedAt": 1796699998
    }
  ]
}
```

单设备详情将设备字段和 `serverTime` 放在同一个对象，另含排序后的 `agents`。设备尚未上报时，详情查询返回 `404`。鉴权失败返回 `401`，上报 JSON 无效返回 `400`，超限返回 `413`，错误体为 `{"error":"错误描述"}`。

SSE 在连接建立时即发送并刷新一条快照，之后在上报和设备超时离线时推送最新快照。每条消息是完整状态，慢订阅端可能合并中间更新。空闲时收到 `: ping` 注释，快照和心跳帧均以空行结尾。单设备 SSE 可在设备第一次上报前连接，初始快照中 `online` 为 `false`，`state` 为 `offline`，`updatedAt` 为 `0`，计数为零，`agents` 为 `[]`。

```text
event: snapshot
data: {"serverTime":1796700000,"devices":[]}

: ping

```

```sh
curl -N -H "Authorization: Bearer ${VIBE_VIEW_TOKEN:-$VIBE_TOKEN}" \
  https://relay.example.com/api/v1/stream/devices
```

## Docker 部署

在仓库根目录复制 `.env.example` 并填入密钥。Compose 使用 `env_file` 的 `raw` 格式保留 bcrypt 哈希中的 `$`，需要 Docker Compose 2.30.0 或以上版本。环境文件中的值直接填写。 [Compose 环境文件格式](https://docs.docker.com/reference/compose-file/services/#format)

```sh
cp .env.example .env
docker compose -f deploy/docker-compose.yml up -d --build
curl --fail http://127.0.0.1:8080/healthz
```

Docker 构建先在 Node 24 Alpine 中使用锁文件安装并构建前端，再在 Go 1.26 Alpine 中编译内嵌静态文件的 `hub`，最后将二进制复制到 Alpine 3.21。运行镜像以 UID/GID 10001 启动，健康检查执行 `hub -healthcheck` 并检查本机 `/healthz` 是否返回 200。Compose 将 `hub-data` 卷挂载到 `/data`，将容器端口设为 `8080`，并使用 `unless-stopped` 重启策略。

也可以单独构建和运行镜像。

```sh
docker build -f deploy/Dockerfile -t home-hub-cloud .
docker run -d --name home-hub-cloud --restart unless-stopped \
  --env-file .env -e HUB_DATA_DIR=/data -v home-hub-data:/data \
  -p 8080:8080 home-hub-cloud
```

使用 `docker run` 修改 `PORT` 时，需同步修改端口映射的容器端口。使用宿主机目录挂载 `/data` 时，请让 UID/GID 10001 可写。配置 `HUB_STATIC_DIR` 覆盖前端时，请将对应目录挂载到容器内。

- Caddy 按 `text/event-stream` 对设备端和管理端 SSE 逐帧刷新。配置时替换域名并配置 DNS。 [Caddy 配置示例](deploy/Caddyfile.example) · [流式代理说明](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#streaming)
- Nginx 对两个 SSE 路由关闭缓冲和缓存，并将读取超时设为 3600 秒。面向公网部署时，请为管理域名配置 HTTPS。 [Nginx 配置示例](deploy/nginx.conf.example)

## 开发机代理

### 编译与配置

```sh
mkdir -p bin
go build -o bin/vibe-agent ./cmd/vibe-agent
mkdir -p "$HOME/.config/vibe-agent"
```

在 `~/.config/vibe-agent/config.json` 中填写中转服务地址和上报密钥。统一服务使用 `HUB_INGEST_TOKEN`，独立中转使用 `VIBE_INGEST_TOKEN`，共用密钥部署使用 `VIBE_TOKEN`。

```json
{
  "relayUrl": "https://relay.example.com",
  "token": "填写上报密钥",
  "deviceId": "macbook-pro",
  "deviceName": "我的开发机",
  "socketPath": "/tmp/vibe-agent.sock"
}
```

优先级从低到高依次为默认值、配置文件、环境变量、命令行。使用 `--config` 或 `VIBE_CONFIG` 选择配置文件，`--config` 优先。默认配置文件缺失时可直接通过环境变量或命令行传值。

| 配置字段 | 环境变量 | `daemon` 参数 | 默认值 |
| --- | --- | --- | --- |
| `relayUrl` | `VIBE_RELAY_URL` | `--relay-url` | `http://127.0.0.1:8080` |
| `token` | `VIBE_TOKEN` | `--token` | 空，启动代理时必填 |
| `deviceId` | `VIBE_DEVICE_ID` | `--device-id` | 主机名生成的标识 |
| `deviceName` | `VIBE_DEVICE_NAME` | `--device-name` | 主机名 |
| `socketPath` | `VIBE_SOCKET_PATH` | `--socket` | `/tmp/vibe-agent.sock` |

```sh
./bin/vibe-agent daemon
```

代理启动时上报，状态变化时立即上报，空闲时每 25 秒续期。网络故障写入日志，并在下一次心跳或状态变化时重试。会话按 Harness 和会话 ID 区分。`running` 连续 10 分钟没有新事件时回落为 `idle`，`idle` 连续 30 分钟没有新事件时清理。代理响应 `SIGINT` 和 `SIGTERM` 并清理自己的 Socket。

### 安装 Hook

```sh
./bin/vibe-agent install --all
./bin/vibe-agent install codex
./bin/vibe-agent install antigravity
```

可通过 `--codex-dir`、`--gemini-dir`、`--binary`、`--socket` 指定安装位置和连接参数。安装器原子写入 Hook 文件，重复运行会更新本项目的条目并保留其他配置。自定义 Socket 时，请让代理和安装命令使用相同路径。

- **Codex** 写入 `~/.codex/hooks.json`。`SessionStart` 和 `Stop` 设为空闲，`UserPromptSubmit`、`PreToolUse`、`PostToolUse` 设为运行，`SessionEnd` 移除会话。`PermissionRequest` 持续 1.5 秒后才会显示黄灯，期间同一会话的工具或终止事件会取消黄灯。安装器只读检查 `~/.codex/config.toml`，若需要启用，请在已有 `[features]` 表中添加 `hooks = true`，或创建该表。也可在 Codex 的 `/hooks` 中查看并信任新条目。[Codex Hook 说明](https://learn.chatgpt.com/docs/hooks)
- **Antigravity** 写入 `~/.gemini/config/hooks.json` 的 `vibe-coding-light` 分组。安装的 `PreToolUse` 只匹配 `ask_question`，将会话设为等待并输出 `{"decision":"allow"}`。`allow` 将权限决策交给后续 Hook 或默认策略，工具仍可向用户提问。其他已注册事件输出 `{}`。`PreInvocation`、`PostToolUse` 和 `PostInvocation` 设为运行，`SessionStart` 设为空闲。`Stop` 在 `fullyIdle` 为 `true` 或缺省时设为空闲。`fullyIdle` 为 `false` 时保持运行，详情为空时显示「后台任务运行中」。[Antigravity Hook 说明](https://antigravity.google/docs/hooks/)

Hook 从标准输入读取 JSON，优先采用显式项目名，再尝试提取工作目录的目录名。标题、详情和工具名会过滤常见凭据格式，包括 Bearer、`sk-` 密钥和 secret、token、API key 等赋值。读取输入和向代理转发共用 250 毫秒的预算，输入或连接异常时正常退出。

### 查看状态

```sh
./bin/vibe-agent status
./bin/vibe-agent status --json
./bin/vibe-agent status --socket /tmp/vibe-agent.sock
```

表格显示本机聚合状态、会话明细和最近一次成功上报的时间。JSON 输出沿用单设备快照的字段，并增加 `lastReportAt`，值为 `0` 时表示尚未成功上报。

### macOS 登录自启

选择一个长期保留的二进制路径，从仓库根目录执行以下命令。请先准备代理配置，并创建日志目录。

```sh
mkdir -p "$HOME/.local/bin" "$HOME/Library/LaunchAgents" "$HOME/Library/Logs/vibe-agent"
install -m 755 bin/vibe-agent "$HOME/.local/bin/vibe-agent"
"$HOME/.local/bin/vibe-agent" install --all

label=com.vibe-coding-relay.agent
plist="$HOME/Library/LaunchAgents/$label.plist"
"$HOME/.local/bin/vibe-agent" launchd-plist \
  --label "$label" \
  --binary "$HOME/.local/bin/vibe-agent" \
  --config "$HOME/.config/vibe-agent/config.json" \
  --log-dir "$HOME/Library/Logs/vibe-agent" > "$plist"
plutil -lint "$plist"
launchctl bootstrap "gui/$(id -u)" "$plist"
launchctl print "gui/$(id -u)/$label"
```

LaunchAgent 随登录启动，并在进程退出后重新拉起。切换到 LaunchAgent 前请先停止手动运行的代理。若需卸载，执行 `launchctl bootout "gui/$(id -u)/$label"`。

## 开发与测试

```sh
go vet ./...
go test -race -count=1 ./...
```

测试覆盖状态聚合、两套 SSE 鉴权、刷新终态补发与超时、内嵌 SPA 路由、两套 Hook 协议和端到端上报。涉及配置文件和 Socket 的测试使用 `t.TempDir()` 创建隔离目录。
