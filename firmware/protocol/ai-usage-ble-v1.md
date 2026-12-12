# Home Hub AI Usage BLE Protocol v1

本文件保留 Schema v1 基线。BLE 帧协议继续使用 v1；`hub-v2-debug1` 同时支持 Schema v1/v2，新增通用显示字段、协商及时间规则见 [通用显示快照 v2](./ai-usage-snapshot-v2.md)。JSON 版本由 BEGIN 和正文共同声明，帧头协议版本不变。

状态：`FROZEN FOR IMPLEMENTATION`

冻结日期：2026-08-30

本协议只负责把 Android 已经标准化的 AI 用量快照可靠地交给 Home Hub。ESP32 不认识 OpenAI、Kimi 或 OpenCode，也不会接收任何供应商凭据。

## 1. 兼容性与硬限制

- BLE 协议版本：`1`；
- JSON Schema 版本：`1`；
- JSON 编码：UTF-8、无 BOM；
- 最大快照：16,384 字节；
- 最多 16 个订阅，每个订阅最多 8 个额度窗口；
- 多字节整数：无符号、小端序；
- CRC：CRC-32/ISO-HDLC，即 Python `zlib.crc32` 的结果；
- CRC 覆盖范围：Snapshot RX 中所有 CHUNK 按序拼接后的原始 UTF-8 字节；
- Android 必须串行使用 Write With Response；
- 传输空闲超时：10 秒。

快照的权威结构见 [ai-usage-snapshot-v1.schema.json](./ai-usage-snapshot-v1.schema.json)。字符串长度在 JSON Schema 中按字符检查，接收端还必须执行下表的 UTF-8 字节限制：

| 字段 | UTF-8 最大字节数 |
| --- | ---: |
| `providerId` / `accountId` / `windowId` | 40 |
| `name` / `label` | 48 |
| `windowKind` | 24 |
| `unit` | 16 |
| `message` | 96 |

## 2. GATT Service

| 名称 | UUID | 属性 | 权限/方向 |
| --- | --- | --- | --- |
| AI Usage Service | `54a7b000-5f6d-4af2-a761-0a2e6b829100` | Primary Service | — |
| Snapshot RX | `54a7b000-5f6d-4af2-a761-0a2e6b829101` | Write | Android → ESP32，已加密连接 |
| Control | `54a7b000-5f6d-4af2-a761-0a2e6b829102` | Write + Notify | 双向控制，已加密连接 |
| Status | `54a7b000-5f6d-4af2-a761-0a2e6b829103` | Read + Notify | ESP32 → Android，已加密连接 |
| Device Info | `54a7b000-5f6d-4af2-a761-0a2e6b829104` | Read | ESP32 → Android，已加密连接 |

Snapshot RX 不支持 Write Without Response。Android 可以协商更大的 MTU，但编码器必须支持默认 MTU 23：ATT Value 最多 20 字节，扣除 12 字节 CHUNK 头后仍可传 8 字节数据。

## 3. 通用帧头

所有 Snapshot RX 和 Control 帧以前 8 字节开头：

| 偏移 | 大小 | 字段 | 值/含义 |
| ---: | ---: | --- | --- |
| 0 | 1 | magic | 固定 `0xA1` |
| 1 | 1 | protocolVersion | 固定 `0x01` |
| 2 | 1 | opcode | 见下文 |
| 3 | 1 | flags | v1 必须为 `0x00` |
| 4 | 4 | transferId / requestId | Android 传输或 ESP32 刷新请求使用的非零 `uint32` |

未知 magic、版本、opcode、非零 flags 或错误帧长必须拒绝，且不能修改已提交快照。

## 4. Snapshot RX 帧

### 4.1 BEGIN（opcode `0x01`，固定 24 字节）

| 偏移 | 大小 | 字段 |
| ---: | ---: | --- |
| 0 | 8 | 通用帧头 |
| 8 | 4 | `snapshotId` |
| 12 | 4 | `totalLength` |
| 16 | 4 | `crc32` |
| 20 | 2 | `schemaVersion` |
| 22 | 2 | `chunkPayloadSize` |

接收端先检查 `totalLength <= 16384`、`schemaVersion == 1`，然后分配临时缓冲并返回 `RECEIVING`，其中 `nextExpectedSeq=0`。新的 BEGIN 到达时如果已有传输，返回 `BUSY`。相同已提交 `snapshotId`、长度和 CRC 的 BEGIN 可以直接返回 `COMMITTED`，避免重复写 Flash。

### 4.2 CHUNK（opcode `0x02`，最少 12 字节）

| 偏移 | 大小 | 字段 |
| ---: | ---: | --- |
| 0 | 8 | 通用帧头 |
| 8 | 2 | `sequence`，从 0 开始 |
| 10 | 2 | `dataLength` |
| 12 | N | 数据，N 必须等于 `dataLength` |

除最后一包外，`dataLength` 必须等于 BEGIN 的 `chunkPayloadSize`。包必须按序到达：

