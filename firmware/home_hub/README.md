# Home Hub

`Home Hub` 是 ESP32-S3-Touch-AMOLED-2.16 上的第一个家庭项目。它使用 ESP-IDF 5.5.2、Waveshare BSP 和 LVGL 9，目标是逐步发展成一个用 App 管理家庭功能的小型触摸终端。

## 当前界面

`hub-v2-debug1` 增加 Schema v2 通用显示：Android 生成额度名称、精确金额/币种、状态文字和提示颜色，ESP32 兼容 v1 并按通用显示数据渲染。余额、积分、无限额度和消费上限分别显示，金额或状态不制造进度条；详情展示服务整体可用性说明。更新时间及重置倒计时按实时手机快照和单调经过时间推进，冷启动缓存等待手机校时。协议、边界和无设备回归见 [通用显示快照 v2](../protocol/ai-usage-snapshot-v2.md)。屏幕效果、BLE 真机同步和休眠唤醒待连接设备验收。

主屏采用类似 iOS 的 App 启动器结构：

```text
EGGLEADER
├── AI Usage
│   ├── Overview
│   └── Subscription details (from phone)
├── Settings
│   ├── Wi-Fi
│   ├── Bluetooth LE
│   ├── Display & Lock
│   └── About This Device
└── Buttons
    └── 三个实体按键的实时状态
```

已经实现的功能：

- 触摸式 App 主菜单和页面切换动画。
- 顶部状态栏显示 Wi-Fi 与 BLE 状态。
- 扫描附近的 2.4 GHz Wi-Fi，显示 SSID、信道、RSSI 和加密状态。
- 通过屏幕键盘输入 Wi-Fi 密码并发起连接；ESP-IDF 将配置保存在 NVS 中。
- 扫描附近的 BLE 设备，显示名称、MAC 地址和 RSSI，并可发起通用 BLE 连接。
- About 页面显示芯片版本、CPU、Flash、PSRAM、显示规格、ESP-IDF 版本及 Wi-Fi/BLE MAC。
- Button Lab 实时显示左、中、右三个实体按键。
- 亮屏时短按最左键（GPIO0）降低亮度 10%，短按最右键（GPIO18）增加亮度 10%；范围 10%～100%，调整后保存，并同步设置页和下拉菜单的数值、滑杆。一次按下只调整一次，到达上下限后不重复保存。
- AI Usage 概览和沉浸式详情页支持一个订阅显示多个独立额度窗口。
- 六家供应商使用独立的官方徽标。详情页点击顶部 Provider Logo 只刷新当前 Provider，不再显示冗余的 `Up to date` / `Updated now`。
- 主页使用 `EGGLEADER` 标题，仅保留 `AI Usage`、`Settings`、`Buttons` 三个入口和 iPhone 风格 Home Indicator；设备与本机信息统一从 Settings 进入，子页面点击底部白条可返回主页。
- 设置页可调 AMOLED 亮度，并把 30 秒、1/5/10 分钟或永不熄屏的选择保存在 NVS。
- 接通 USB-C 外部电源时，普通页面和亮着的锁屏页均暂停自动熄屏，电池充满或未装电池也适用。拔掉电源后重新开始原有超时计时；中键主动锁屏和长按关机仍然有效。
- 顶部状态栏显示 AXP2101 实时电量与充电状态；从顶部下拉或点击状态栏可查看电池电压/USB-C 状态并快速调节亮度。
- QMI8658 重力感应自动旋转支持四个方向；`Settings → Display & Lock` 和顶部下拉菜单都有同步的 `Auto-rotate` 开关。
- 运行时短按中键（不足 1 秒），松开后锁屏并进入 Light Sleep；三个实体按键都可唤醒锁屏页，唤醒按键不会再触发锁屏，点击屏幕后进入主页。
- 中键持续按住时保持亮屏，满 6 秒关闭主电源；长按途中松开取消操作，不补触发锁屏。按住期间暂停自动熄屏。关机后按住中键 1 秒开机。固件显式配置并回读验证 AXP2101 的长按关机模式及时间，硬件计时在休眠时也有效。

## 锁屏低功耗

