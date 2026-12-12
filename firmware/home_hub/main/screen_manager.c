#include "screen_manager.h"

#include "bsp/display.h"
#include "bsp/esp-bsp.h"
#include "driver/gpio.h"
#include "esp_log.h"
#include "esp_heap_caps.h"
#include "esp_lv_adapter.h"
#include "esp_lv_adapter_display.h"
#include "esp_lcd_panel_ops.h"
#include "esp_sleep.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"
#include "nvs.h"

#include "home_hub_cloud.h"
#include "wireless_manager.h"
#include "motion_sensor.h"
#include "orientation_filter.h"
#include "power_manager.h"
#include "screen_idle.h"
#include "screen_rotation.h"
#include "usb_screen.h"

#define SCREEN_NVS_NAMESPACE       "screen"
#define SCREEN_DEFAULT_BRIGHTNESS  80
#define SCREEN_DEFAULT_TIMEOUT_SEC 60
#define SCREEN_LOCKED_TIMEOUT_SEC  15
#define WAKE_BUTTON_POLL_MS        20
#define ROTATION_POLL_MS           50

static const char *TAG = "screen";
static uint8_t s_brightness = SCREEN_DEFAULT_BRIGHTNESS;
static uint32_t s_timeout_seconds = SCREEN_DEFAULT_TIMEOUT_SEC;
static screen_manager_state_t s_state = SCREEN_MANAGER_ACTIVE;
static screen_idle_t s_idle;
static esp_lcd_panel_handle_t s_panel_handle;
static bool s_auto_rotate = true;
static unsigned s_rotation;
static orientation_filter_t s_orientation;
static int64_t s_motion_error_log_us;
static bool s_motion_sample_logged;
/* Match LVGL's two draw buffers. A scratch buffer is reused only after the
 * corresponding LVGL buffer can be flushed again (previous DMA completed). */
static struct {
    const void *source;
    void *pixels;
} s_rotation_buffers[2];
static size_t s_rotation_buffer_size;

static esp_err_t apply_rotation(unsigned rotation)
{
    if (rotation > 3) {
        return ESP_ERR_INVALID_ARG;
    }
    /* The CO5300 stays at the board's working MADCTL=0xA0. Its hardware
     * axis-swap path is unreliable for 90/270 degrees; rotate partial flushes
     * in screen_draw_bitmap with LVGL's matching pixel/touch transforms. */
    lv_display_t *display = lv_display_get_default();
    lv_display_set_rotation(display, (lv_display_rotation_t)rotation);
    lv_indev_t *touch = bsp_display_get_input_dev();
    if (touch != NULL) {
        lv_indev_reset(touch, NULL);
    }
    lv_obj_invalidate(lv_display_get_screen_active(display));
    lv_obj_invalidate(lv_display_get_layer_top(display));
    s_rotation = rotation;
    return ESP_OK;
}

static void rotation_timer_callback(lv_timer_t *timer)
{
    (void)timer;
    lv_display_t *display = lv_display_get_default();
    lv_indev_t *touch = bsp_display_get_input_dev();
    if (!s_auto_rotate || !motion_sensor_available() ||
        s_state == SCREEN_MANAGER_OFF ||
        lv_display_get_screen_loading(display) != NULL ||
        (touch != NULL &&
         (lv_indev_get_state(touch) == LV_INDEV_STATE_PRESSED ||
          lv_indev_get_scroll_obj(touch) != NULL))) {
        orientation_filter_reset(&s_orientation);
        return;
    }
    motion_acceleration_t sample;
    esp_err_t result = motion_sensor_read(&sample);
    if (result == ESP_ERR_NOT_FINISHED) {
        return;
    }
    if (result != ESP_OK) {
        orientation_filter_reset(&s_orientation);
        int64_t now = esp_timer_get_time();
        if (s_motion_error_log_us == 0 ||
            now - s_motion_error_log_us >= 5000000) {
            ESP_LOGW(TAG, "Motion read failed: %s", esp_err_to_name(result));
            s_motion_error_log_us = now;
        }
        return;
    }
    float magnitude = sample.x * sample.x + sample.y * sample.y +
                      sample.z * sample.z;
    if (!s_motion_sample_logged && magnitude >= 0.49f && magnitude <= 1.69f) {
        ESP_LOGI(TAG, "Motion sample: x=%.3fg y=%.3fg z=%.3fg",
                 sample.x, sample.y, sample.z);
        s_motion_sample_logged = true;
    }
    unsigned next;
    /* Waveshare's PCB silkscreen marks +X right, +Y up on the display side
     * (USB-C at the bottom). Convert to the UI's right/down coordinate basis. */
    if (orientation_filter_update(&s_orientation, sample.x, -sample.y, sample.z,
                                  esp_timer_get_time() / 1000, s_rotation,
                                  &next)) {
        result = apply_rotation(next);
        if (result == ESP_OK) {
            ESP_LOGI(TAG, "Auto rotation: %u degrees (acc %.3f %.3f %.3f)",
                     next * 90, sample.x, sample.y, sample.z);
        } else {
            ESP_LOGW(TAG, "Display rotation failed: %s", esp_err_to_name(result));
        }
        orientation_filter_reset(&s_orientation);
    }
}