- `sequence == nextExpectedSeq`：追加数据并使序号加一；
- `sequence < nextExpectedSeq`：视为重传，不重复追加，返回当前 `RECEIVING`；
- `sequence > nextExpectedSeq`：返回 `OUT_OF_ORDER`，`detail=sequence`；
- 累计长度超过 BEGIN 声明值：返回 `LENGTH_MISMATCH` 并丢弃本次传输。

### 4.3 COMMIT（opcode `0x03`，固定 16 字节）

| 偏移 | 大小 | 字段 |
| ---: | ---: | --- |
| 0 | 8 | 通用帧头 |
| 8 | 2 | `chunkCount` |
| 10 | 2 | reserved，必须为 0 |
| 12 | 4 | `crc32`，必须与 BEGIN 相同 |

接收端按顺序执行：

1. 校验 transferId、包数、累计长度和 CRC；
2. 解析 JSON 并执行 Schema v1 以及 UTF-8 字节约束；
3. 校验 JSON `snapshotId` 与 BEGIN 相同；
4. 把原始 JSON 写入 SPIFFS 非活动槽并执行 `flush + fsync + close`；
5. 把活动槽、snapshot ID、长度与 CRC 原子提交到 NVS，然后切换内存只读模型并返回 `COMMITTED`。

任一步失败都继续显示旧活动槽。启动时优先按 NVS 元数据恢复；活动槽损坏时尝试另一槽。JSON 根对象后的非空白数据、非法 UTF-8、重复/未知键或超出字段边界的数据都会返回 `PARSE_ERROR`。

### 4.4 CANCEL（opcode `0x04`，固定 8 字节）

Android 可以取消同一 `transferId` 的未完成传输。ESP32 丢弃临时数据并返回 `READY`。

## 5. Status Characteristic

Status 固定 16 字节，可读取，也会在状态变化时 Notify：

| 偏移 | 大小 | 字段 | 含义 |
| ---: | ---: | --- | --- |
| 0 | 1 | magic | `0xA1` |
| 1 | 1 | protocolVersion | `0x01` |
| 2 | 1 | messageType | 固定 `0x80` |
| 3 | 1 | statusCode | 见下表 |
| 4 | 4 | transferId | 无活动传输时为 0 |
| 8 | 4 | snapshotId | 当前传输或最后提交 ID |
| 12 | 2 | nextExpectedSeq | 不适用时为 `0xffff` |
| 14 | 2 | detail | 出错序号/额外细节；不适用时为 0 |

| Code | 名称 | 含义 |
| ---: | --- | --- |
| `0x00` | `READY` | 可接收新传输 |
| `0x01` | `RECEIVING` | 正在接收，查看 `nextExpectedSeq` |
| `0x02` | `COMMITTED` | 已原子提交；重复提交也返回此码 |
| `0x03` | `BUSY` | 正在扫描、连接其他设备或处理另一传输 |
| `0x04` | `INVALID_PROTOCOL_VERSION` | BLE 帧协议版本不支持 |
| `0x05` | `INVALID_SCHEMA_VERSION` | JSON Schema 版本不支持 |
| `0x06` | `TOO_LARGE` | `totalLength > 16384` |
| `0x07` | `CRC_MISMATCH` | 计算 CRC 与声明不一致 |
| `0x08` | `MISSING_CHUNK` | COMMIT 时包数或总长度不足 |
| `0x09` | `OUT_OF_ORDER` | CHUNK 序号超前 |
| `0x0a` | `PARSE_ERROR` | JSON、字段约束或 snapshotId 校验失败 |
| `0x0b` | `STORAGE_ERROR` | 原子保存失败，旧快照仍有效 |
| `0x0c` | `AUTH_REQUIRED` | 链路未加密、未绑定或应用认证未完成 |
| `0x0d` | `TIMEOUT` | 10 秒内无后续帧，临时数据已丢弃 |
| `0x0e` | `LENGTH_MISMATCH` | 帧长度或累计长度非法 |

错误后 Android 必须先等待状态 Notify；若状态不是 READY，可发送 CANCEL。不得在同一 GATT 连接中并发多个 transferId。

## 6. Control Characteristic

Control 使用同一 8 字节通用帧头：

| opcode | 名称 | 方向 | 行为 |
| ---: | --- | --- | --- |
| `0x10` | `REQUEST_SYNC` | ESP32 Notify → Android | 用户在 Home Hub 点“请求同步”；Android 可刷新后开始 BEGIN |
| `0x11` | `PING` | Android Write → ESP32 | ESP32 立即通过 Status Notify 返回当前状态 |
| `0x12` | `REQUEST_PROVIDER_SYNC` | ESP32 Notify → Android | 用户在 Provider 详情页点击 Logo；Android 只刷新指定 Provider 后提交最新统一快照 |
| `0x13` | `DEVICE_SLEEPING` | ESP32 Notify → Android | ESP32 即将关闭无线并进入锁屏轻睡眠；Android 暂停重连并缓存最新快照 |

`REQUEST_SYNC` 只是一项提示，不保证 Android 后台一定能被系统唤醒。
Android 在连接初始化时必须同时订阅 Status 与 Control Notify。收到有效的
`REQUEST_SYNC` 后，应刷新所有已启用 Provider；无论某一家成功还是失败，都把
最新缓存组合成一次原子快照回传。重复请求可以合并到正在执行的刷新任务中。

