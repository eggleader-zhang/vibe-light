# 真机 UI 与同步诊断

## 手动操作与云端同步

在 `idf.py menuconfig → Home Hub diagnostics` 中打开
`HOME_HUB_UI_DIAGNOSTICS`，保持 `HOME_HUB_UI_STRESS_TEST` 关闭。
配置 `home_hub/main/home_hub_cloud_local.h`，构建并只刷写 app 分区。打开
订阅概览并触发全量刷新，再打开详情并点击供应商图标触发账号刷新。刷新期间
转动设备、滑动订阅页，查看最终状态和更新后的快照。串口的
`ai_usage_store` 日志记录提交的快照 ID、CRC 和存储槽。发生卡死时先保存
日志和对应 ELF，再重启。

依次切换 AI Usage、Vibe Light 列表和设备详情，再返回设置。核对服务端连接
日志，确认页面切换和刷新 POST 前释放原来的 SSE。锁屏后确认 Wi-Fi 断开，
解锁后确认设备回到原页面并重新接收快照。

## 自动转屏与重绘

在 `idf.py menuconfig → Home Hub diagnostics` 中显式打开
`HOME_HUB_UI_STRESS_TEST`，构建并只刷写 app 分区。测试会操作真实面板，
读取当前订阅快照，不写测试快照或更改保存的配置。

每 500 ms 执行一步，共 480 步：

- 进入订阅概览和按顺序选择已有订阅详情；
- 四个方向的局部像素旋转与触摸状态重置；
- 通过生产代码重新创建详情页；
- 动画滚动卡片，返回主页。

独立观察任务每两秒报告已执行步数、刷新周期数、面板提交数和可用内存。
同时记录内部内存历史最低值与最大 DMA 连续空闲块，便于比较同步与转屏叠加时的内存压力。
界面处于亮屏状态且步骤连续约六秒没有推进时，打印 `STALLED` 和所有任务的调用栈；自动测试到达目标
打印 `PASS`。阶段 1/2 表示绘制开始/结束，3/4 表示提交面板前/后，
5/6 表示等待面板完成前/后，0 表示刷新周期完成。观察器不会自动重启设备。

另行验证真实触摸、云端断线重连、Flash 写入与休眠唤醒。保存日志时同时
记录构建的 ELF SHA256，后续用同一 ELF 解码调用栈。

完成诊断后关闭两个 `HOME_HUB_UI_*` 选项并重建、刷回正常固件，确认
启动日志没有 `ui_stress: START`。不要将自动循环固件作为日常版本发布。

## 云端同步回归

`tests/usage_snapshot` 覆盖分片 SSE、64 KiB 快照、超长帧后的恢复、请求 ID
关联及刷新超时。桌面模拟器检查导航和锁屏时切换云端连接模式。

## 内存不足回归

`tests/usage_snapshot` 中的 `snapshot_psram_and_allocation_failures` 用真实
解析器逐个模拟分配失败，覆盖 JSON 解析和模型创建，检查旧文档仍然可读、
失败后的重试可用，并由
AddressSanitizer/UndefinedBehaviorSanitizer 检查释放和内存访问。
平台替身还验证所有额度数据分配只请求 PSRAM，不能耗尽内部 DMA/系统内存。

```bash
cmake -S home_hub/tests/usage_snapshot -B /tmp/home-hub-snapshot-test \
  -DCJSON_DIR="$IDF_PATH/components/json/cJSON"
cmake --build /tmp/home-hub-snapshot-test
ctest --test-dir /tmp/home-hub-snapshot-test --output-on-failure
```

2026-10-21 真机在手动刷新并转到 90° 时复现两次重启，对应的同一 ELF
SHA256 前缀为 `0cfeee39e`。调用栈分别落到
`phy_track_pll_init → esp_timer_create`（要求内部内存）以及
`ai_usage_store_commit → fopen → lock_init_generic`（创建互斥量失败后 abort）。
这两处失败都涉及内部内存分配。保留原始完整日志，避免过滤掉 `ESP_ERROR_CHECK`、重启原因
和调用栈的上下文。读取正在运行的串口时不要切换 DTR/RTS 或触发复位。

将额度数据移到 PSRAM 并预留 64 KiB 内部专用内存后，诊断 ELF
`c1c9c73d0` 的 UI 就绪内部空闲量为 48,759 字节（原为 26,719 字节）。
实机在手动刷新期间转到 90° 后成功提交，再转回 0°，界面心跳持续推进；
同步完成耗时 140 ms，记录的内部内存历史最低值为 28,000 字节，无 abort。
操作者随后确认多轮相同步骤正常。该结果覆盖已复现的重启条件，不替代
长期运行、不同快照规模与休眠唤醒的验收。
