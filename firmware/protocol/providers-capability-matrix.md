# 首批 Provider 能力审计

首次审计于 2026-08-30 完成，2026-09-01 复核实现，2026-10-13 复核 OpenCode 新控制台。本轮接口复核于 2026-12-07 完成。

支持 ChatGPT/Codex 个人订阅、Kimi Coding Plan、OpenCode Go、Grok SuperGrok / Grok Build、Ollama Cloud 和 DeepSeek 官方 API 余额。

## 结论摘要

| Provider ID | 数据源 | Android 认证可行性 | 自动同步结论 | MVP 策略 |
| --- | --- | --- | --- | --- |
| `openai.codex` | OpenAI Device Code OAuth + Codex 客户端 `wham/usage` | **个人项目已验证**设备码登录、令牌刷新和真实额度 HTTP 200 | `IMPLEMENTED_WITH_COMPAT_RISK` | 按实际窗口时长映射，主额度缺少可用窗口时回退到 `additional_rate_limits` |
| `kimi.coding_plan` | 用户输入 Kimi Code Token + `GET https://api.kimi.com/coding/v1/usages` | **已验证**可读取 5 小时与 7 天窗口 | `IMPLEMENTED_WITH_COMPAT_RISK` | 兼容 `user.membership.level` 和基于 `remaining` 的用量推算 |
| `opencode.go` | 官方设备码 OAuth + `GET https://opencode.ai/console/api/go/status`，兼容旧 Usage API | **已实现**：工作区绑定登录；登录入口已验证，真实账号额度待手机复核 | `IMPLEMENTED_WITH_COMPAT_RISK` | Go / Go Plus 的 `access.meters` 转通用三窗口；旧配置与缓存保留；凭据仅存手机 |
| `xai.grok` | xAI Device Code OAuth + CLI-proxy `user`/`billing` | **已实现** SuperGrok / Grok Build 订阅窗口读取 | `IMPLEMENTED_WITH_COMPAT_RISK` | 兼容 Unified Billing 的 `onDemandUsed` / `onDemandCap` 与 HTTP `402` / `426` |
| `ollama.cloud` | 用户输入 Ollama API Key + 官方 `GET https://ollama.com/api/balance` | API Key 使用 Bearer 认证 | `IMPLEMENTED_WITH_COMPAT_RISK` | 读取套餐内额度和购买的余额，兼容旧套餐的会话与周窗口 |
| `deepseek.api` | 用户输入 DeepSeek API Key + `GET https://api.deepseek.com/user/balance` | **已实现**：按货币读取预付费余额 | `IMPLEMENTED` | Token 仅存 Keystore；金额用分；不读取 Chat 会员额度 |

`openai.api`（OpenAI API Platform Organization Usage/Costs）有正式 Admin API，但它不是 ChatGPT/Codex 个人订阅。本项目首版不接入，避免把 API 账单冒充个人订阅余量。

