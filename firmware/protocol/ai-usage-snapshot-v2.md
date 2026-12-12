# AI Usage 通用显示快照 v2

本版将精确金额、余额、积分、无限额度、消费上限和多额度池统一为手机生成的显示数据。供应商登录、请求、套餐识别和可用性判断继续由 Android Adapter 负责；ESP32 不包含供应商额度规则，只保存和渲染统一快照。

## 版本与能力协商

BLE 帧协议仍为 v1，JSON Schema 支持 v1/v2。新固件在 Device Info 上报 `schemaMin=1`、`schemaMax=2`、`maxSubscriptions=16`、`maxWindows=8`、`maxSnapshotBytes=16384`、`textCharset=ascii`、`maxDisplayTextBytes=64`。Android 选择双方共同支持的最高 Schema；旧固件接收 v1，新固件继续接收旧 App 的 v1。

BEGIN 的 Schema 必须与 JSON `schemaVersion` 相同，不一致时拒绝提交并保留旧快照。传输仍使用串行写入、CRC、临时缓冲及 SPIFFS/NVS 双槽原子保存。已有配对、Wi-Fi 配置和旧 v1 缓存沿用原位置。

## 通用窗口

v1 的字段继续有效。v2 增加如下可选字段：

| 字段 | 语义与边界 |
| --- | --- |
| `poolId` | 稳定额度池标识，最多 40 字节；相同比例或重置时间不表示共享池 |
| `isBlocking` | 当前窗口是否参与服务可用性判断，默认 true；固件不重新汇总业务状态 |
| `isUnlimited` | 无限额度标志，默认 false，不以巨大数字模拟 |
| `display.valueText` | 手机生成的显示文字，最多 64 字节，例如 `0.0001 CNY`、`1250 credits`、`Unlimited`、`Setting: 25` |
| `display.kind` | 最多 24 字节；目前为 percent/amount/count/status/text，未知值照常显示 valueText |
| `display.role` | 最多 24 字节；目前为 quota/model_quota/balance/spending_cap/info，未知角色保留文本 |
| `display.amount` | 最多 64 字节的非负十进制字符串，独立保留精度，禁止 JSON 浮点金额 |
| `display.currency` | 明确返回的三位大写币种；必须同时提供 amount，币种未知时省略 |
| `display.statusText` | 手机生成的行状态文字，最多 24 字节，例如 Available/Empty/Info |
| `display.tone` | 手机生成的提示级别，最多 24 字节；success/warning/danger/neutral，未知值使用中性色 |

`display` 出现时必须含非空 `valueText`。窗口可以只含显示数据或无限额度，不再要求制造 `remaining=0`。金额或状态不画进度条；仅明确的百分比窗口显示进度，保留百分比小数。显示文字使用当前字体支持的 ASCII；完整原文留在手机。文本过长时提示到手机查看，禁止截断金额后冒充完整值。

整体 `subscription.status` 是手机给出的服务状态，`message` 给出手机生成的解释。例如套餐内额度耗尽且额外余额可用时，整体仍可用，套餐窗口单独显示受限；部分模型受限时保留其他模型可用状态。零余额钱包和余额明细由手机生成 Empty/Info 及中性色，消费上限与可用余额分别显示。

v2 允许忽略根对象、订阅、窗口和 display 中未知的可选键，避免新增显示信息要求固件同步升级。已知字段仍执行类型、长度、数值、数量校验；重复键、超过 8 层的 JSON、超过 4096 个节点或超过 16 KiB 的报文仍拒绝。现有五种整体状态保留稳定含义，新增供应商状态通过文字说明表达。v1 保持原字段白名单。

## 时间与缓存

手机每次成功查询保留 `lastUpdatedAt`，生成传输快照时写入 `generatedAt`。v2 内容指纹包含成功查询时间，额度数值不变也能同步新的数据时间；传输 ID 和快照生成时间仍不参与内容去重。

固件仅在收到并提交实时手机快照后，以 generatedAt 建立单调时钟锚点。亮屏时按经过的时间更新查询年龄与重置倒计时，Light Sleep 唤醒后按累计时间重新计算。超过重置时间显示 `Reset due - refresh phone`，不修改额度数值或推断恢复满额。

冷启动恢复 Flash 缓存时没有可信的当前时间，显示 `Saved data - sync phone for time`，待手机同步后建立新锚点；禁止把上一次 generatedAt 当成本次启动时间。查询失败继续显示上次成功数据和其真实年龄，蓝牙刚收到缓存不等于供应商刚查询成功。

## 共享回归与无设备验证

权威结构见 [v2 JSON Schema](./ai-usage-snapshot-v2.schema.json)。修改可读 source，再运行生成器，禁止手工修改 wire/vector：

```bash
python3 protocol/tools/generate_v2_test_vectors.py \
  --android-resources ../ai-sub-provider-android/app/src/test/resources/homehub
cmake -S home_hub/tests/usage_snapshot -B /tmp/home-hub-v2-host-test \
  -DCJSON_DIR="$IDF_PATH/components/json/cJSON"
cmake --build /tmp/home-hub-v2-host-test -j 2
ctest --test-dir /tmp/home-hub-v2-host-test --output-on-failure
```

C 测试使用固件真实解析器和格式化函数，在 ASan/UBSan 下验证 v1/v2、未知显示类型、非法字段、精确余额、独立模型池、无限额度、头体版本不一致、小 MTU 和休眠后的时间计算。Android 使用同一生成 fixture 核对字节、CRC 和关键帧，并验证 v1 回退与容量裁剪。硬件配对、屏幕排版及真实休眠唤醒仍需连接设备验收。

后续供应商变化优先在 Android 映射为现有文本、数值、进度和提示级别。新增交互控件或超出现有显示能力的图形才需要固件扩展。


## Phone-directed overview and detail (hub-v2-debug2)

Optional `display.overview` marks the windows to show in the overview (firmware
caps it at two). Android ranks critical blocking quotas, balances and regular
quotas before supplementary information. If no window has this field, older
snapshots display their first two windows. A card opens the complete on-device
list; its `+N more` counts both detail-only and omitted windows.

Optional `display.groupTitle` is an ASCII heading of at most 48 bytes. Android
keeps equal quota pools together and supplies headings for balances, spending
limits and supplementary information. Firmware uses the supplied title without
interpreting provider-specific model names or pool identities. Unknown titles
work without a firmware update. A snapshot without headings falls back to
`Quotas`.

Optional subscription `omittedWindows` is an integer 0..65535. It counts windows
kept on the phone because of the window/byte limits, including windows dropped
while enforcing the total snapshot size. Detail shows an explicit see-phone
hint. The phone's full cache is never trimmed. These fields are absent in v1.

Account selection uses the copied `(providerId, accountId)` pair. Snapshot
reordering and renaming preserve the selected account and scroll position. A
removed/disabled account shows an unavailable message instead of selecting a
different account implicitly.