static void motion_resume(void)
{
    orientation_filter_reset(&s_orientation);
    if (s_auto_rotate && motion_sensor_available()) {
        esp_err_t result = motion_sensor_set_enabled(true);
        if (result != ESP_OK) {
            ESP_LOGW(TAG, "Motion resume failed: %s", esp_err_to_name(result));
        }
    }
}

/* The downloaded BSP intentionally keeps its panel handle private. Capture it
 * through the LVGL adapter's public draw hook and then delegate the draw. */
static esp_err_t screen_draw_bitmap(lv_display_t *display,
                                    esp_lcd_panel_handle_t panel,
                                    int x_start, int y_start,
                                    int x_end, int y_end,
                                    const void *color_map, void *context)
{
    (void)context;
    s_panel_handle = panel;
    void *scratch = NULL;
    if (lv_display_get_rotation(display) != LV_DISPLAY_ROTATION_0) {
        for (size_t i = 0; i < 2; ++i) {
            if (s_rotation_buffers[i].source == color_map ||
                s_rotation_buffers[i].source == NULL) {
                s_rotation_buffers[i].source = color_map;
                scratch = s_rotation_buffers[i].pixels;
                break;
            }
        }
    }
    lv_area_t logical = {x_start, y_start, x_end - 1, y_end - 1};
    lv_area_t physical;
    const void *pixels;
    if (!screen_rotation_prepare(display, &logical, color_map, scratch,
                                  s_rotation_buffer_size, &physical, &pixels)) {
        return ESP_ERR_INVALID_STATE;
    }
    esp_err_t result = esp_lcd_panel_draw_bitmap(panel, physical.x1, physical.y1,
                                                  physical.x2 + 1, physical.y2 + 1, pixels);
    if (result == ESP_OK) usb_screen_tile(&physical, pixels, lv_display_flush_is_last(display));
    return result;
}

static esp_err_t panel_set_enabled(bool enabled)
{
    if (s_panel_handle == NULL) {
        ESP_LOGW(TAG, "AMOLED panel handle is not available yet");
        return ESP_ERR_INVALID_STATE;
    }
    esp_err_t result = esp_lcd_panel_disp_on_off(s_panel_handle, enabled);
    if (result == ESP_OK) usb_screen_panel_power(enabled);
    return result;
}

static bool wake_buttons_released(void)
{
    return gpio_get_level(GPIO_NUM_0) != 0 &&
           gpio_get_level(GPIO_NUM_16) == 0 &&
           gpio_get_level(GPIO_NUM_18) != 0;
}

static void wait_for_wake_buttons_release(void)
{
    while (!wake_buttons_released()) {
        vTaskDelay(pdMS_TO_TICKS(WAKE_BUTTON_POLL_MS));
    }
}

static esp_err_t enable_button_wakeup(void)
{
    esp_err_t result = gpio_wakeup_enable(GPIO_NUM_0, GPIO_INTR_LOW_LEVEL);
    if (result == ESP_OK) {
        result = gpio_wakeup_enable(GPIO_NUM_16, GPIO_INTR_HIGH_LEVEL);
    }
    if (result == ESP_OK) {
        result = gpio_wakeup_enable(GPIO_NUM_18, GPIO_INTR_LOW_LEVEL);
    }
    if (result == ESP_OK) {
        result = esp_sleep_enable_gpio_wakeup();
    }
    return result;
}

static void disable_button_wakeup(void)
{
    esp_sleep_disable_wakeup_source(ESP_SLEEP_WAKEUP_GPIO);
    gpio_wakeup_disable(GPIO_NUM_0);
    gpio_wakeup_disable(GPIO_NUM_16);
    gpio_wakeup_disable(GPIO_NUM_18);
}