自动熄屏以 AXP2101 的 USB 输入有效状态为准，而不是充电中的状态；每秒在超时判断前读取电源信息。界面上的 `Turn off on battery after` 只配置电池供电时的超时，不修改或覆盖用户保存的选择。

锁屏现在不只是把亮度设为零。固件会先通过 BLE 发出 `DEVICE_SLEEPING`，随后停止 Wi-Fi、断开 BLE 并停止广播，暂停 LVGL 刷新、关闭 AMOLED 面板，最后进入 ESP32-S3 Light Sleep。锁屏期间不会刷新页面、扫描网络或处理 AI Usage 同步，Android 端的新额度先保存在手机本地。

GPIO0 左键、GPIO16 中键和 GPIO18 右键都是 Light Sleep 唤醒源。唤醒后固件依次恢复面板、LVGL、Wi-Fi 和 BLE 广播；Android 发现设备重新出现后自动连接并发送缓存的最新快照。当前不使用触摸中断作为睡眠唤醒源，因为这块板的触摸驱动没有可靠的释放沿，容易造成刚睡下就误唤醒；请先按任一实体键，再触摸锁屏页解锁。

这是保留 RAM 和当前 UI 状态的轻睡眠方案，不是最低功耗的 Deep Sleep。实际续航还会受到电池容量、AXP2101 静态功耗和唤醒频率影响，建议用满电设备做一轮 8～12 小时锁屏实测。

电源与熄屏计时的主机回归：

```bash
cc -std=c11 -Wall -Wextra -Werror -I home_hub/main \
  home_hub/main/screen_idle.c home_hub/tests/screen_idle_host_test.c \
  -o /tmp/home-hub-screen-idle-test
/tmp/home-hub-screen-idle-test
```

## 自动旋转

首次使用默认开启 `Auto-rotate`。立起设备后，界面可随重力方向切换到四个朝向，触摸位置同步变换。关闭开关会锁定当前方向；开关状态和锁定方向一起保存，重启后恢复。自动转屏本身不写入 Flash。

设置页与下拉菜单操作同一个设置，切换后立即同步；保存失败会恢复开关原状态并显示可重试提示。设备平放、处于对角线附近、剧烈晃动、手指按住/滚动或页面切换期间保持当前方向。新方向需要持续稳定约半秒，避免画面来回跳转。

传感器使用板载共享 I2C（SCL GPIO14、SDA GPIO15），探测地址 `0x6B`/`0x6A` 并核对芯片 ID `0x05`。仅启用 ±2g、31.25 Hz 的加速度计；不启用陀螺仪或运动唤醒。关闭自动旋转和进入 Light Sleep 时停止加速度采样，唤醒后按保存的开关状态恢复。传感器读取异常时保持当前显示方向。

