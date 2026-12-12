# Vibe Light

Vibe Light 把开发机上的智能体会话汇总到系统托盘。你可以看到哪个项目在运行、哪个会话正在等你确认，也可以在 ESP32 触摸屏上查看多台设备的状态。

云端服务已拆分至 `home_project`。本仓库维护三个客户端模块。

| 目录 | 职责 |
| --- | --- |
| [desktop/](desktop/) | Electron 托盘小程序，负责连接设置、会话面板、Hook 管理和本地引擎的启停 |
| [agent/](agent/) | 纯 Go 引擎 `vibe-agent`，接收 Hook、读取本机会话日志、聚合状态并上报 |
| [firmware/](firmware/) | ESP32-S3 触摸屏固件、AI 用量快照规范和协议测试向量 |

## 下载与安装

从 [Gitea Releases](https://gitea.eggleader.site/eggleader/home-hub-cloud/releases) 选择一个版本，推荐使用 `v*` 正式版。下载下表中的一个桌面包和同一版本的 `SHA256SUMS.txt`，校验通过后再安装。**桌面包已内置引擎，无需另装 Go 或下载 CLI。**

| 平台 | 下载文件 | 安装与启动 |
| --- | --- | --- |
| macOS ARM64（Apple 芯片） | `Vibe-Light-macOS-arm64.zip` | 解压，将 `Vibe Light.app` 拖到「应用程序」后打开。当前构建未签名 |
| Windows x64 安装版 | `Vibe-Light-Windows-x64-Setup.exe` | 运行安装向导，选择安装目录 |
| Windows x64 便携版 | `Vibe-Light-Windows-x64-portable.zip` | 完整解压到固定目录，运行其中的 `Vibe Light.exe` |
| Linux x64 AppImage | `Vibe-Light-Linux-x64.AppImage` | 执行 `chmod +x Vibe-Light-Linux-x64.AppImage`，再运行 `./Vibe-Light-Linux-x64.AppImage` |
| Linux x64 deb | `Vibe-Light-Linux-x64.deb` | 在 Debian 或 Ubuntu 上执行 `sudo apt install ./Vibe-Light-Linux-x64.deb` |

### 校验 SHA256

在下载目录执行对应命令。以下示例只校验选中的文件，下载其他包时替换文件名即可。

```bash
# macOS
grep '  Vibe-Light-macOS-arm64\.zip$' SHA256SUMS.txt | shasum -a 256 -c -

# Linux
grep '  Vibe-Light-Linux-x64\.AppImage$' SHA256SUMS.txt | sha256sum -c -
```

```powershell
# Windows PowerShell
$file = 'Vibe-Light-Windows-x64-Setup.exe'
$hash = (Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash
if ((Get-Content SHA256SUMS.txt) -notcontains "$hash  $file") {
    throw 'SHA256 校验失败'
}
```

### 首次连接

1. 准备好 `home_project` 的服务基址和有上报权限的访问令牌。如果已经单独运行 `vibe-agent daemon`，先停止它，再交给桌面端托管。
2. 在「连接设置」中填写 API 地址、访问令牌和设备名称。地址可包含反向代理路径前缀，例如 `https://hub.example.com/home-hub`。高级设置可指定设备标识、DeepSeek 会话目录和 ZCode 配置文件。
3. 点击「连接并自动适配」。客户端会发送一次空会话上报来验证连接，保存配置，为检测到的 Codex 和 Antigravity 安装 Hook，启动引擎并尝试开启登录自启。
4. 在智能体中发起一次任务，点击托盘图标查看项目、会话和上报延迟。面板还可暂停或恢复上报、切换适配、查看日志和管理自启。关闭面板后应用仍驻留托盘，选择「退出」才会结束托管的引擎。

托盘**黄灯**表示等待授权或回答，**红灯**表示运行中，**绿灯**表示空闲，**灰灯**表示暂停或未连接。多个会话并存时，等待输入的会话优先显示。

## Harness 支持矩阵

| Harness | 接入方式 | 状态与管理能力 |
| --- | --- | --- |
| Codex（Desktop / CLI） | 托管 `~/.codex/hooks.json`，桌面端可在 `~/.codex/config.toml` 的 `[features]` 段设置 `hooks = true` | 跟踪会话起止、提示提交、工具调用和授权等待，支持安装、卸载与路径修复 |
| Antigravity | 托管 `~/.gemini/config/hooks.json` 中的 `vibe-coding-light` 分组 | `ask_question` 触发等待回答，`Stop` 时若 `fullyIdle=false` 则仍显示后台任务运行中 |
| DeepSeek Harness（dsh） | 自动增量读取 `$DSH_HOME/sessions`，默认目录为 `~/.dsh/sessions` | 支持写入本机的 Desktop、CLI 和 Web 会话，识别 `.jsonl` 和 `.jsonl.zstd` 日志。可切换监听或在会话目录填 `off` 关闭 |
| ZCode（Desktop / CLI） | 点击「复制 / 配置」，将七条命令逐项粘贴到「设置 → Hooks」，或选择兼容的 JSON 文件写入托管 Hook | 跟踪提示、授权、工具成功或失败和停止事件。指定 JSON 文件后可一键卸载托管条目 |

Codex 和 ZCode 的 `PermissionRequest` 持续 1.5 秒后才显示等待状态，避免短暂授权引起灯色闪烁。

## 无界面环境使用命令行引擎

按平台下载 `vibe-agent-darwin-arm64`、`vibe-agent-linux-amd64` 或 `vibe-agent-windows-amd64.exe`，按上文校验后将其放到固定目录，改名为 `vibe-agent`（Windows 为 `vibe-agent.exe`）并加入 `PATH`。macOS 和 Linux 还需赋予执行权限。

默认配置为用户主目录下的 `.config/vibe-agent/config.json`，可用 `--config` 或 `VIBE_CONFIG` 指定其他路径。将下面的示例保存到该文件，替换地址和令牌，并限制文件的读取权限。

```json
{
  "relayUrl": "https://hub.example.com",
  "token": "替换为上报令牌",
  "deviceName": "我的开发机"
}
```

```bash
vibe-agent version
vibe-agent test-connection
vibe-agent inspect --json
# --all 安装 Codex 和 Antigravity，DeepSeek 默认监听，ZCode 单独配置。
vibe-agent install --all --enable-codex-feature
vibe-agent print-hooks zcode
vibe-agent daemon
```

另开终端运行 `vibe-agent status --json` 查看会话和最近一次上报结果。引擎在状态变化时上报，空闲时每 25 秒发送心跳。需要管理 ZCode CLI 的 JSON 文件时，执行 `vibe-agent install zcode --zcode-config ./zcode-hooks.json`，卸载时将 `install` 换成 `uninstall`。

## 本地开发与打包

以下命令从仓库根目录执行。准备 Go 1.26 或更高版本、Node.js 22.12 或更高版本、npm 和 Bash。Go 竞态测试还需要启用 CGO 并安装 C 编译器。

### 引擎

```bash
(
  cd agent
  go vet ./...
  go test -race -count=1 ./...
  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null ./internal/agent
  go build -o ../bin/vibe-agent ./cmd/vibe-agent
)
```

### 桌面端

```bash
# 同步三端引擎到测试和打包共用的资源目录，缺少时会先交叉编译。
scripts/build_desktop.sh dev --prepare-only
(
  cd desktop
  npm ci
  npm run typecheck
  npm test
  npm run build
  npm run dev
)
```

[真实 Go 契约测试](desktop/tests/contract.test.ts) 根据当前 Node 平台和架构查找 `desktop/resources/bin/` 下的引擎，文件缺失时会跳过。例如 Linux x64 使用 `linux-x64/vibe-agent`。开发启动可用 `VIBE_AGENT_BIN` 指定引擎，契约测试仍按资源路径查找。

### 生成发布文件

首次打包前运行 `npm --prefix desktop ci` 安装依赖。完整跨平台打包可使用下方 CI 中带 Wine 的构建环境，本地可选择单个平台验证。

```bash
# 单独交叉编译三个 CLI，生成初步校验清单
scripts/build_vibe_agents.sh v1.2.3

# 默认依次构建 mac、win、linux，输出五个桌面包并更新清单
scripts/build_desktop.sh v1.2.3

# 也可只选择部分目标，多个目标用逗号或空格分隔
DESKTOP_TARGETS=mac scripts/build_desktop.sh v1.2.3
DESKTOP_TARGETS=win,linux scripts/build_desktop.sh v1.2.3
```

两个脚本都优先使用位置参数，其次读取 `VERSION`，默认值为 `dev`。引擎保留原始发布标签。只有自定义构建名同时包含空白、单引号和双引号时，Go 脚本才会把空白替换为连字符。

Electron 通过打包参数接收 SemVer，源码中的 `desktop/package.json` 保持不变。例如 `dev` 对应 `1.0.0-dev`，`v1.2.3-beta.1` 对应 `1.2.3-beta.1`，`main-20261212-abc1234` 对应 `1.0.0-main.20261212.abc1234`。

产物写入 `dist/release/`。桌面打包会把目录中现有的桌面包和三个 CLI 一并写入 `SHA256SUMS.txt`。切换版本并准备发布时请重新构建全部目标，避免混入其他版本的安装包。

## ESP32-S3 Touch AMOLED 2.16 固件

[Home Hub 固件](firmware/home_hub/) 使用 ESP-IDF 5.5.2、Waveshare BSP 和 LVGL 9。首次配置时，按实际安装位置加载 ESP-IDF 环境，并准备本地配置文件。

```bash
source "$HOME/esp/esp-idf-v5.5.2/export.sh"
cd firmware/home_hub
cp -n main/home_hub_cloud_local.h.example main/home_hub_cloud_local.h
```

在 `main/home_hub_cloud_local.h` 中将 `HOME_HUB_CLOUD_BASE_URL` 设为服务基址，省略 `/api/v1`，将 `HOME_HUB_CLOUD_TOKEN` 设为设备访问令牌。该文件含密钥，请勿提交。继续在同一终端执行下列命令，串口替换为实际设备路径。

```bash
# 首次构建时设置芯片目标
idf.py set-target esp32s3
idf.py build
idf.py -p /dev/cu.usbmodem2101 flash monitor
```

应用固件位于 `firmware/home_hub/build/home_hub.bin`。设备连接 Wi-Fi 后，通过 SSE 接收云端推送。接口定义可对照[固件云端客户端](firmware/home_hub/main/home_hub_cloud.c)。

| 接口 | 用途 |
| --- | --- |
| `PUT /api/v1/devices/{deviceId}/report` | 本机引擎上报设备名称和会话列表 |
| `GET /api/v1/stream/devices`、`GET /api/v1/stream/devices/{deviceId}` | 固件订阅设备列表或单机详情 |
| `GET /api/v1/stream/usage`、`POST /api/v1/usage/refresh` | 订阅 AI 用量快照和刷新进度，或请求刷新 |

[协议目录](firmware/protocol/) 包含 [快照 v1 Schema](firmware/protocol/ai-usage-snapshot-v1.schema.json)、[快照 v2 规范](firmware/protocol/ai-usage-snapshot-v2.md)、[v2 Schema](firmware/protocol/ai-usage-snapshot-v2.schema.json) 和 [BLE v1 帧规范](firmware/protocol/ai-usage-ble-v1.md)。当前固件的 [默认配置](firmware/home_hub/sdkconfig.defaults) 关闭蓝牙。修改 `fixtures/*.source.json` 后，在仓库根目录重新生成传输样例和测试向量。

```bash
python3 firmware/protocol/tools/generate_test_vectors.py
python3 firmware/protocol/tools/generate_v2_test_vectors.py
```

## Gitea CI/CD

[构建工作流](.gitea/workflows/cicd.yaml) 在 `intel-build` 上运行。同一分支或发布标签的构建串行执行，纯文档等匹配忽略规则的推送会跳过。Runner 需能运行 Docker、Git、Bash、curl 和 Python 3，Actions 内置令牌需有写入 Release 的权限。

1. `golang:1.26` 执行 Go 静态检查、竞态测试和 Windows 测试编译，生成三端 CLI。
2. `electronuserland/builder:22-wine` 同步引擎，确认 Linux x64 引擎版本，安装 npm 依赖并运行类型检查和测试，随后构建五个桌面包和统一校验清单。
3. 满足发布条件时，[发布脚本](scripts/publish_gitea_release.sh) 上传五个桌面包、三个 CLI 和 `SHA256SUMS.txt`，共九个附件。重跑同一版本会更新同名附件，保留其他附件。

| 触发方式 | 发布策略 |
| --- | --- |
| 推送到 `main` | 按提交日期和 SHA 前七位生成独立的 `main-YYYYMMDD-<7位SHA>` 预发布 |
| 推送 `v*` 标签 | 以原标签创建正式 Release，标题为 `Vibe Light <标签>` |
| 手动运行 | 填写 `release_tag` 可指定正式标签，已有标签必须指向本次提交。留空时沿用所选引用的规则，其他分支仅测试和构建 |