static int64_t now_us(void)
{
    return esp_timer_get_time();
}

static bool timeout_is_supported(uint32_t seconds)
{
    return seconds == 0 || seconds == 30 || seconds == 60 ||
           seconds == 300 || seconds == 600;
}

static esp_err_t save_u8(const char *key, uint8_t value)
{
    nvs_handle_t handle = 0;
    esp_err_t result = nvs_open(SCREEN_NVS_NAMESPACE, NVS_READWRITE, &handle);
    if (result == ESP_OK) {
        result = nvs_set_u8(handle, key, value);
    }
    if (result == ESP_OK) {
        result = nvs_commit(handle);
    }
    if (handle != 0) {
        nvs_close(handle);
    }
    return result;
}

static esp_err_t save_u32(const char *key, uint32_t value)
{
    nvs_handle_t handle = 0;
    esp_err_t result = nvs_open(SCREEN_NVS_NAMESPACE, NVS_READWRITE, &handle);
    if (result == ESP_OK) {
        result = nvs_set_u32(handle, key, value);
    }
    if (result == ESP_OK) {
        result = nvs_commit(handle);
    }
    if (handle != 0) {
        nvs_close(handle);
    }
    return result;
}

esp_err_t screen_manager_init(void)
{
    lv_display_t *display = lv_display_get_default();
    if (display == NULL) {
        return ESP_ERR_INVALID_STATE;
    }
    s_rotation_buffer_size = lv_display_get_draw_buf_size(display);
    if (s_rotation_buffer_size == 0) {
        return ESP_ERR_INVALID_STATE;
    }
    for (size_t i = 0; i < 2; ++i) {
        s_rotation_buffers[i].pixels = heap_caps_malloc(
            s_rotation_buffer_size, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
        if (s_rotation_buffers[i].pixels == NULL) {
            for (size_t j = 0; j < i; ++j) {
                heap_caps_free(s_rotation_buffers[j].pixels);
                s_rotation_buffers[j].pixels = NULL;
            }
            return ESP_ERR_NO_MEM;
        }
    }
    const esp_lv_adapter_draw_bitmap_callbacks_t draw_callbacks = {
        .custom_draw_bitmap = screen_draw_bitmap,
    };
    esp_err_t result = esp_lv_adapter_set_draw_bitmap_callbacks(
        display, &draw_callbacks, NULL);
    if (result != ESP_OK) {
        return result;
    }

    nvs_handle_t handle = 0;
    result = nvs_open(SCREEN_NVS_NAMESPACE, NVS_READONLY, &handle);
    if (result == ESP_OK) {
        uint8_t brightness = 0;
        uint32_t timeout = 0;
        uint8_t rotation_config = 0;
        if (nvs_get_u8(handle, "brightness", &brightness) == ESP_OK &&
            brightness >= 10 && brightness <= 100) {
            s_brightness = brightness;
        }
        if (nvs_get_u32(handle, "timeout", &timeout) == ESP_OK &&
            timeout_is_supported(timeout)) {
            s_timeout_seconds = timeout;
        }
        if (nvs_get_u8(handle, "rotation", &rotation_config) == ESP_OK &&
            rotation_config <= 7) {
            s_auto_rotate = (rotation_config & 4) != 0;
            s_rotation = rotation_config & 3;
        }
        nvs_close(handle);
    } else if (result != ESP_ERR_NVS_NOT_FOUND) {
        return result;
    }

    /* 亮度命令与 LVGL 刷新共用面板 IO，初始化时也要串行执行。 */
    /* The Waveshare BSP declares this wrapper as bool even though its
     * implementation forwards ESP_OK (zero).  Match the BSP's own usage and
     * rely on the infinite wait rather than interpreting the return value. */
    bsp_display_lock((uint32_t)-1);
    result = bsp_display_brightness_set(s_brightness);
    if (result == ESP_OK && s_rotation != 0) {
        result = apply_rotation(s_rotation);
    }
    esp_err_t motion_result = motion_sensor_init();
    if (motion_result != ESP_OK) {
        ESP_LOGW(TAG, "Auto rotation unavailable: %s",
                 esp_err_to_name(motion_result));
    }
    motion_resume();
    if (lv_timer_create(rotation_timer_callback, ROTATION_POLL_MS, NULL) == NULL) {
        result = ESP_ERR_NO_MEM;
    }
    bsp_display_unlock();
    if (result != ESP_OK) {
        return result;
    }
    s_state = SCREEN_MANAGER_ACTIVE;
    screen_idle_note_activity(&s_idle, now_us());
    ESP_LOGI(TAG, "Screen ready: brightness=%u%% timeout=%lus auto-rotate=%d rotation=%u",
             (unsigned)s_brightness, (unsigned long)s_timeout_seconds,
             s_auto_rotate, s_rotation * 90);
    return ESP_OK;
}

uint8_t screen_manager_get_brightness(void)
{
    return s_brightness;
}

esp_err_t screen_manager_preview_brightness(uint8_t brightness)
{
    if (brightness < 10 || brightness > 100) {
        return ESP_ERR_INVALID_ARG;
    }
    s_brightness = brightness;
    if (s_state != SCREEN_MANAGER_OFF) {
        return bsp_display_brightness_set(brightness);
    }
    return ESP_OK;
}

esp_err_t screen_manager_set_brightness(uint8_t brightness)
{
    esp_err_t result = screen_manager_preview_brightness(brightness);
    if (result != ESP_OK) {
        return result;
    }
    result = save_u8("brightness", brightness);
    if (result == ESP_OK) {
        ESP_LOGI(TAG, "Brightness saved: %u%%", (unsigned)brightness);
    }
    return result;
}

uint32_t screen_manager_get_timeout_seconds(void)
{
    return s_timeout_seconds;
}

bool screen_manager_get_auto_rotate(void)
{
    return s_auto_rotate;
}

bool screen_manager_rotation_available(void)
{
    return motion_sensor_available();
}

esp_err_t screen_manager_set_auto_rotate(bool enabled)
{
    if (enabled == s_auto_rotate) {
        return ESP_OK;
    }
    if (enabled) {
        esp_err_t result = motion_sensor_init();
        if (result == ESP_OK) {
            result = motion_sensor_set_enabled(true);
        }
        if (result != ESP_OK) {
            return result;
        }
    }
    /* One NVS value keeps preference and locked angle atomic. Automatic
     * turns never write flash; only an explicit switch change does. */
    esp_err_t result = save_u8("rotation", (enabled ? 4 : 0) | s_rotation);
    if (result != ESP_OK) {
        if (enabled) {
            (void)motion_sensor_set_enabled(false);
        }
        return result;
    }
    s_auto_rotate = enabled;
    orientation_filter_reset(&s_orientation);
    if (!enabled && motion_sensor_available()) {
        esp_err_t motion_result = motion_sensor_set_enabled(false);
        if (motion_result != ESP_OK) {
            ESP_LOGW(TAG, "Motion standby failed: %s", esp_err_to_name(motion_result));
        }
    }
    screen_manager_note_activity();
    ESP_LOGI(TAG, "Auto rotation %s; current direction=%u degrees",
             enabled ? "enabled" : "locked", s_rotation * 90);
    return ESP_OK;
}

esp_err_t screen_manager_set_timeout_seconds(uint32_t timeout_seconds)
{
    if (!timeout_is_supported(timeout_seconds)) {
        return ESP_ERR_INVALID_ARG;
    }
    s_timeout_seconds = timeout_seconds;
    screen_idle_note_activity(&s_idle, now_us());
    esp_err_t result = save_u32("timeout", timeout_seconds);
    if (result == ESP_OK) {
        ESP_LOGI(TAG, "Screen timeout saved: %lu seconds",
                 (unsigned long)timeout_seconds);
    }
    return result;
}

screen_manager_state_t screen_manager_get_state(void)
{
    return s_state;
}

void screen_manager_note_activity(void)
{
    if (s_state != SCREEN_MANAGER_OFF) {
        screen_idle_note_activity(&s_idle, now_us());
    }
}

static bool automatic_timeout_due(screen_manager_state_t state,
                                   uint32_t timeout_seconds)
{
    power_status_t power;
    power_manager_get_status(&power);
    /* Use the external power path rather than the charging phase: a full
     * battery or USB-only operation must also keep the display awake. */
    bool connected = power.available && power.usb_present;
    int64_t now = now_us();
    if (connected != s_idle.external_power) {
        ESP_LOGI(TAG, "USB power %s; automatic screen-off %s",
                 connected ? "connected" : "disconnected",
                 connected ? "paused" : "restarted");
    }
    screen_idle_set_external_power(&s_idle, connected, now);
    return s_state == state &&
           screen_idle_timeout_due(&s_idle, timeout_seconds, now);
}

bool screen_manager_active_timeout_due(void)
{
    return automatic_timeout_due(SCREEN_MANAGER_ACTIVE, s_timeout_seconds);
}

bool screen_manager_locked_timeout_due(void)
{
    return automatic_timeout_due(SCREEN_MANAGER_LOCKED,
                                 SCREEN_LOCKED_TIMEOUT_SEC);
}

esp_err_t screen_manager_lock(void)
{
    if (s_state == SCREEN_MANAGER_OFF) {
        return ESP_OK;
    }
    s_state = SCREEN_MANAGER_OFF;
    orientation_filter_reset(&s_orientation);
    if (motion_sensor_available()) {
        esp_err_t motion_result = motion_sensor_set_enabled(false);
        if (motion_result != ESP_OK) {
            ESP_LOGW(TAG, "Motion suspend failed: %s", esp_err_to_name(motion_result));
        }
    }
    ESP_LOGI(TAG, "Screen locked; entering radio-off light sleep");

    home_hub_cloud_set_mode_idle();
    home_hub_cloud_wait_idle();
    esp_err_t wireless_result = wireless_manager_suspend();
    if (wireless_result != ESP_OK) {
        ESP_LOGW(TAG, "Wi-Fi suspend failed: %s", esp_err_to_name(wireless_result));
        wireless_manager_resume();
        s_state = SCREEN_MANAGER_LOCKED;
        screen_idle_note_activity(&s_idle, now_us());
        motion_resume();
        return wireless_result;
    }
    esp_err_t result = bsp_display_brightness_set(0);

    /* 等待锁屏按键释放，避免电平唤醒立即结束休眠。 */
    wait_for_wake_buttons_release();

    esp_err_t pause_result = esp_lv_adapter_pause(-1);
    if (pause_result != ESP_OK) {
        ESP_LOGE(TAG, "Could not pause LVGL: %s", esp_err_to_name(pause_result));
        wireless_manager_resume();
        bsp_display_brightness_set(s_brightness);
        s_state = SCREEN_MANAGER_LOCKED;
        screen_idle_note_activity(&s_idle, now_us());
        motion_resume();
        return pause_result;
    }

    esp_err_t panel_result = panel_set_enabled(false);
    if (panel_result != ESP_OK) {
        ESP_LOGW(TAG, "Could not disable AMOLED panel: %s",
                 esp_err_to_name(panel_result));
    }

    esp_err_t wake_result = enable_button_wakeup();
    if (wake_result == ESP_OK) {
        result = esp_light_sleep_start();
        ESP_LOGI(TAG, "Light sleep ended, wake cause=%d",
                 (int)esp_sleep_get_wakeup_cause());
    } else {
        result = wake_result;
        ESP_LOGE(TAG, "Could not configure button wakeup: %s",
                 esp_err_to_name(wake_result));
    }
    disable_button_wakeup();

    /* 等待唤醒按键释放再恢复 LVGL，避免同一次按键触发锁屏。 */
    wait_for_wake_buttons_release();
    panel_result = panel_set_enabled(true);
    if (panel_result != ESP_OK) {
        ESP_LOGW(TAG, "Could not enable AMOLED panel: %s",
                 esp_err_to_name(panel_result));
    }
    s_state = SCREEN_MANAGER_LOCKED;
    screen_idle_note_activity(&s_idle, now_us());
    motion_resume();
    esp_err_t brightness_result = bsp_display_brightness_set(s_brightness);
    esp_err_t resume_result = esp_lv_adapter_resume();
    esp_err_t radio_result = wireless_manager_resume();
    if (brightness_result != ESP_OK || resume_result != ESP_OK ||
        radio_result != ESP_OK) {
        ESP_LOGW(TAG, "Wake recovery: brightness=%s LVGL=%s wireless=%s",
                 esp_err_to_name(brightness_result),
                 esp_err_to_name(resume_result),
                 esp_err_to_name(radio_result));
    }
    ESP_LOGI(TAG, "Screen woke to lock screen");
    return result;
}

esp_err_t screen_manager_wake(void)
{
    if (s_state != SCREEN_MANAGER_OFF) {
        return ESP_OK;
    }
    s_state = SCREEN_MANAGER_LOCKED;
    screen_idle_note_activity(&s_idle, now_us());
    motion_resume();
    ESP_LOGI(TAG, "Screen woke to lock screen");
    return bsp_display_brightness_set(s_brightness);
}

void screen_manager_unlock(void)
{
    s_state = SCREEN_MANAGER_ACTIVE;
    screen_idle_note_activity(&s_idle, now_us());
    ESP_LOGI(TAG, "Screen unlocked");
}
