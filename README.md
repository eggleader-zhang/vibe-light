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
Codex / Antigravity / ZCode → vibe-agent hook → 本机端点 ─┐
DeepSeek Harness → 本机会话日志 ─────────────────────────┴→ vibe-agent daemon
                                                                ↓ HTTPS PUT
ESP32 / 查看端 ← GET / SSE ← relay ←──────────────────────────────┘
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

Compose 默认拉取 `ghcr.io/eggleader-zhang/prod/home-hub-cloud:latest` 的 `linux/amd64` 镜像。建议使用 x86_64 Linux 部署。在仓库根目录复制 `.env.example` 并填入所需配置，至少设置 `HUB_MASTER_KEY`，并按用途填写管理密码、设备密钥和上报密钥。私有镜像需要先运行 `docker login ghcr.io`，使用对该镜像有读取权限的凭据。

Compose 使用 `env_file` 的 `raw` 格式保留 bcrypt 哈希中的 `$`，需要 Docker Compose 2.30.0 或以上版本。环境文件中的值直接填写。 [Compose 环境文件格式](https://docs.docker.com/reference/compose-file/services/#format)

```sh
cp .env.example .env
# 编辑 .env 后拉取并启动服务。
docker compose -f deploy/docker-compose.yml pull
docker compose -f deploy/docker-compose.yml up -d
docker compose -f deploy/docker-compose.yml ps
curl --fail http://127.0.0.1:8080/healthz
```

更新时重新执行 `pull` 和 `up -d`，并保留 `hub-data` 卷及原有 `HUB_MASTER_KEY`。Compose 将该卷挂载到 `/data`，在 `8080` 端口提供服务。打开 `http://localhost:8080/` 访问管理台。镜像以 UID/GID 10001 运行，健康检查调用 `hub -healthcheck` 请求本机 `/healthz`。

本地开发可以按 Compose 文件中的注释启用 `build`，然后运行 `docker compose -f deploy/docker-compose.yml up -d --build`。也可以单独构建和运行镜像。Docker 构建使用 Node 24 Alpine 构建前端、Go 1.26 Alpine 编译 `hub`，并以 Alpine 3.21 作为运行镜像。

```sh
docker build -f deploy/Dockerfile -t home-hub-cloud .
docker run -d --name home-hub-cloud --restart unless-stopped \
  --env-file .env -e HUB_DATA_DIR=/data -v home-hub-data:/data \
  -p 8080:8080 home-hub-cloud
```

使用 `docker run` 修改 `PORT` 时，需同步修改端口映射的容器端口。使用宿主机目录挂载 `/data` 时，请让 UID/GID 10001 可写。配置 `HUB_STATIC_DIR` 覆盖前端时，请将对应目录挂载到容器内。

- Caddy 按 `text/event-stream` 对设备端和管理端 SSE 逐帧刷新。配置时替换域名并配置 DNS。 [Caddy 配置示例](deploy/Caddyfile.example) · [流式代理说明](https://caddyserver.com/docs/caddyfile/directives/reverse_proxy#streaming)
- Nginx 对两个 SSE 路由关闭缓冲和缓存，并将读取超时设为 3600 秒。面向公网部署时，请为管理域名配置 HTTPS。 [Nginx 配置示例](deploy/nginx.conf.example)

## Gitea Actions 发布

在仓库中启用 Actions，配置标签为 `intel-build` 的 Runner，使其可运行 Docker、Buildx、Git、Bash、`flock`、`curl` 和 Python 3。Go 和 Node 检查在容器中执行。发布使用 Actions 内置令牌，仓库和组织的令牌权限需允许写入 Releases。 [Gitea 令牌权限](https://docs.gitea.com/usage/actions/token-permissions/)

| 配置位置 | 名称 | 用途 |
| --- | --- | --- |
| Repository Variables | `GHCR_REGISTRY` | 可选的镜像仓库地址，默认 `ghcr.io` |
| Secrets | `GHCR_USER` | 镜像仓库登录用户名 |
| Secrets | `GHCR_TOKEN` | 允许推送镜像和 `buildcache` 的令牌 |

- 每次推送到 `main` 都会为本次检出的提交创建独立的 `main-YYYYMMDD-<短SHA>` 预发布 Release，标签取提交日期和 SHA 的前七位，与 `vibe-agent version` 的输出一致。重跑同一提交会更新同一条 Release 及其构建附件。镜像推送到 `main-<提交 SHA>` 和 `latest`。
- 推送 `v*` Git 标签会发布同名镜像标签和正式 Release。手动运行工作流时可选择分支或标签，并通过 `release_tag` 为所选提交指定正式发布标签。已有标签需指向该提交，`latest` 保留给 `main` 镜像。`main` 上手动指定标签时会同时更新该分支的镜像标签。
- `main` 的纯文档变更会跳过流水线。手动运行时，选择其他分支且留空 `release_tag` 会执行前端和 Go 检查。 [流水线配置](.gitea/workflows/cicd.yaml)

## 开发机代理

### 下载、校验和安装

打开 Gitea Releases，下载与你的系统对应的二进制文件以及同一 Release 的 `SHA256SUMS.txt`，将两者放到同一目录。建议选用 `v*` 正式版本。通过 Release 说明中的提交链接可以查找对应源码，Gitea 也会依据该版本标签生成源码归档。 [Gitea Releases](https://gitea.eggleader.site/eggleader/home-hub-cloud/releases)

| 系统 | 文件 |
| --- | --- |
| macOS ARM64（Apple 芯片） | `vibe-agent-darwin-arm64` |
| Linux x86_64 | `vibe-agent-linux-amd64` |
| Windows x86_64 | `vibe-agent-windows-amd64.exe` |

在下载目录中校验文件，再复制到长期保留的路径并检查版本。

**macOS ARM64**

```sh
grep '  vibe-agent-darwin-arm64$' SHA256SUMS.txt | shasum -a 256 -c - &&
  mkdir -p "$HOME/.local/bin" &&
  install -m 755 vibe-agent-darwin-arm64 "$HOME/.local/bin/vibe-agent" &&
  "$HOME/.local/bin/vibe-agent" version
```

**Linux x86_64**

```sh
grep '  vibe-agent-linux-amd64$' SHA256SUMS.txt | sha256sum -c - &&
  mkdir -p "$HOME/.local/bin" &&
  install -m 755 vibe-agent-linux-amd64 "$HOME/.local/bin/vibe-agent" &&
  "$HOME/.local/bin/vibe-agent" version
```

**Windows x86_64（PowerShell）**

```powershell
$asset = 'vibe-agent-windows-amd64.exe'
$lines = @(Get-Content SHA256SUMS.txt | Where-Object { $_ -match '  vibe-agent-windows-amd64\.exe$' })
if ($lines.Count -ne 1 -or (Get-FileHash -LiteralPath $asset -Algorithm SHA256).Hash -ne ($lines[0] -split '\s+')[0]) {
    throw 'SHA256 校验失败'
}
$dir = Join-Path $env:LOCALAPPDATA 'Programs\vibe-agent'
New-Item -ItemType Directory -Force $dir | Out-Null
$agent = Join-Path $dir 'vibe-agent.exe'
Copy-Item -LiteralPath $asset -Destination $agent
& $agent version
```

如需从源码编译，可用 Go 1.26 或以上版本运行 `scripts/build_vibe_agents.sh <版本号>`，三个二进制和校验文件写入 `dist/release/`。当前平台的开发构建也可以使用下列命令。

```sh
mkdir -p bin
go build -o bin/vibe-agent ./cmd/vibe-agent
```

### 配置并启动代理

创建配置目录并写入 `config.json`。macOS 和 Linux 的文件路径为 `~/.config/vibe-agent/config.json`，Windows 为 `%USERPROFILE%\.config\vibe-agent\config.json`。填入中转服务地址和上报密钥。统一服务使用 `HUB_INGEST_TOKEN`，独立中转使用 `VIBE_INGEST_TOKEN`，共用密钥部署使用 `VIBE_TOKEN`。

```json
{
  "relayUrl": "https://relay.example.com",
  "token": "填写上报密钥",
  "deviceId": "dev-machine",
  "deviceName": "我的开发机"
}
```

优先级从低到高依次为默认值、配置文件、环境变量、命令行。使用 `--config` 或 `VIBE_CONFIG` 选择配置文件，`--config` 优先。默认配置文件缺失时可直接通过环境变量或命令行传值。

| 配置字段 | 环境变量 | `daemon` 参数 | 默认值 |
| --- | --- | --- | --- |
| `relayUrl` | `VIBE_RELAY_URL` | `--relay-url` | `http://127.0.0.1:8080` |
| `token` | `VIBE_TOKEN` | `--token` | 空，启动代理时必填 |
| `deviceId` | `VIBE_DEVICE_ID` | `--device-id` | 主机名生成的标识 |
| `deviceName` | `VIBE_DEVICE_NAME` | `--device-name` | 主机名 |
| `socketPath` | `VIBE_SOCKET_PATH` | `--socket` | macOS 和 Linux 为 `/tmp/vibe-agent.sock`，Windows 为 `%APPDATA%\vibe-agent\daemon.addr`，配置目录不可用时回退到系统临时目录 |
| `dshSessionsDir` | `VIBE_DSH_SESSIONS_DIR` | `--dsh-sessions-dir` | `$DSH_HOME/sessions`，未设置 `DSH_HOME` 时使用用户主目录下的 `.dsh/sessions` |

macOS 和 Linux 使用权限为 `0600` 的 Unix Socket。Windows 仅监听 `127.0.0.1` 的随机端口，自动创建端点文件目录。`hook` 和 `status` 从该文件读取地址与本机鉴权令牌，请与 `daemon` 使用同一账户运行。

```sh
"$HOME/.local/bin/vibe-agent" daemon
```

Windows 在 PowerShell 中使用安装时的路径启动。

```powershell
$agent = Join-Path $env:LOCALAPPDATA 'Programs\vibe-agent\vibe-agent.exe'
& $agent daemon
```

代理启动时上报，状态变化时立即上报，空闲时每 25 秒续期。网络故障写入日志，并在下一次心跳或状态变化时重试。会话按 Harness 和会话 ID 区分。`running` 连续 10 分钟没有新事件时回落为 `idle`，`idle` 连续 30 分钟没有新事件时清理。前台运行时可用 `Ctrl+C` 停止，代理会清理本机端点。

### 安装 Hook

```sh
"$HOME/.local/bin/vibe-agent" install --all
"$HOME/.local/bin/vibe-agent" install codex
"$HOME/.local/bin/vibe-agent" install antigravity
```

Windows 可在另一个 PowerShell 窗口运行 `& $agent install --all`，其中 `$agent` 指向已安装的 `vibe-agent.exe`。生成的 Hook 命令由 `cmd.exe /c` 执行，支持安装路径和端点路径中的空格。若宿主允许配置 Hook Shell，请选择 `cmd.exe`。路径中的 `%` 和 `!` 有环境变量展开语义，请使用其他路径。

`install --all` 自动写入 Codex 和 Antigravity 的 Hook 配置，最后提示 ZCode 的手动配置入口。`print-hooks codex` 和 `print-hooks antigravity` 可分别输出可用的 JSON 配置。

可通过 `--codex-dir`、`--gemini-dir`、`--binary`、`--socket` 指定安装位置和连接参数。重复运行会更新本项目的条目并保留其他 Hook。自定义本机端点时，请让 `daemon`、`install` 和 `status` 使用同一路径。

- **Codex** 写入 `~/.codex/hooks.json`。`SessionStart` 和 `Stop` 设为空闲，`UserPromptSubmit`、`PreToolUse`、`PostToolUse` 设为运行，`SessionEnd` 移除会话。`PermissionRequest` 持续 1.5 秒后才会显示黄灯，期间同一会话的工具或终止事件会取消黄灯。安装器只读检查 `~/.codex/config.toml`，若需要启用，请在已有 `[features]` 表中添加 `hooks = true`，或创建该表。也可在 Codex 的 `/hooks` 中查看并信任新条目。[Codex Hook 说明](https://learn.chatgpt.com/docs/hooks)
- **Antigravity** 写入 `~/.gemini/config/hooks.json` 的 `vibe-coding-light` 分组。安装的 `PreToolUse` 只匹配 `ask_question`，将会话设为等待并输出 `{"decision":"allow"}`。`allow` 将权限决策交给后续 Hook 或默认策略，工具仍可向用户提问。其他已注册事件输出 `{}`。`PreInvocation`、`PostToolUse` 和 `PostInvocation` 设为运行，`SessionStart` 设为空闲。`Stop` 在 `fullyIdle` 为 `true` 或缺省时设为空闲。`fullyIdle` 为 `false` 时保持运行，详情为空时显示「后台任务运行中」。[Antigravity Hook 说明](https://antigravity.google/docs/hooks/)

Hook 从标准输入读取 JSON，优先采用显式项目名，再尝试提取工作目录的目录名。标题、详情和工具名会过滤常见凭据格式，包括 Bearer、`sk-` 密钥和 secret、token、API key 等赋值。读取输入和向代理转发共用 250 毫秒的预算，输入或连接异常时正常退出。

### 配置 ZCode Desktop 和 CLI

ZCode Hook 支持 macOS ARM64、Linux AMD64 和 Windows AMD64。启动代理后，在 macOS 或 Linux 上打印 Desktop 设置需要的命令。

```sh
"$HOME/.local/bin/vibe-agent" print-hooks zcode
```

在 ZCode Desktop 的 `Settings → Hooks` 中分别选择 `SessionStart`、`UserPromptSubmit`、`PreToolUse`、`PermissionRequest`、`PostToolUse`、`PostToolUseFailure`、`Stop`，把输出中对应事件名下方的一整行粘贴为命令并保存。`vibe-agent install zcode` 也可直接打印这七条命令。

**Windows AMD64（PowerShell）**

1. 按上文安装 `vibe-agent.exe`，准备 `%USERPROFILE%\.config\vibe-agent\config.json`。用启动 ZCode Desktop 的同一个账户打开 PowerShell，并保持代理运行。

   ```powershell
   $agent = Join-Path $env:LOCALAPPDATA 'Programs\vibe-agent\vibe-agent.exe'
   & $agent daemon
   ```

2. 在另一个 PowerShell 窗口打印七条 Hook 命令。使用了其他安装路径时，将 `$agent` 改为对应的完整路径。

   ```powershell
   $agent = Join-Path $env:LOCALAPPDATA 'Programs\vibe-agent\vibe-agent.exe'
   & $agent print-hooks zcode --os windows --binary $agent
   ```

3. 打开 ZCode Desktop 的 `Settings → Hooks`，为每个事件添加对应命令，保留路径两侧的双引号。若可以选择 Hook Shell，请选择 `cmd.exe`。默认使用 `%APPDATA%\vibe-agent\daemon.addr` 连接代理。如果用 `daemon --socket` 指定了其他端点，请在打印命令时也传入相同的 `--socket`。
4. 在 ZCode 中打开一个项目并提交提示，用 `& $agent status --json` 查看 `harness` 为 `zcode` 的会话。使用自定义端点时，查询也需指定同一路径。

在一台机器上为另一台机器生成命令时，可指定 `--os windows`、`--os darwin` 或 `--os linux`，并用 `--binary` 填入目标机器的安装路径。省略 `--binary` 时，跨平台输出使用目标机器 `PATH` 中的 `vibe-agent` 或 `vibe-agent.exe`。可用 `--config` 从可读取的代理配置文件中取出 `socketPath`，其中的路径应符合目标系统。默认端点下会省略 `--socket`，显式指定的端点会写入每条命令。

使用 `hooks.<事件名>` 分组结构的 ZCode CLI 项目，可将 `--zcode-config` 指向该项目使用的 JSON 文件。安装会更新代理自己的七个条目并保留现有 Hook。

```sh
"$HOME/.local/bin/vibe-agent" install zcode --zcode-config "./zcode-hooks.json"
```

`SessionStart` 和 `Stop` 设为空闲，提交提示和工具事件设为运行。`PermissionRequest` 在同一会话持续 1.5 秒后显示黄灯，工具开始、完成、失败、提交提示或停止会取消尚未触发的黄灯。`PostToolUseFailure` 在没有自定义详情时显示工具执行失败。代理也接受 `SessionEnd` 来清理会话。缺少会话 ID 时，按归一化工作目录生成稳定标识，工作目录缺失时使用项目名。同一工作目录下没有会话 ID 的事件共用这个标识。ZCode Hook 以退出码 `0` 静默放行。

### DeepSeek Harness（Desktop / CLI / Web）零配置接入

在 macOS ARM64、Linux AMD64 或 Windows AMD64 上启动 `vibe-agent daemon`，即可追踪写入本机会话目录的 DeepSeek Harness Desktop、CLI 和 Web 会话。代理每 500 毫秒扫描一次 `$DSH_HOME/sessions`，未设置 `DSH_HOME` 时使用用户主目录下的 `.dsh/sessions`。目录尚未创建时，代理会继续运行并自动发现之后出现的会话。

使用自定义会话目录时，可在启动时传入 `vibe-agent daemon --dsh-sessions-dir "会话目录"`，设置环境变量 `VIBE_DSH_SESSIONS_DIR`，或在 `config.json` 中填写 `"dshSessionsDir"`。将任一配置来源的值设为 `off`、`disabled` 或 `none` 可关闭监听，大小写和首尾空白均可忽略。

代理增量读取 `<会话目录>/*/session-*/session.*.jsonl.zstd` 和同名的明文 `.jsonl`，启动时只重放最近 30 分钟修改过的文件。运行和空闲超时按最后事件时间计算。等待授权或回答、后台任务、会话标题和项目名都会反映在状态中，内部子代理会话会被过滤。上报仅使用脱敏后的会话元数据和状态摘要，提示正文和工具参数原文保留在本机。

运行 `vibe-agent status` 或 `vibe-agent status --json` 可查看 `harness` 为 `dsh` 的会话。已有 Hook 桥接时，也可通过 `vibe-agent hook --harness dsh --event <事件名>` 从标准输入转发标准 Hook 事件。

### 查看状态

```sh
"$HOME/.local/bin/vibe-agent" status
"$HOME/.local/bin/vibe-agent" status --json
```

Windows 在 PowerShell 中使用 `& $agent status` 或 `& $agent status --json`。表格显示本机聚合状态、会话明细和最近一次成功上报的时间。JSON 输出沿用单设备快照的字段，并增加 `lastReportAt`，值为 `0` 时表示尚未成功上报。

### macOS 登录自启

先将二进制安装到 `~/.local/bin/vibe-agent` 并准备代理配置，然后创建 LaunchAgent 配置和日志目录。

```sh
mkdir -p "$HOME/Library/LaunchAgents" "$HOME/Library/Logs/vibe-agent"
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

测试覆盖状态聚合、两套 SSE 鉴权、刷新终态补发与超时、内嵌 SPA 路由、Hook 协议、DeepSeek Harness 增量重放和端到端上报。涉及配置文件、会话日志和 Socket 的测试使用 `t.TempDir()` 创建隔离目录。
