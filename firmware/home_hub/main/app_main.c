#include "esp_err.h"
#include "bsp/display.h"
#include "bsp/esp-bsp.h"
#include "esp_heap_caps.h"
#include "esp_log.h"
#include "esp_pm.h"
#include "nvs_flash.h"

#include "ai_usage_store.h"
#include "home_hub_cloud.h"
#include "power_manager.h"
#include "screen_manager.h"
#include "ui_shell.h"
#include "usb_screen.h"
#include "usb_touch.h"
#include "wireless_manager.h"

static const char *TAG = "home_hub";

#define UI_TASK_PRIORITY       7
#define UI_TASK_CORE           1
#define UI_TASK_MAX_DELAY_MS   8

static void log_memory(const char *stage)
{
    ESP_LOGI(TAG,
             "%s: internal=%u, DMA=%u (largest=%u), PSRAM=%u bytes free",
             stage,
             (unsigned)heap_caps_get_free_size(MALLOC_CAP_INTERNAL),
             (unsigned)heap_caps_get_free_size(MALLOC_CAP_DMA),
             (unsigned)heap_caps_get_largest_free_block(MALLOC_CAP_DMA),
             (unsigned)heap_caps_get_free_size(MALLOC_CAP_SPIRAM));
}

static void configure_power_management(void)
{
#if CONFIG_PM_ENABLE
    esp_pm_config_t config = {
        .max_freq_mhz = 240,
        .min_freq_mhz = 80,
        /* Screen-off uses an explicit light-sleep section. Automatic light
         * sleep stays off so the active 60 Hz interface remains responsive. */
        .light_sleep_enable = false,
    };
    ESP_ERROR_CHECK(esp_pm_configure(&config));
    ESP_LOGI(TAG, "Power management ready: DFS 80-240 MHz, explicit light sleep");
#endif
}

void app_main(void)
{
    ESP_LOGI(TAG, "Starting Home Hub");

    esp_err_t nvs_result = nvs_flash_init();
    if (nvs_result == ESP_ERR_NVS_NO_FREE_PAGES ||
        nvs_result == ESP_ERR_NVS_NEW_VERSION_FOUND) {
        ESP_ERROR_CHECK(nvs_flash_erase());
        nvs_result = nvs_flash_init();
    }
    ESP_ERROR_CHECK(nvs_result);
    configure_power_management();
    log_memory("after NVS");

    ESP_ERROR_CHECK(ai_usage_store_init());
    log_memory("after storage");

    bsp_display_cfg_t display_config = {
        .lv_adapter_cfg = ESP_LV_ADAPTER_DEFAULT_CONFIG(),
        .rotation = ESP_LV_ADAPTER_ROTATE_0,
        .tear_avoid_mode = ESP_LV_ADAPTER_TEAR_AVOID_MODE_NONE,
        .touch_flags = {
            .swap_xy = 1,
            .mirror_x = 0,
            .mirror_y = 1,
        },
    };
    /* 界面运行在 Core 1，给 Core 0 的 Wi-Fi 和云端任务留出执行时间。 */
    display_config.lv_adapter_cfg.task_priority = UI_TASK_PRIORITY;
    display_config.lv_adapter_cfg.task_core_id = UI_TASK_CORE;
    display_config.lv_adapter_cfg.task_max_delay_ms = UI_TASK_MAX_DELAY_MS;
    lv_display_t *display = bsp_display_start_with_config(&display_config);
    if (display == NULL) {
        ESP_LOGE(TAG, "Display initialization failed");
        return;
    }
    ESP_LOGI(TAG, "UI worker: core=%d priority=%d max-delay=%dms",
             UI_TASK_CORE, UI_TASK_PRIORITY, UI_TASK_MAX_DELAY_MS);
    log_memory("after display");

    ESP_ERROR_CHECK(screen_manager_init());

    esp_err_t power_result = power_manager_init();
    if (power_result != ESP_OK) {
        ESP_LOGW(TAG, "Power manager initialization incomplete: %s",
                 esp_err_to_name(power_result));
    }

    ESP_ERROR_CHECK(wireless_manager_init());
    home_hub_cloud_init();
    log_memory("after wireless");

    bsp_display_lock(-1);
    ui_shell_start();
    usb_touch_init(bsp_display_get_input_dev());
    bsp_display_unlock();
    log_memory("after UI");
    usb_screen_start();

    ESP_LOGI(TAG, "Home Hub UI ready");
}
