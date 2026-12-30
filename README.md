# Vibe Light

Vibe Light 把开发机上的智能体会话汇总到系统托盘。你可以看到哪个项目在运行、哪个会话正在等你确认，也可以在 ESP32 触摸屏上查看多台设备的状态。

云端服务已拆分至 `home_project`。本仓库维护三个客户端模块。

| 目录 | 职责 |
| --- | --- |
| [desktop/](desktop/) | Electron 托盘小程序，负责连接设置、会话面板、Hook 管理和本地引擎的启停 |
| [agent/](agent/) | 纯 Go 引擎 `vibe-agent`，接收 Hook、读取本机会话日志、聚合状态并上报 |
| [firmware/](firmware/) | ESP32-S3 触摸屏固件、AI 用量快照规范和协议测试向量 |

## 下载与安装

从 [GitHub Releases](https://github.com/eggleader-zhang/vibe-light/releases) 选择一个版本，推荐使用 `v*` 正式版。下载下表中的一个桌面包和同一版本的 `SHA256SUMS.txt`，校验通过后再安装。**桌面包已内置引擎，无需另装 Go 或下载 CLI。**

| 平台 | 下载文件 | 安装与启动 |
| --- | --- | --- |
| macOS ARM64（Apple 芯片） | `Vibe-Light-macOS-arm64.zip` | 解压，将 `Vibe Light.app` 拖到「应用程序」后打开。如提示“已损坏”，请按下方说明放行 |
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

如果下载了全部八个文件和校验清单，可在同一目录下运行 `sha256sum -c SHA256SUMS.txt`（Linux）或 `shasum -a 256 -c SHA256SUMS.txt`（macOS）一次校验全部文件。

### macOS 首次打开与 Gatekeeper 放行

macOS 包使用 ad-hoc 临时签名，未经 Apple 公证。首次用浏览器下载并解压后，Gatekeeper 可能提示应用“已损坏”。**仅在确认下载来源可信且 SHA256 校验通过后**，将应用放入「应用程序」，在终端执行以下命令解除隔离，再重新打开。

```bash
xattr -cr /Applications/Vibe\ Light.app
```

首次放行后，后续版本可直接在应用内在线更新。应用所在目录可写时，点击「安装并重启」，更新器会自动解除新版隔离、完成 ad-hoc 重签并替换旧版，正常情况下不会再弹出“已损坏”提示。

### 首次连接

1. 准备好 `home_project` 的服务基址和有上报权限的访问令牌。如果已经单独运行 `vibe-agent daemon`，先停止它，再交给桌面端托管。
2. 在「连接设置」中填写 API 地址、访问令牌和设备名称。地址可包含反向代理路径前缀，例如 `https://hub.example.com/home-hub`。高级设置可指定设备标识和 DeepSeek 会话目录。
3. 点击「连接并自动适配」。客户端会发送一次空会话上报来验证连接，保存配置，为检测到的 Codex、Antigravity 和 Claude Code（仅 CLI）安装 Hook，启动引擎并尝试开启登录自启。
4. 在智能体中发起一次任务，点击托盘图标查看项目、会话和上报延迟。面板还可暂停或恢复上报、切换适配、查看日志和管理自启。关闭面板后应用仍驻留托盘，选择「退出」才会结束托管的引擎。

托盘**黄灯**表示等待授权或回答，**红灯**表示运行中，**绿灯**表示空闲，**灰灯**表示暂停或未连接。多个会话并存时，等待输入的会话优先显示。

### 应用内在线更新与镜像源加速

打开托盘面板的「连接与更新设置」，在「在线更新与下载源」中点击「检查更新」。发现新版本后，点击「立即更新」。应用会按平台和安装方式选择 GitHub Releases 附件，下载后自动核对 `SHA256SUMS.txt`。校验通过后按界面提示安装，Windows 便携版需解压替换，Linux deb 包可复制安装命令到终端执行。

- **下载源**默认使用「GitHub 直连」。下载较慢时，选择「使用镜像加速」，填入可信镜像地址（如 `https://gh-proxy.com/`）并保存。也可用 `{url}` 代表原始链接，地址留空时使用直连。
- **启用镜像后**，应用优先从镜像下载安装包，下载或校验失败会自动改用 GitHub 直连重试。发布信息和校验清单仍优先直连 GitHub，失败后再尝试镜像。
- **预览版**可通过「接收预览版更新 (main)」开关选择。首次使用时，正式版默认关闭，`main-*` 预览版默认开启。

## Harness 支持矩阵

| Harness | 接入方式 | 状态与管理能力 |
| --- | --- | --- |
| Codex（Desktop / CLI） | 托管 `~/.codex/hooks.json`，桌面端可在 `~/.codex/config.toml` 的 `[features]` 段设置 `hooks = true` | 跟踪会话起止、提示提交、工具调用和授权等待，支持安装、卸载与路径修复 |
| Antigravity | 托管 `~/.gemini/config/hooks.json` 中的 `vibe-coding-light` 分组 | `ask_question` 触发等待回答，`Stop` 时若 `fullyIdle=false` 则仍显示后台任务运行中 |
| DeepSeek Harness（dsh） | 自动增量读取 `$DSH_HOME/sessions`，默认目录为 `~/.dsh/sessions` | 支持写入本机的 Desktop、CLI 和 Web 会话，识别 `.jsonl` 和 `.jsonl.zstd` 日志。可切换监听或在会话目录填 `off` 关闭 |
| Claude Code（仅 CLI） | 检测到配置目录后自动安装 Hook，默认写入 `~/.claude/settings.json`。面板开关可安装或卸载，重新检测可修复路径 | 启动会话和本轮结束时亮绿灯。提交提示、调用普通工具或工具返回结果（含失败）时亮红灯。`AskUserQuestion` 和 MCP 交互表单立即亮黄灯。会话结束后从列表移除 |

Codex 和 Claude Code 的 `PermissionRequest` 持续 1.5 秒后才亮黄灯，避免短暂授权引起灯色闪烁。Claude Code 的托管 `Notification` 只订阅 `elicitation_dialog`，空闲提醒 `idle_prompt` 不会触发黄灯。Hook 不向 Claude Code 输出内容，也不参与权限决策。

**Codex 升级提示**　从 v1.2.3 起，Vibe Light 将 Codex 的 `SessionEnd` 超时设为 3 秒。若旧配置仍提示 `clamping SessionEnd hook timeout to 3s`，升级后在「自动适配」中关闭再开启一次 Codex，或用新版命令行引擎执行 `vibe-agent install codex`。此警告表示 Codex 已自动缩短超时，会话仍可正常上报。

如果显示「已自动适配」却看不到新任务，请在 Codex 桌面端的「设置 → Hooks」或 CLI 的 `/hooks` 中检查是否有待审核的 Hook。核对命令指向本机的 `vibe-agent` 后再信任，并发起新任务验证。详见 [Codex Hook 审核说明](https://learn.chatgpt.com/docs/hooks#review-and-trust-hooks)。

如果 Claude Code 使用自定义目录，请让 Vibe Light 启动时也能读取同一个 `CLAUDE_CONFIG_DIR`。引擎只管理 `settings.json` 顶层 `hooks` 中由 `vibe-agent` 托管的条目，保留其他设置和自定义 Hook。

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
# --all 安装 Codex、Antigravity 和 Claude Code CLI 的 Hook，DeepSeek 默认监听。
vibe-agent install --all --enable-codex-feature
vibe-agent daemon
```

另开终端运行 `vibe-agent status --json` 查看会话和最近一次上报结果。引擎在状态变化时上报，空闲时每 25 秒发送心跳。运行 `vibe-agent uninstall --all` 可移除三种智能体的托管 Hook。

如需单独管理 Claude Code CLI，可先预览要写入的 JSON。`inspect`、`install` 和 `uninstall` 按 `--claude-dir`、非空的 `CLAUDE_CONFIG_DIR`、`~/.claude` 的顺序确定配置目录。

```bash
vibe-agent print-hooks claude
vibe-agent install claude
vibe-agent inspect --json
```

运行 `vibe-agent uninstall claude` 可单独停用 Claude Code 适配。若安装时用 `--claude-dir` 指定了目录，卸载时请传入相同的目录。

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

首次打包前运行 `npm --prefix desktop ci` 安装依赖。GitHub Actions 在三个系统上分别原生打包，本地可用 `DESKTOP_TARGETS` 验证当前平台。macOS 包需在 macOS 上构建，`afterPack` 才会为应用执行 ad-hoc 重签。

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

Electron 通过打包参数接收 SemVer，源码中的 `desktop/package.json` 保持不变。例如 `dev` 对应 `1.0.0-dev`，`v1.2.3-beta.1` 对应 `1.2.3-beta.1`，`main-20261214-c278fc7` 对应 `1.0.0-main.20261214.c278fc7`。带前导零的纯数字短 SHA 会加上 `g` 前缀，例如 `0123456` 转为 `g0123456`。可运行 `scripts/build_desktop.sh v1.2.3 --print-semver` 单独查看转换结果。

更新器通过包内的 `vibeReleaseTag` 读取原始标签，通过 `vibeUpdateRepo` 定位 GitHub 仓库。本地打包优先使用 `VIBE_UPDATE_REPO`，其次使用 `GITHUB_REPOSITORY`（格式均为 `所有者/仓库名`），两者均为空时沿用默认的 `eggleader-zhang/vibe-light`。GitHub Actions 构建的应用从当前仓库获取更新。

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

## GitHub Actions 与 GitHub Releases

[发布工作流](.github/workflows/release.yml) 可在 [GitHub Actions](https://github.com/eggleader-zhang/vibe-light/actions/workflows/release.yml) 查看和手动运行。推送到 `main` 时，若改动仅涉及 `**/*.md`、`docs/**`、`plans/**` 或 `LICENSE`，则跳过构建。同一手工指定的标签或同一引用的任务串行运行，不取消正在执行的构建。

1. `version` 确定提交 SHA、原始标签、Electron 版本和发布策略。已有标签必须指向本次提交。
2. macOS ARM64、Windows x64 和 Linux x64 在各自的原生运行器上并行构建。每端按 `agent/go.mod` 安装 Go，运行 `go vet` 和测试，macOS 与 Linux 额外开启竞态检测。随后编译本机引擎，使用 Node.js 22 运行桌面端类型检查、测试和构建，最后用 electron-builder 打包并上传产物。
3. 三端全部成功且版本满足发布条件后，`release` 汇总并检查五个桌面包和三个 CLI，按固定顺序生成 `SHA256SUMS.txt`。工作流使用具有 `contents: write` 权限的内置令牌，通过 GitHub CLI 将九个附件发布到 [GitHub Releases](https://github.com/eggleader-zhang/vibe-light/releases)。重跑同一版本会更新标题、说明和预发布状态，覆盖同名附件并保留其他附件。

| 触发方式 | 发布策略 |
| --- | --- |
| 推送到 `main` | 按提交日期和 SHA 前七位生成独立的 `main-YYYYMMDD-<7位SHA>` 预发布 |
| 推送 `v*` 标签 | 以原标签创建正式 Release，标题为 `Vibe Light <标签>` |
| 手动运行 | `release_tag` 优先于所选引用。`main-*` 标记为预发布，`dev` 只构建，其余有效标签正式发布。留空时沿用上面的规则，其他引用以 `dev` 测试和构建 |

如需让应用内更新发现手动发布的版本，请使用 `v1.2.3` 这样的 SemVer 标签或标准的 `main-YYYYMMDD-<7位SHA>` 标签。其他自定义名称可在发布页手动下载。

## 许可协议

本项目采用 **MIT + NO CLAUDE License (MITNC-1.0)**（`SPDX-License-Identifier: LicenseRef-MITNC-1.0`），详情见 [LICENSE](LICENSE)。
