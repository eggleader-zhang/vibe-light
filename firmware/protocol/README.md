# AI Usage 协议工作区

这里保存阶段 0 的冻结协议、Provider 可行性审计、无密钥契约样例和共享测试向量。

## 文件导航

- [ai-usage-ble-v1.md](./ai-usage-ble-v1.md)：BLE GATT、帧格式、状态码、超时和安全约束；
- [ai-usage-snapshot-v1.schema.json](./ai-usage-snapshot-v1.schema.json)：ESP32 接收的通用多窗口快照 Schema；
- [ai-usage-snapshot-v2.md](./ai-usage-snapshot-v2.md)：通用显示层、精确金额、额度池、状态和实时时间；兼容 v1；
- [providers-capability-matrix.md](./providers-capability-matrix.md)：ChatGPT/Codex、Kimi Coding Plan、OpenCode Go 的能力结论；
- `provider-contracts/`：根据官方客户端/服务代码制作的无密钥合成响应结构；
- `fixtures/valid-three-providers.source.json`：便于阅读和修改的三 Provider 标准化假数据；
- `fixtures/*.wire.json`：不含换行、用于计算 CRC 和发送的确定性 UTF-8 字节；
- `test-vectors/v1-transfer-vectors.json`：Kotlin 与 ESP32 共用的 BEGIN/CHUNK/COMMIT 十六进制帧；
- `tools/generate_test_vectors.py`：只使用 Python 标准库的生成与硬限制检查器。

## 重新生成

从仓库根目录运行：

```bash
python3 protocol/tools/generate_test_vectors.py
```

当前固定结果：

```text
payload length: 2187 bytes
payload CRC32:  0x0be7d64b
chunk size 64: 35 chunks
chunk size 8:  274 chunks (BLE MTU 23)
```

修改可读 source fixture、Schema 或帧编码后，必须重新生成并让 Android/C 两端测试同时通过。不得手工编辑 `*.wire.json` 或 `v1-transfer-vectors.json`。

## 当前实现状态

已经完成：

- 首发产品口径与 Provider ID；
- 三家官方资料/官方客户端代码的能力审计；
- JSON Schema v1 与 BLE Protocol v1；
- 正常、小 MTU、CRC 错误、缺包、未知 Schema 和超长测试向量；
- Kotlin `SnapshotEncoder` 与共享字节/CRC/关键帧测试；
- ESP32 C 状态机主机测试，并在 ASan/UBSan 下覆盖 0～23 字节截断帧；
- Android 真机到 ESP32 的加密 BLE `COMMITTED` 与断线重连验证；
- ESP32 严格 JSON 结尾、UTF-8、字段白名单及 SPIFFS 双槽恢复。

OpenCode 新控制台（2026-10-13）由 Android 端完成工作区绑定的官方设备码登录，并把 `access.meters.fiveHour/week/month` 转成现有三个窗口；Go / Go Plus 的新结构保存在 `provider-contracts/opencode-go-console-shape.json`，旧 Token 响应样例仍保留。Schema v1、ESP32 固件和冻结的共享传输向量无需调整。

后续协议加固：

- Kimi/OpenCode 真实账号的脱敏契约测试；
- 在现有 BLE Bond/加密之上增加应用层挑战认证；
- Schema v2 通过通用显示数据支持金额、无限额度和状态项；供应商适配继续优先更新 Android，不为品牌特例修改固件。