Google AI / Gemini（`google.gemini`）已移除。个人账号迁移至 Antigravity 后，外部客户端读取订阅额度受限，本项目无法稳定同步。 [Google 个人账号迁移公告](https://github.com/google-gemini/gemini-cli/discussions/28017)

## 1. ChatGPT/Codex 个人订阅

### 已确认

本机安装的 OpenAI 官方 `codex-cli 0.151.0` 生成的 App Server Schema 包含：

- `account/rateLimits/read`；
- 单窗口结构 `RateLimitWindow`：`usedPercent`、`windowDurationMins`、`resetsAt`；
- `RateLimitSnapshot.primary` 与 `secondary`；
- `rateLimitsByLimitId`，允许按 `limit_id`（例如 `codex`）返回多个限额桶；
- 官方客户端二进制中存在内部 `/wham/usage` 路径。

这些信息确认统一模型必须支持“一个订阅对应多个额度窗口”。当前个人项目进一步通过 OpenAI Device Code 流程获得本机账号授权，并已真实读取用量；这仍不等于 OpenAI 对第三方通用应用承诺了长期稳定的公开个人订阅 API。

### 当前实现与兼容性边界

实现使用 `auth.openai.com` 的一次性设备码授权，不复制浏览器 Cookie，也不要求用户粘贴内部 Access Token。额度查询使用当前 Codex 客户端采用的 ChatGPT usage 路由。真实响应曾只包含一个 `primary_window`，但其 `limit_window_seconds=604800`，因此该窗口必须显示为 `7d`，不能按字段名硬编码为 `5h`。

优先读取顶层 `rate_limit`。当主额度没有可用窗口时，从 `additional_rate_limits[]` 的 `rate_limit` 回退读取可用窗口，保留各限额桶、实际时长和重置时间。 [Codex 附加限额结构](https://github.com/openai/codex/blob/main/codex-rs/codex-backend-openapi-models/src/models/additional_rate_limit_details.rs)

仍缺少以下长期稳定性保证：

1. 第三方 Android App 可使用的 ChatGPT/Codex 个人账号授权流程；
2. 有稳定契约、允许第三方调用的个人订阅剩余量接口；
3. 对该数据用途和 Token 处理方式的公开承诺。

因此状态为 `IMPLEMENTED_WITH_COMPAT_RISK`：当前个人设备可用，但接口或授权策略变化时必须明确报错并保留缓存，不能回退到 Cookie 抓取。OpenAI API Platform 的 Admin Key 仍不能替代 ChatGPT/Codex 个人订阅授权。

### 当前标准化映射

| 官方客户端字段 | 统一模型 |
| --- | --- |
| limit bucket ID | `windowId` 或稳定前缀 |
| `usedPercent` | `percentRemainingBp = clamp((100 - usedPercent) * 100)` |
| `windowDurationMins` | `windowKind`/`label` 的输入 |
| `resetsAt` | `resetAt` |
| 达到限额 | `status=rate_limited`、`exceeded=true` |

`usedPercent` 若将来允许小数，Android 统一采用明确的四舍五入规则转换为 basis points，并由契约测试锁定。

## 2. Kimi Coding Plan

### 已确认

审计的官方仓库提交：`cbc15c076d17f70fec9f89c90c0502e68657f505`。

官方 Kimi CLI 实现显示：

- Kimi Code API base 为 Coding Plan 体系；用量请求为 base URL 下的 `GET /usages`；
- 使用 `Authorization: Bearer <access token>`；当前 Android 产品让用户直接输入自己的 Kimi Code Token；
- 响应包含顶层 `usage` 摘要以及可变数量的 `limits`；
- 窗口可能提供 `limit`、`used`、`remaining`、窗口描述以及绝对/相对重置时间；
- CLI 的 `/usage` 命令展示该数据。

### 兼容性边界

适配采用官方开源客户端的 `/usages` 协议，按 `IMPLEMENTED_WITH_COMPAT_RISK` 跟踪接口兼容性。

- 不与 Kimi Open Platform 按量计费混用；
- 容忍顶层摘要和 `limits[]` 字段的兼容变化；
- 保存脱敏契约样例并在解析失败时保留上一份成功快照；
- Token 仅保存在 Android Keystore 保护的本地存储中；
- 当前只支持 5 小时与 7 天窗口。Token 接口无法可靠返回网页会员中心月额度，因此不请求网页、不合成月窗口；
- 套餐识别兼容 `user.membership.level`，沿用 Andante、Moderato、Allegretto 和 Allegro 的名称映射。字段缺失时保留现有套餐识别和回退。
- 当窗口缺少 `used` 且返回了有效的 `limit` 和 `remaining` 时，按 `limit - remaining` 推算已用额度。总额度大于零时可据此计算剩余比例。 [Kimi CLI 用量解析](https://github.com/MoonshotAI/kimi-cli/blob/main/src/kimi_cli/ui/shell/usage.py)

## 3. OpenCode Go

### 新控制台（2026-10-13）

Android 0.11.5 增加 OpenCode 官方设备码登录，向 `/console/auth/device/code` 提交 `supports_org_scope=true`，授权时选择拥有 Go / Go Plus 订阅的工作区。额度读取：

```http
GET https://opencode.ai/console/api/go/status
Authorization: Bearer <Console access token>
x-org-id: <selected workspace>
```

新响应位于 `access.meters.fiveHour/week/month`，`usedMicroCents` 与 `limitMicroCents` 是字符串形式的微分金额。Android 按返回的分母计算已用百分比并转为剩余 basis points；不硬编码普通 Go 或 Go Plus 的额度。空闲 5 小时窗口支持 `resetsAt=null`，不存在的窗口不补造，超额使用时剩余归零。顶层 `null` 或 `access=null` 是没有可用订阅访问权，不能当成额度全满。

统一窗口 ID 仍为 `rolling_5h`、`weekly`、`monthly`，因此无需修改 ESP32 接收端或 BLE Schema v1。设备码、OAuth Token 和工作区认证 Header 只在手机使用；ESP32 仅收到归一化额度。

新控制台 HTTP 401/403 提示重新登录，旧 Token HTTP 401 提示改用官方登录；旧接口 HTTP 403 仍表示未订阅。网络、5xx、429 和解析失败保留缓存。原 Token 配置在升级时保留名称、模式、启用状态、授权状态和缓存，用户成功完成官方登录后再切换模式。

依据：[官方 Console API 文档](https://opencode.ai/v2/docs/console/api/) 的设备码、工作区绑定和单次使用 refresh token；[官方 Go / Go Plus 文档](https://opencode.ai/v2/docs/console/go/)；[官方控制台](https://opencode.ai/console/) 当前发布的 API/schema。新数据样例见 `provider-contracts/opencode-go-console-shape.json`。登录入口已返回符合文档的设备码结构；真实账号完成授权后的额度需在手机复核。

### 旧接口（保留兼容）

审计的官方仓库提交：`10765ff2a9da8c3b88e4de873aa383a49c318912`。

官方服务路由实现了：

```http
GET https://opencode.ai/zen/go/v1/usage
Authorization: Bearer <OpenCode Go Token>
```

成功响应形态：

```json
{
  "usage": {
    "rolling": {"status":"ok","percent":35,"resetsAt":"..."},
    "weekly": {"status":"ok","percent":40,"resetsAt":"..."},
    "monthly": {"status":"ok","percent":20,"resetsAt":"..."}
  }
}
```

其中 `percent` 是**已用百分比**，不是剩余百分比。标准化时使用：

```text
percentRemainingBp = clamp(round((100 - percent) * 100), 0, 10000)
```

三个窗口固定映射为 `rolling_5h`、`weekly`、`monthly`。运行时以服务返回的百分比和重置时间为准；文档中的 `$12/$30/$60` 限额只可用作展示说明或假数据，不能作为真实用量计算的硬编码输入。

错误分类：

- HTTP 401 → `auth_required`；
- HTTP 403 `EntitlementError` → 未订阅 OpenCode Go；
- `rate-limited` → 对应窗口 `rate_limited`；
- 网络/5xx/解析错误 → 保留上次数据并标记 `stale`/`error`。

## 4. Grok SuperGrok / Grok Build

使用公开的 Grok CLI 设备码 OAuth，不复制 grok.com Cookie。额度查询走 CLI-proxy 的 `user`/`billing`，套餐名优先 `subscription_tier_display`。只映射服务返回的窗口，不补造 2 小时/24 小时/月限额，也不查询 xAI Management API 预付费余额。

Unified Billing 的 `onDemandUsed` / `onDemandCap` 分别表示按需消费金额和消费上限，单位为美分。它们与订阅内额度及预付费余额分别映射。 [Grok Build 官方账单响应结构](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-shell/src/extensions/billing.rs)

HTTP `402` 对应计费或订阅权益提示，HTTP `426` 对应客户端版本要求。

## 5. Ollama Cloud

余额查询升级为官方 `GET https://ollama.com/api/balance`，使用 Ollama API Key 进行 Bearer 认证。套餐内额度读取 `included.balance_usd`、`included.allowance_usd` 和周期结束时间 `included.period.until`。旧套餐按实际返回的 `included.session` / `included.weekly` 读取剩余百分比及重置时间。购买的额度以 `purchased.balance_usd` 单独显示。 [Ollama 官方余额接口](https://docs.ollama.com/api/balance)

套餐名优先从 `/api/me` 获取，缺失时回退为 Pro。API Key 保存在 Android Keystore 保护的本地存储中。

## 6. DeepSeek 官方 API 余额

```http
GET https://api.deepseek.com/user/balance
Authorization: Bearer <API_KEY>
```

每种货币的 `total_balance` 四舍五入成分（`unit=cents`），`windowKind=prepaid`。没有总额度时不编造百分比。`is_available=false` 或余额为 0 视为耗尽。不读取 DeepSeek Chat 会员额度。

## 7. 安全门禁

所有真实 Provider 必须共同满足：

- 凭据不通过 BLE，不进入 ESP32；
- Android 日志不打印 Cookie、Token、API Key 或完整 Authorization Header；
- 支持撤销登录/删除 Key，并同步删除缓存中的敏感材料；
- 供应商接口变化时停止该 Provider 自动刷新，不能回退到 HTML 抓取；
- 单个 Provider 失败不阻止其他 Provider 进入同一快照。

## 8. 官方依据

- [OpenAI Codex 官方仓库](https://github.com/openai/codex)
- [OpenAI Organization Usage API（仅用于说明它与个人订阅不同）](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage)
- [Kimi Code FAQ](https://www.kimi.com/code/docs/en/kimi-code/faq.html)
- [Kimi CLI `/usage` 文档](https://github.com/MoonshotAI/kimi-cli/blob/main/docs/en/reference/slash-commands.md)
- [Kimi CLI 用量实现](https://github.com/MoonshotAI/kimi-cli/blob/main/src/kimi_cli/ui/shell/usage.py)
- [OpenCode Go 文档](https://dev.opencode.ai/docs/go/)
- [OpenCode Go 用量路由实现](https://github.com/anomalyco/opencode/blob/dev/packages/console/app/src/routes/zen/go/v1/usage.ts)