`REQUEST_PROVIDER_SYNC` 在 8 字节通用帧头后追加 Provider ID：

| 偏移 | 大小 | 字段 |
| ---: | ---: | --- |
| 8 | 1 | `providerIdLength`，必须为 `1..40` |
| 9 | N | UTF-8 `providerId`，N 必须等于 `providerIdLength` |

Android 收到后只查询该 Provider，其他 Provider 使用 Room 中的最新缓存，然后仍以一份
原子快照回传。未知、已删除或未实现的 Provider 应返回刷新失败，但不得丢弃设备上现有
快照。即使规范化后的额度内容没有变化，也必须使用新的 snapshot ID 回传，以便硬件结束
刷新反馈；后台定时同步仍可按内容指纹省略重复传输。该 opcode 是 v1 的向后兼容扩展；
旧 Android 会忽略它，`REQUEST_SYNC` 行为不变。

`DEVICE_SLEEPING` 使用固定 8 字节通用帧头，其中 `requestId` 是非零事件 ID。ESP32
应在通知发出后为 GATT 留出短暂发送时间，再主动断开连接、停止广播并进入 Light Sleep。
Android 收到该事件后不得把随后的断连显示成异常，也不得持续扫描；手机可以继续刷新
通知栏所选 Provider，但仅缓存统一快照。ESP32 唤醒并重新广播后，Android 通过伴生设备
出现事件恢复连接，并补发一次最新快照。

## 7. Device Info Characteristic

Device Info 是不超过 256 字节的 UTF-8 JSON，v1 示例：

```json
{"device":"Home Hub","protocolMin":1,"protocolMax":1,"schemaMin":1,"schemaMax":1,"maxSnapshotBytes":16384,"maxSubscriptions":16,"maxWindows":8}
```

Android 连接后必须先读 Device Info。能力不兼容时停止发送并向用户显示明确错误。

## 8. 快照 JSON 的确定性编码

CRC 以实际发送字节为准，并不要求接收端重新序列化。仓库测试向量使用以下确定性编码：

```python
json.dumps(value, ensure_ascii=False, separators=(",", ":"), sort_keys=False).encode("utf-8")
```

不追加换行。Android 的 `SnapshotEncoder` 必须产生与测试向量完全相同的字节；ESP32 只校验收到的原始字节。

## 9. 安全要求

- Snapshot RX、Control、Status、Device Info 全部要求加密且已绑定的 BLE 连接；
- ESP32 使用 LE Secure Connections 与持久化 Bond；当前硬件配置为 `Just Works`，不显示配对数字且不具备 MITM 防护；
- 供应商 API Key、OAuth Token、Cookie 永远不进入本协议；
- 面向非受控环境发布前，应在 BLE bonding 外再加入应用层挑战/响应；该认证必须在允许 BEGIN 之前完成；
- 认证失败只能返回 `AUTH_REQUIRED`，日志不得打印凭据或完整快照。

## 10. 共享测试向量

运行：

```bash
python3 protocol/tools/generate_test_vectors.py
```

生成内容存放于 `protocol/fixtures/` 和 `protocol/test-vectors/`。Kotlin 与 ESP32 测试必须共同断言 payload 长度、CRC、帧十六进制和期望状态码。


### Optional refresh feedback (capability `refreshFeedbackVersion: 1`)

This extension keeps BLE transport version 1 and works with snapshot schemas 1
and 2. Android sends it only when Device Info advertises version 1. Old apps
continue to work; old firmware never receives the extension.

After a device-originated `REQUEST_SYNC` or `REQUEST_PROVIDER_SYNC`, the phone
may write a 9-byte Control frame: `A1 01 14 00`, the original request ID as
uint32 little endian, and one phase byte:

| Phase | Meaning |
|---|---|
| 1 | Waiting for phone/sync queue |
| 2 | Querying providers |
| 3 | Transferring/saving snapshot |
| 4 | Provider refresh succeeded and snapshot committed |
| 5 | Sign in/update credentials on phone; cache may have been delivered |
| 6 | Partial provider refresh; check phone |
| 7 | Query or transfer failed; last committed data retained |

For example, querying request `0x10203040` is `a10114004030201002`.
Query heartbeats repeat phase 2 every 15 seconds. Incoming snapshot chunks also
keep transfer feedback alive. After 45 seconds without progress the device
allows a retry. Only matching, active request IDs can advance state; delayed
replies, backward phases and replies after a terminal result/timeout are ignored.
Disconnect immediately shows phone offline. Device UI debounces refresh taps
while a request is active, and feedback survives snapshot/page rebuilds.

A COMMITTED transport response alone does not prove fresh upstream data. Android
sends terminal phase 4..7 only after commit and derives it from provider refresh
results. Older apps without feedback show `Snapshot saved - check quota status`
after receipt. Snapshot and Control writes use one shared GATT queue to avoid
concurrent operations, including the case where COMMITTED arrives before the
last write callback. Transfer failures disconnect to cancel staging atomically.
The Android commit wait covers the existing 120-second maximum transport timeout.