屏幕保持 BSP 初始化时的 CO5300 `MADCTL=0xA0`。此前按 BSP 枚举修改轴交换位的方案在实机横向模式出现方向错误；[官方示例附带的 CO5300 驱动](https://github.com/waveshareteam/ESP32-S3-Touch-AMOLED-2.16/blob/main/examples/arduino/libraries/GFX_Library_for_Arduino/src/display/Arduino_CO5300.cpp)也注明控制器不支持该旋转方式。现在用 `lv_display_rotate_area()` 和 `lv_draw_sw_rotate()` 旋转每次局部刷新，触摸使用 LVGL 的对应逆变换。正向显示直接传递像素，其余方向复用两个 PSRAM 小缓冲区（当前共约 23 KiB），与 LVGL 的双缓冲对应，确保 SPI 传输完成前数据不被覆盖。无需修改托管组件或增加整屏缓冲区。

安装方向依据[官方板载资源图](https://docs.waveshare.net/assets/images/ESP32-S3-Touch-AMOLED-2.16-details-intro-37e2fc2230fbf000705ffe5579f04f95.webp)的 QMI8658 轴向丝印：屏幕面朝向使用者、USB-C 在下方时，传感器 +X 向右、+Y 向上。送入方向判定前将 Y 取反，转换到界面的向右/向下坐标系。

方向判定回归测试：

```bash
cc -std=c11 -Wall -Wextra -Werror -fsanitize=address,undefined \
  -Ihome_hub/main home_hub/main/orientation_filter.c \
  home_hub/tests/orientation_filter_host_test.c \
  -o /tmp/orientation_filter_host_test
/tmp/orientation_filter_host_test
```

横向旋转回归使用项目实际版本的 LVGL，逐像素验证四方向局部刷新、触摸逆变换、RGB565 字节顺序、缓冲区边界，以及设备旋转后画面保持正向：

```bash
cmake -S home_hub/tests/screen_rotation -B /tmp/home-hub-screen-rotation-test
cmake --build /tmp/home-hub-screen-rotation-test -j 8
ctest --test-dir /tmp/home-hub-screen-rotation-test --output-on-failure
```

实机验收时依次检查：四个朝向的文字与触摸、两个入口的开关联动、关闭后转动仍保持方向、重启恢复锁定方向、按键休眠/唤醒后继续自动旋转。

### 同步期间的界面响应

BLE 写回调只将最多 256 字节的帧复制到有界队列；独立 `usage_rx` 任务按顺序处理协议、JSON 校验、Flash 保存和缓存替换。界面刷新状态与 GATT 状态读取使用短锁下的副本，不再等待保存操作；协议超时也由接收任务检查，不占用 FreeRTOS 公共定时器任务。队列满时返回 ATT 资源不足，保持现有 Status 确认协议，只有持久化成功才报告 `COMMITTED`。

连接用内部代数隔离：断线后丢弃旧连接排队的帧，即使蓝牙连接句柄被复用也不接着处理旧分包。已经开始的原子提交允许完成，但不会将旧连接的结果推给新连接。

额度传输缓冲、JSON 节点和运行时模型统一分配到 PSRAM，启动时一次性配置 cJSON 分配器；不会在解析过程中切换全局分配器，也不会在 PSRAM 耗尽时退回内部内存。内部专用内存预留提高到 64 KiB，供蓝牙唤醒定时器、文件锁及屏幕 DMA 使用。实机已复现“ESP 手动刷新后转屏”的两种重启栈：射频恢复时创建定时器失败，以及保存快照时无法创建文件锁；它们均指向内部内存分配压力。该修正保留蓝牙省电功能，验收需同时执行手机同步、ESP 手动刷新和转屏。

默认开启 LVGL warning/error 串口日志，保留错误和断言的位置。BLE 并发回归、真实手机同步诊断和真机自动循环见 [硬件诊断](tests/hardware/README.md)。`CONFIG_HOME_HUB_UI_DIAGNOSTICS` 和 `CONFIG_HOME_HUB_UI_STRESS_TEST` 默认为关闭，正常固件不会自动操作界面。单纯转屏压力测试未复现永久卡死，故保留原有绘制线程配置；不能仅凭该测试宣称卡死已根治。

## AI Usage 界面

主屏的 `AI Usage` App 使用 Android Companion App 提交的统一快照，不会直接访问任何 AI 服务，也不会接收账号凭据：

- **ChatGPT/Codex** 按服务实际返回的时长显示窗口。主额度缺少可用窗口时，回退到 `additional_rate_limits`。
- **Kimi Coding Plan** 兼容 `user.membership.level` 套餐字段。缺少 `used` 时，可由 `limit - remaining` 推算已用额度。
- OpenCode Go：5 小时、每周、每月窗口，并演示限额耗尽/超额状态；
- **Grok** 兼容 Unified Billing 的 `onDemandUsed` 和 `onDemandCap`，并区分 HTTP `402` 的计费或权益提示与 HTTP `426` 的客户端版本提示。
- **Ollama Cloud** 的余额查询升级为官方 `GET https://ollama.com/api/balance`，分别显示套餐内额度和购买的余额。 [Ollama 余额接口](https://docs.ollama.com/api/balance)
- 概览和详情停留期间均保持常亮，状态栏居中显示绿色 `ALWAYS ON`。离开 AI Usage 后恢复电池超时计时。实体中键短按松开可锁屏熄屏，长按 6 秒仍由硬件关机。
- 概览在紧凑顶栏下并排显示最多两个指标。详情顶部固定显示返回键、定向刷新徽标和更新时间，刷新时在同一位置显示状态；下面的额度列表可自由滚动。
- ESP32 对 v1/v2 快照稳定排序：5 小时、其他短周期、周、月、重置卡、充值额度、其他。概览优先显示手机标记的指标，再从排序后的窗口补齐；按量付费优先显示余额。
- 尚未收到手机快照时显示空状态和 Android 同步提示；
- 收到新快照后，概览和详情页会在 1 秒内自动刷新；
- 概览顶部的 `Refresh` 是触摸按钮：手机已连接时通过 Control Notify 请求 Android 重新查询已启用 Provider，并自动提交新快照；它不占用三个实体按键；
- 详情页顶部的 Provider Logo 是定向刷新按钮：发送 `REQUEST_PROVIDER_SYNC`，Android 只查询当前 Provider，再把其他 Provider 的缓存组合成统一快照提交；
- 手动刷新即使额度无变化也会收到新的 snapshot ID 并结束 `Refreshing`；若手机没有回传，45 秒后界面自动显示可重试状态，不会永久卡住；
- 概览与详情列表都可垂直滚动，所有关键内容保持在左右 32 px 安全区内。

### 供应商徽标

六家供应商各有官方原始配色的徽标，分别用于概览卡片和专注详情。

- ChatGPT/Codex、Kimi Coding Plan、OpenCode Go、Grok、Ollama Cloud、DeepSeek API；
- 资源是 `main/assets/brand_icons.c` 中的 LVGL 9 `ARGB8888` 常驻图片，直接放在 Flash，不使用运行时解码器、文件系统或每帧堆分配；
- 概览和详情均直接显示 38×38 px 的徽标原图，详情刷新按钮为 44×44 px；
- 未匹配到的 Provider 继续使用中性的 sparkle 图标，因此新增订阅不会显示空白或错误品牌；
- 原始素材保留在 `tools/brand-sources/`，来源见其中的 `SOURCES.md`；重新生成只需运行 `tools/generate_brand_icons.js`（依赖仅用于生成阶段，不进入固件）；
- 主机测试 `home_hub/tests/brand_icons/` 用项目实际版本的 LVGL 渲染每个徽标，校验描述符、尺寸、圆角透明、以及官方配色的通道结构，防止 B/R 顺序被改坏。

冻结协议、运行时模型与 UI 使用同样的通用“订阅 + 多窗口”结构。ESP32 根据周期和余额识别按量付费，也兼容 `deepseek.api` 及其子 ID。编译期 demo 仍保留为开发测试数据，但正常界面只读取已持久化的手机快照。

## AI Usage 阶段 2

固件现在同时是 BLE Peripheral/GATT Server，并广播名为 `Home Hub` 的 AI Usage Service：

- `Snapshot RX` 接收 BEGIN/CHUNK/COMMIT/CANCEL 帧，只允许加密连接写入；
- `Status` 支持 Read + Notify，返回 READY、RECEIVING、COMMITTED 以及 CRC、乱序、超时等错误；
- `Control` 支持 Android PING，也支持 ESP32 的 `REQUEST_SYNC` Notify；Android 收到屏幕刷新请求后重新拉取额度并自动同步；
- 最大快照 16 KiB，使用共享 CRC32 测试向量；
- JSON 提交前执行 Schema v1、字段白名单、数量、标识符、严格结尾和 UTF-8 合法性/字节限制检查；
- 有效快照写入两个 SPIFFS 槽位中的非活动槽，`flush + fsync + close` 后再提交 NVS 活动槽元数据；任一步失败都继续保留旧槽；
- 提交成功后把 JSON 解码成线程安全的只读运行时模型；UI 构建页面期间持有存储锁，BLE 不能释放正在显示的字符串；
- 启动时按 NVS 元数据恢复已提交槽；活动槽损坏时回退另一槽，重复的 snapshotId + 长度 + CRC 不重复写 Flash；
- 默认保持手机可发现广播；用户主动扫描其他 BLE 设备时暂停广播，扫描结束后自动恢复。

当前安全基线是 LE Secure Connections 的加密绑定，使用 `Just Works`（无 MITM）的首次配对。屏幕显示数字确认和应用层挑战/响应仍属于发布前安全加固，不能把当前版本当作最终生产安全方案。

## 硬件能力边界

- ESP32-S3 同时支持 Wi-Fi 和 BLE，并由 ESP-IDF 的共存模块协调共享 2.4 GHz 射频。
- Wi-Fi 只支持 2.4 GHz，不支持 5 GHz。
- 蓝牙只支持 BLE，不支持 Bluetooth Classic/BR/EDR。因此经典蓝牙音频、串口 SPP 等功能不可用。
- 当前 BLE 页面实现的是底层通用连接。读取传感器、控制灯具等功能仍需要为具体设备实现相应的 GATT Service/Characteristic 协议。
- 当前触摸驱动提供单点指针事件；多指手势尚未启用。

## 触摸与界面安全区

实机外壳会遮挡屏幕四角，因此界面不把重要内容贴在 480×480 画布边缘。当前布局采用以下约束：

- 左右主要内容保留 32 px 安全边距，可用内容宽度为 416 px；
- 顶部和底部保留约 20 px，标题、返回键和底部 Dock 均向内收；
- App 图标、设置项和返回按钮的整个矩形区域都是点击目标，而不只是一小块文字或图标；
- 装饰性的图标子控件关闭 `CLICKABLE`，避免截获外层按钮的点击事件。

CST9220 在这块实机上采用轮询读取，而不是只依赖 GPIO11 中断。原因是触摸按下会产生中断，但某些情况下松开时没有新的下降沿；只使用中断会使 LVGL 停留在按下状态，最终收不到完整的点击事件。托管 BSP 中的触摸配置应保持：

```c
.int_gpio_num = GPIO_NUM_NC,
```

若重新下载整个 `managed_components` 目录，需要同时恢复这项修改。

## 源码结构

```text
home_hub/
├── CMakeLists.txt
├── partitions.csv
├── sdkconfig.defaults
├── main/
│   ├── app_main.c              # NVS、屏幕、无线和 UI 的启动入口
│   ├── ai_usage_ble.c/.h       # AI Usage GATT Service 与状态通知
│   ├── ai_usage_model.c/.h     # 通用多窗口模型和阶段 1 模拟快照
│   ├── ai_usage_protocol.c/.h  # BEGIN/CHUNK/COMMIT 状态机与 CRC32
│   ├── ai_usage_store.c/.h     # Schema 校验与 SPIFFS 原子快照保存
│   ├── power_manager.c/.h      # AXP2101 电量、充电、USB-C 和电压读取
│   ├── motion_sensor.c/.h      # QMI8658 加速度读取与待机控制
│   ├── orientation_filter.c/.h # 四方向判定、平放保持与防抖
│   ├── screen_rotation.c/.h    # 局部刷新旋转，与 LVGL 触摸变换对应
│   ├── screen_manager.c/.h     # 亮度、自动熄屏、锁屏状态和 NVS 设置
│   ├── ui_shell.c/.h           # App 菜单及全部 LVGL 页面
│   ├── wireless_manager.c/.h   # Wi-Fi 与 NimBLE 状态和操作接口
│   └── idf_component.yml       # Waveshare BSP 与 LVGL 依赖
└── managed_components/         # ESP-IDF Component Manager 下载的依赖
```

UI 只通过 `wireless_manager` 的状态快照访问无线层，Wi-Fi/BLE 的异步回调不会直接操作 LVGL 对象。这使后续 App 可以复用无线连接状态，也避免跨任务修改 GUI。

## 构建

```bash
cd /Users/eggleader/dev/esp32-s3-touch-amoled-2.16/home_hub
source /Users/eggleader/esp/esp-idf-v5.5.2/export.sh
idf.py build
```

生成的主要文件：

```text
build/home_hub.bin
build/bootloader/bootloader.bin
build/partition_table/partition-table.bin
```

应用分区为 8 MB。六家供应商徽标的像素数据共 196032 字节（约 191 KiB）。

## 烧录

这块成品机的 USB 自动进入下载模式并不总是可靠。最稳定的步骤是：

1. 拔掉 Type-C。
2. 按住左键（BOOT/GPIO0）。
3. 保持按住并重新插入 Type-C。
4. 等待约两秒后松开左键。
5. 查找重新出现的串口并烧录：

```bash
ls /dev/cu.usbmodem*
idf.py -p /dev/cu.usbmodem2101 flash
```

烧录后如只出现不完整的启动日志，普通拔插一次 Type-C 即可；这次不按 BOOT。

查看运行日志：

```bash
idf.py -p /dev/cu.usbmodem2101 monitor
```

退出监视器使用 `Ctrl+]`。

## 显示、触摸与无线性能配置

Wi-Fi、BLE 和 480×480 AMOLED 同时运行时，内部 DMA RAM 比 PSRAM 更容易成为瓶颈。本项目做了三项针对性设置：

- Wi-Fi/LwIP 优先使用 PSRAM。
- NimBLE 动态内存使用外部 PSRAM。
- AMOLED 使用 12 行的 LVGL 色块和两个在途 SPI 事务，每个 DMA 回弹缓冲区约 11.5 KB。

最后一项目前位于 Waveshare 托管 BSP 的 `esp32_s3_touch_amoled_2_16.c` 中。若删除并重新下载整个 `managed_components` 目录，需要重新应用这两个值：

```c
io_config.trans_queue_depth = 2;
.buffer_height = 12,
```

GUI 采用以下运行时调优：

- 固件使用性能编译优化，LVGL 目标刷新周期为 16 ms，并启用对象样式缓存；
- LVGL 工作任务固定到 Core 1，优先级为 7，最大休眠 8 ms，避免与主要运行在 Core 0 的 Wi-Fi 任务争抢；
- CST9220 触摸以 10 ms 周期读取，拖动阈值为 6 px，并保留适度惯性；
- 可滚动页面使用不透明的平面背景，滚动局部失效时不再反复重绘全屏软件渐变；
- 拖动期间暂停 Wi-Fi、BLE 和 AI 快照列表重建，防止异步更新抢走当前触摸手势；
- Wi-Fi/BLE 列表刷新后恢复原滚动位置，页面切换动画缩短到 180 ms；
- BLE 扫描结果仅在新增设备、名称变化或 RSSI 变化至少 4 dBm 时通知 UI，避免每个广播包都重建列表；
- 亮度滑杆最多每 40 ms 向屏幕控制器发送一次预览值，松手时立即应用并只写一次 NVS；
- 通用状态刷新周期为 1 秒，设置/设备摘要只在无线状态 generation 变化时更新；锁屏后暂停 LVGL 并关闭 Wi-Fi、BLE 与 AMOLED；
- 实体按键以 20 ms 周期去抖，触摸坐标日志使用 DEBUG 级别，避免正常操作时持续输出串口日志。

## 实机验证结果

最终固件已在本机开发板验证：

- 8 MB PSRAM 测试通过；
- AMOLED 与触摸控制器初始化通过；
- GUI 首帧及后续刷新无 DMA 内存错误；
- AXP2101 实机读取通过，可同时识别电池、USB-C、充电状态、电量百分比和毫伏电压；
- 触摸按下、松开、App 打开和页面返回均已验证；
- Settings、Bluetooth LE 和 About 页面可以通过触摸正常进入及返回；
- 旧版左键熄屏、按键/触摸唤醒、锁屏页点击解锁已经实机验证；新版 Light Sleep 三键唤醒仍需刷写后做过夜续航验证；
- 60 秒自动熄屏已经从运行日志验证；
- Wi-Fi 和 BLE 同时初始化成功；
- 一次启动扫描发现 3 个 Wi-Fi 网络和 20 个 BLE 设备；
- 完成扫描后没有崩溃或异常重启。

AI Usage 的界面、BLE 协议、双槽存储、运行时解码与自动刷新均已完成。Android 真实 Provider 已经完成 HTTP 200、BLE `COMMITTED`、动态卡片与状态栏联调；Codex 只返回周窗口时，手机和 ESP32 都只显示该窗口。协议主机测试还在 ASan/UBSan 下覆盖了截断帧，固件完整编译通过。

供应商徽标回归（使用项目实际版本的 LVGL 渲染每个徽标）：

```bash
cmake -S home_hub/tests/brand_icons -B /tmp/home-hub-brand-icon-test
cmake --build /tmp/home-hub-brand-icon-test -j 8
ctest --test-dir /tmp/home-hub-brand-icon-test --output-on-failure
```

发布前可复现的协议回归命令：

```bash
python3 protocol/tools/generate_test_vectors.py
cc -std=c11 -Wall -Wextra -Werror -fsanitize=address,undefined \
  -Ihome_hub/main home_hub/main/ai_usage_protocol.c \
  home_hub/tests/ai_usage_protocol_host_test.c \
  -o /tmp/ai_usage_protocol_host_test
/tmp/ai_usage_protocol_host_test \
  protocol/fixtures/valid-three-providers.wire.json
```

## 下一步建议

AI Usage 的核心链路已经完成。后续重点是 24～72 小时锁屏/断线压力测试、应用层 BLE 挑战认证、已保存网络管理、OTA、时间状态栏，以及 MQTT/Home Assistant 等新 App；新增 Provider 原则上只改 Android Adapter，不改固件协议。


### hub-v2-debug2 integration

详情使用 416 px 宽的高密度卡片。两个周期窗口使用 132 px 高卡片；三个周期窗口，或周期窗口与辅助项混排时，改用 106 px 周期卡和 68 px 横条。按量付费主余额使用 146 px 金额卡，其余币种使用横条。

详情按窗口优先级自然滚动。超过首屏时显示 `v +N`，滑至底部后隐藏；快照省略的窗口在列表末尾提示到手机查看。新快照按供应商与账号识别当前详情，并在新列表范围内恢复滚动位置。账号移除后仍可返回概览。

Refresh feedback distinguishes waiting, querying, transfer, completion, sign-in,
partial failure, offline and timeout states. It is generic and correlated to the
request, with legacy behavior for companion versions without feedback.
See `../protocol/ai-usage-ble-v1.md` and `../protocol/ai-usage-snapshot-v2.md`.

Host layout validation uses the actual LVGL quota-card component:

```sh
cmake -S tests/quota_widgets -B /tmp/home-hub-quota-widgets
cmake --build /tmp/home-hub-quota-widgets -j4
ctest --test-dir /tmp/home-hub-quota-widgets --output-on-failure
```

主机测试生成 `quota-layout.ppm`，检查原有组件和四种新卡片的几何尺寸、长金额缩字、百分比进度条与行间避让。BLE、触摸和锁屏唤醒仍需真机验收。


### 可交互的桌面界面预览

`simulator/` 将实际的 `ui_shell.c`、额度卡片、图标、解析器和展示逻辑编译成
480×480 的 SDL/LVGL 桌面程序。只有硬件、存储、无线连接和数据来源由主机适配层
替代；模拟状态不会调用服务商、读取真实账号或访问设备串口。

在 Linux 安装 `libsdl2-dev`、`libpng-dev`、CMake 和 Ninja 后运行：

```sh
./simulator/run.sh
```

打开 `http://127.0.0.1:8876`，可在浏览器中点击、拖动或滚轮操作同一个实时屏幕，
切换综合、额度耗尽、登录失效、旧缓存、长文本与多模型、暂无账号六种合成场景。
默认包含七家服务的八个示例账号，保持原始额度池、余额和概览/详情布局。
刷新结果可选择成功、重新登录、部分失败、网络失败或超时；连接开关模拟手机离线。
下方按键复用固件的按键去抖和锁屏/唤醒逻辑。为便于讨论界面，预览默认不自动熄屏。

`./simulator/run.sh --headless` 只打开浏览器入口；`--port 8877` 可换端口。
桌面窗口的 1–6 键切换场景，H/U 打开主页/额度，空格模拟锁屏/唤醒。
截图按钮保存实际 LVGL 画面。关闭桌面窗口会停止预览；退出启动终端可同时停止服务。

预览使用固件已下载的 LVGL 与 ESP-IDF cJSON；路径可通过 CMake 的 `LVGL_DIR`、
`CJSON_DIR` 指定，cJSON 默认从 `IDF_PATH` 或 `~/esp/esp-idf-v5.5.2` 查找。
`make_fixtures.py` 生成静态合成数据；时间在加载时统一平移到当前时间，额度不会随机跳动。
构建输出、截图、运行状态和日志位于已忽略的 `build/simulator*` 内。

```sh
ctest --test-dir build/simulator --output-on-failure
```

该检查将六份场景交给生产代码的 Schema 验证和解析器。桌面预览验证界面与交互，
BLE 射频、真实触摸驱动和低功耗效果仍由实机验收。
