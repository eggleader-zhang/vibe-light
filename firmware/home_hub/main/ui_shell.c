#include "ui_shell.h"

#include <inttypes.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>

#ifdef HOME_HUB_SIMULATOR
#include "sim_platform.h"
#else
#include "driver/gpio.h"
#include "bsp/esp-bsp.h"
#include "esp_app_desc.h"
#include "esp_chip_info.h"
#include "esp_flash.h"
#include "esp_heap_caps.h"
#include "esp_idf_version.h"
#include "esp_log.h"
#include "esp_mac.h"
#include "esp_timer.h"
#endif
#include "lvgl.h"

#include "ai_usage_view_state.h"
#include "ai_usage_widgets.h"
#include "brand_icons.h"
#include "cjk_fonts.h"
#include "ai_usage_model.h"
#include "ai_usage_store.h"
#include "ai_usage_presentation.h"
#include "power_manager.h"
#include "screen_manager.h"
#include "home_hub_cloud.h"
#include "wireless_manager.h"

#define COLOR_BG_TOP       0x07111F
#define COLOR_BG_BOTTOM    0x182B4B
#define COLOR_PANEL        0x17243A
#define COLOR_PANEL_LIGHT  0x223653
#define COLOR_TEXT         0xF7F9FF
#define COLOR_MUTED        0x9CB0CE
#define COLOR_BLUE         0x0A84FF
#define COLOR_GREEN        0x30D158
#define COLOR_ORANGE       0xFF9F0A
#define COLOR_PURPLE       0xBF5AF2
#define COLOR_CYAN         0x64D2FF
#define COLOR_RED          0xFF453A
#define COLOR_SCROLL_BG    0x102039

#define SAFE_X             32
#define SAFE_TOP           20
#define SAFE_BOTTOM        20
#define CONTENT_WIDTH      416
#define LIST_WIDTH         430
#define AI_HEADER_TOP      38
#define AI_OVERVIEW_TOP    90
#define AI_DETAIL_TOP      108
#define AI_LIST_BOTTOM     460
#define VIBE_LIST_BOTTOM   (480 - SAFE_BOTTOM)
#define VIBE_COLOR_YELLOW  0xFFD60A
#define VIBE_COLOR_GRAY    0x8B98AB

#define BUTTON_POLL_MS     20
#define BUTTON_DEBOUNCE_MS 40
#define MIDDLE_SHORT_PRESS_MS 1000
#define UI_REFRESH_MS      1000
#define WAKE_GUARD_MS      400
#define TOUCH_READ_MS      10
#define TOUCH_SCROLL_LIMIT 6
#define TOUCH_SCROLL_THROW 12
#define BRIGHTNESS_PREVIEW_MS 40
#define BRIGHTNESS_BUTTON_STEP 10
#define PAGE_TRANSITION_MS 180
#define UNLOCK_FADE_MS     140
#define QUICK_PANEL_HEIGHT 288

static const char *TAG = "ui";

typedef enum {
    PAGE_HOME,
    PAGE_DEVICES,
    PAGE_BUTTONS,
    PAGE_SETTINGS,
    PAGE_DISPLAY,
    PAGE_WIFI,
    PAGE_ABOUT,
    PAGE_WIFI_JOIN,
    PAGE_AI_USAGE,
    PAGE_AI_USAGE_DETAIL,
    PAGE_VIBE_DEVICES,
    PAGE_VIBE_DETAIL,
    PAGE_LOCK,
} page_id_t;

typedef struct {
    const char *position;
    const char *function;
    const char *pin;
    gpio_num_t gpio;
    bool active_low;
    uint32_t color;
    int stable_level;
    int candidate_level;
    uint32_t candidate_ms;
    lv_obj_t *state_label;
    lv_obj_t *card;
} button_state_t;

static button_state_t s_buttons[] = {
    {"LEFT", "BRIGHT -", "GPIO0", GPIO_NUM_0, true, COLOR_BLUE, 0, 0, 0, NULL, NULL},
    {"MIDDLE", "LOCK", "GPIO16", GPIO_NUM_16, false, COLOR_ORANGE, 0, 0, 0, NULL, NULL},
    {"RIGHT", "BRIGHT +", "GPIO18", GPIO_NUM_18, true, COLOR_GREEN, 0, 0, 0, NULL, NULL},
};

static page_id_t s_page = PAGE_HOME;
static page_id_t s_about_parent = PAGE_HOME;
static page_id_t s_radio_parent = PAGE_SETTINGS;
static page_id_t s_lock_return_page = PAGE_HOME;
static lv_obj_t *s_status_wifi;
static lv_obj_t *s_status_battery;
static lv_obj_t *s_quick_panel;
static lv_obj_t *s_quick_battery_title;
static lv_obj_t *s_quick_battery_detail;
static lv_obj_t *s_quick_battery_fill;
static lv_obj_t *s_quick_brightness_value;
static lv_obj_t *s_quick_brightness_slider;
static lv_obj_t *s_quick_rotation_switch;
static lv_obj_t *s_quick_rotation_detail;
static bool s_quick_panel_open;
static bool s_touch_started_at_top;
static uint32_t s_status_power_generation = UINT32_MAX;
static uint32_t s_status_wifi_generation = UINT32_MAX;
static uint32_t s_summary_wifi_generation = UINT32_MAX;

static lv_obj_t *s_settings_wifi_value;
static lv_obj_t *s_settings_display_value;
static lv_obj_t *s_devices_wifi_value;

static lv_obj_t *s_wifi_status_label;
static lv_obj_t *s_wifi_list;
static lv_obj_t *s_wifi_switch;
static lv_obj_t *s_wifi_scan_label;
static uint32_t s_wifi_generation = UINT32_MAX;
static wm_wifi_network_t s_wifi_rows[WM_MAX_WIFI_NETWORKS];
static char s_selected_ssid[33];
static bool s_selected_wifi_secured;
static lv_obj_t *s_password_area;
static lv_obj_t *s_join_error;


static lv_obj_t *s_button_last_label;
static uint32_t s_button_event_count;
static int64_t s_middle_press_started_us;
static ai_usage_selection_t s_ai_selection;
static lv_obj_t *s_ai_usage_list;
static lv_obj_t *s_ai_overview_refresh_label;
static char s_ai_overview_summary[64];
static bool s_ai_snapshot_available;
static uint32_t s_ai_snapshot_id;
static uint32_t s_ai_snapshot_crc;
static lv_obj_t *s_brightness_value_label;
static lv_obj_t *s_brightness_slider;
static lv_obj_t *s_rotation_switch;
static lv_obj_t *s_rotation_detail;
static lv_obj_t *s_ai_detail_refresh_label;
static uint32_t s_ai_detail_updated_at;
static lv_obj_t *s_ai_detail_scroll_hint;
static size_t s_ai_detail_card_count;
static uint16_t s_ai_detail_omitted;
static bool s_ai_time_known;
static uint32_t s_ai_now;
static int64_t s_ai_clock_tick_us;
static lv_obj_t *s_ai_age_labels[16];
static uint32_t s_ai_age_epochs[16];
static size_t s_ai_age_count;
static lv_obj_t *s_ai_reset_labels[AI_USAGE_MAX_LIMITS];
static uint32_t s_ai_reset_epochs[AI_USAGE_MAX_LIMITS];
static size_t s_ai_reset_count;
static int64_t s_wake_time_us;
static int64_t s_brightness_preview_time_us;

typedef struct {
    lv_obj_t *object;
    char *card_text;
    int64_t updated_at;
} vibe_age_label_t;

static struct {
    lv_obj_t *list;
    lv_obj_t *title;
    lv_obj_t *badge;
    lv_obj_t *badge_label;
    lv_obj_t *halo;
    lv_obj_t *lamp;
    lv_obj_t *state_label;
    lv_obj_t *counts_label;
    vibe_age_label_t ages[VIBE_MAX_DEVICES];
    size_t age_count;
    int64_t server_time;
    int64_t clock_anchor_us;
    bool rendered;
    bool refresh_pending;
} s_vibe_view;
static home_hub_cloud_snapshot_t *s_vibe_snapshots;
static vibe_device_t s_vibe_selected;

static lv_obj_t *create_page(page_id_t page);
static void navigate_to(page_id_t page, bool backward);
static void refresh_wifi_page(void);
static void show_lock_screen_and_off(void);
static void brightness_preview_event(lv_event_t *event);
static void brightness_save_event(lv_event_t *event);
static void brightness_controls_sync(uint8_t brightness, lv_obj_t *active_slider);

static bool vibe_page(page_id_t page)
{
    return page == PAGE_VIBE_DEVICES || page == PAGE_VIBE_DETAIL;
}

static bool usage_page(page_id_t page)
{
    return page == PAGE_AI_USAGE || page == PAGE_AI_USAGE_DETAIL;
}

static void cloud_watch_page(page_id_t page)
{
    if (usage_page(page)) {
        home_hub_cloud_watch_usage();
    } else if (page == PAGE_VIBE_DEVICES) {
        home_hub_cloud_watch_devices();
    } else if (page == PAGE_VIBE_DETAIL) {
        home_hub_cloud_watch_device(s_vibe_selected.device_id);
    } else {
        home_hub_cloud_set_mode_idle();
    }
}

static void vibe_release_views(void)
{
    free(s_vibe_snapshots);
    s_vibe_snapshots = NULL;
}

static void copy_text(char *destination, size_t capacity, const char *source)
{
    if (capacity > 0) {
        snprintf(destination, capacity, "%s", source != NULL ? source : "");
    }
}

static const ai_usage_snapshot_t *ai_usage_current_snapshot(bool *store_locked)
{
    const ai_usage_snapshot_t *snapshot = ai_usage_store_snapshot_acquire();
    *store_locked = snapshot != NULL;
    return snapshot != NULL ? snapshot
                            : ai_usage_demo_snapshot(AI_USAGE_DEMO_EMPTY);
}

static void ai_usage_current_snapshot_release(bool store_locked)
{
    if (store_locked) {
        ai_usage_store_snapshot_release();
    }
}

static void ai_usage_track_metadata(void)
{
    ai_usage_store_metadata_t metadata = {0};
    ai_usage_store_get_metadata(&metadata);
    s_ai_snapshot_available = metadata.available;
    s_ai_snapshot_id = metadata.snapshot_id;
    s_ai_snapshot_crc = metadata.crc32;
}

static lv_obj_t *label_create(lv_obj_t *parent, const char *text,
                              const lv_font_t *font, uint32_t color)
{
    lv_obj_t *label = lv_label_create(parent);
    lv_label_set_text(label, text);
    lv_obj_set_style_text_font(label, font, 0);
    lv_obj_set_style_text_color(label, lv_color_hex(color), 0);
    return label;
}

static void style_panel(lv_obj_t *object, uint32_t color, int radius)
{
    lv_obj_remove_style_all(object);
    lv_obj_set_style_bg_color(object, lv_color_hex(color), 0);
    lv_obj_set_style_bg_opa(object, LV_OPA_COVER, 0);
    lv_obj_set_style_radius(object, radius, 0);
    lv_obj_set_style_border_width(object, 1, 0);
    lv_obj_set_style_border_color(object, lv_color_hex(0x314968), 0);
    lv_obj_clear_flag(object, LV_OBJ_FLAG_SCROLLABLE);
}

static void style_scroll_container(lv_obj_t *object)
{
    lv_obj_remove_style_all(object);
    /* An opaque flat backing lets LVGL stop redraw traversal here instead of
     * recomputing the full-screen software gradient for every drag frame. */
    lv_obj_set_style_bg_color(object, lv_color_hex(COLOR_SCROLL_BG), 0);
    lv_obj_set_style_bg_opa(object, LV_OPA_COVER, 0);
    lv_obj_set_scroll_dir(object, LV_DIR_VER);
    lv_obj_set_scrollbar_mode(object, LV_SCROLLBAR_MODE_AUTO);
    lv_obj_add_flag(object, LV_OBJ_FLAG_SCROLL_MOMENTUM);
    lv_obj_remove_flag(object, LV_OBJ_FLAG_SCROLL_ELASTIC);
}

static bool touch_is_pressed(void)
{
    lv_indev_t *touch = bsp_display_get_input_dev();
    return touch != NULL && lv_indev_get_state(touch) == LV_INDEV_STATE_PRESSED;
}

static uint32_t ai_status_color(ai_usage_status_t status)
{
    switch (status) {
    case AI_USAGE_STATUS_OK:
        return COLOR_GREEN;
    case AI_USAGE_STATUS_STALE:
    case AI_USAGE_STATUS_SIGN_IN:
        return COLOR_ORANGE;
    case AI_USAGE_STATUS_RATE_LIMITED:
    case AI_USAGE_STATUS_ERROR:
        return COLOR_RED;
    default:
        return COLOR_MUTED;
    }
}

static uint32_t ai_provider_color(size_t index)
{
    static const uint32_t colors[] = {COLOR_GREEN, COLOR_PURPLE, COLOR_CYAN,
                                      COLOR_BLUE, COLOR_ORANGE};
    return colors[index % (sizeof(colors) / sizeof(colors[0]))];
}

static bool ai_provider_is(const char *provider_id, const char *type_id)
{
    size_t type_len;

    if (provider_id == NULL || type_id == NULL) {
        return false;
    }
    if (strcmp(provider_id, type_id) == 0) {
        return true;
    }
    type_len = strlen(type_id);
    return strncmp(provider_id, type_id, type_len) == 0 && provider_id[type_len] == '.';
}

static uint32_t ai_provider_accent(const char *provider_id, size_t index)
{
    if (ai_provider_is(provider_id, "openai.codex")) {
        return 0x745CFF;
    }
    if (ai_provider_is(provider_id, "kimi.coding_plan")) {
        return COLOR_BLUE;
    }
    if (ai_provider_is(provider_id, "opencode.go")) {
        return 0x10B981;
    }
    if (ai_provider_is(provider_id, "xai.grok")) {
        return 0x111111;
    }
    if (ai_provider_is(provider_id, "ollama.cloud")) {
        return 0x334155;
    }
    if (ai_provider_is(provider_id, "deepseek.api")) {
        return 0x4D6BFE;
    }
    return ai_provider_color(index);
}

static lv_obj_t *icon_shape(lv_obj_t *parent, int x, int y, int width,
                            int height, uint32_t color, int radius,
                            int rotation)
{
    lv_obj_t *shape = lv_obj_create(parent);
    lv_obj_remove_style_all(shape);
    lv_obj_clear_flag(shape, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_pos(shape, x, y);
    lv_obj_set_size(shape, width, height);
    lv_obj_set_style_bg_color(shape, lv_color_hex(color), 0);
    lv_obj_set_style_bg_opa(shape, LV_OPA_COVER, 0);
    lv_obj_set_style_radius(shape, radius, 0);
    if (rotation != 0) {
        lv_obj_set_style_transform_pivot_x(shape, width / 2, 0);
        lv_obj_set_style_transform_pivot_y(shape, height / 2, 0);
        lv_obj_set_style_transform_rotation(shape, rotation, 0);
    }
    return shape;
}

static const lv_image_dsc_t *ai_provider_brand_icon(const char *provider_id)
{
    if (ai_provider_is(provider_id, "openai.codex")) {
        return &brand_icon_openai_codex_list;
    }
    if (ai_provider_is(provider_id, "kimi.coding_plan")) {
        return &brand_icon_kimi_coding_plan_list;
    }
    if (ai_provider_is(provider_id, "opencode.go")) {
        return &brand_icon_opencode_go_list;
    }
    if (ai_provider_is(provider_id, "xai.grok")) {
        return &brand_icon_xai_grok_list;
    }
    if (ai_provider_is(provider_id, "ollama.cloud")) {
        return &brand_icon_ollama_cloud_list;
    }
    if (ai_provider_is(provider_id, "deepseek.api")) {
        return &brand_icon_deepseek_api_list;
    }
    return NULL;
}

static lv_obj_t *ai_provider_icon_create(lv_obj_t *parent, const char *provider_id, uint32_t accent)
{
    const int size = 38;
    lv_obj_t *icon = lv_obj_create(parent);
    lv_obj_remove_style_all(icon);
    lv_obj_remove_flag(icon, LV_OBJ_FLAG_SCROLLABLE | LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(icon, size, size);

    /* 概览和详情均使用原尺寸徽标。 */
    const lv_image_dsc_t *brand = ai_provider_brand_icon(provider_id);
    if (brand != NULL) {
        lv_obj_t *image = lv_image_create(icon);
        lv_image_set_src(image, brand);
        lv_obj_center(image);
        lv_obj_clear_flag(image, LV_OBJ_FLAG_CLICKABLE);
        return icon;
    }

    const int center = size / 2;
    lv_obj_set_style_bg_color(icon, lv_color_hex(accent), 0);
    lv_obj_set_style_bg_opa(icon, LV_OPA_COVER, 0);
    lv_obj_set_style_radius(icon, 12, 0);
    icon_shape(icon, center - size / 16, size * 20 / 100,
               size / 8, size * 60 / 100, COLOR_TEXT,
               LV_RADIUS_CIRCLE, 0);
    icon_shape(icon, size * 20 / 100, center - size / 16,
               size * 60 / 100, size / 8, COLOR_TEXT,
               LV_RADIUS_CIRCLE, 0);
    icon_shape(icon, center - size / 20, center - size / 20,
               size / 10, size / 10, accent, LV_RADIUS_CIRCLE, 0);
    return icon;
}

static uint32_t ai_limit_color(const ai_usage_limit_t *limit)
{
    if (limit->tone != NULL) {
        if (strcmp(limit->tone, "danger") == 0) return COLOR_RED;
        if (strcmp(limit->tone, "warning") == 0) return COLOR_ORANGE;
        if (strcmp(limit->tone, "success") == 0) return COLOR_GREEN;
        return COLOR_MUTED;
    }
    if (limit->exceeded || limit->status == AI_USAGE_STATUS_RATE_LIMITED ||
        limit->status == AI_USAGE_STATUS_ERROR) {
        return COLOR_RED;
    }
    if (limit->status == AI_USAGE_STATUS_STALE ||
        limit->status == AI_USAGE_STATUS_SIGN_IN ||
        (limit->has_percent_remaining && limit->percent_remaining_bp <= 4000)) {
        return COLOR_ORANGE;
    }
    return COLOR_GREEN;
}

static void ai_usage_update_time(void)
{
    s_ai_time_known = ai_usage_store_current_time(&s_ai_now);
}

static void ai_usage_set_text(lv_obj_t *label, const char *text)
{
    if (strcmp(lv_label_get_text(label), text) != 0) {
        lv_label_set_text(label, text);
    }
}

static void ai_usage_bind_age(lv_obj_t *label, uint32_t updated)
{
    char text[64];
    ai_usage_format_age_short(text, sizeof(text), updated, s_ai_time_known, s_ai_now);
    lv_label_set_text(label, text);
    if (s_ai_age_count < sizeof(s_ai_age_labels) / sizeof(s_ai_age_labels[0])) {
        s_ai_age_labels[s_ai_age_count] = label;
        s_ai_age_epochs[s_ai_age_count++] = updated;
    }
}

static void ai_usage_refresh_time_labels(void)
{
    int64_t now = esp_timer_get_time();
    if (now - s_ai_clock_tick_us < 1000000) return;
    s_ai_clock_tick_us = now;
    ai_usage_update_time();
    char text[64];
    for (size_t i = 0; i < s_ai_age_count; ++i) {
        ai_usage_format_age_short(text, sizeof(text), s_ai_age_epochs[i], s_ai_time_known, s_ai_now);
        ai_usage_set_text(s_ai_age_labels[i], text);
    }
    for (size_t i = 0; i < s_ai_reset_count; ++i) {
        ai_usage_limit_t reset_window = {.has_reset_at = true, .reset_at = s_ai_reset_epochs[i]};
        ai_usage_format_reset(text, sizeof(text), &reset_window, s_ai_time_known, s_ai_now);
        ai_usage_set_text(s_ai_reset_labels[i], text);
    }
}

static void ai_progress_bar_create(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                   int32_t x, int32_t y, int32_t width)
{
    lv_obj_t *bar = lv_bar_create(parent);
    lv_obj_remove_style_all(bar);
    lv_obj_set_pos(bar, x, y);
    lv_obj_set_size(bar, width, 6);
    lv_bar_set_range(bar, 0, 10000);
    lv_bar_set_value(bar, limit->percent_remaining_bp, LV_ANIM_OFF);
    lv_obj_set_style_bg_color(bar, lv_color_hex(0x31445F), LV_PART_MAIN);
    lv_obj_set_style_bg_opa(bar, LV_OPA_COVER, LV_PART_MAIN);
    lv_obj_set_style_radius(bar, LV_RADIUS_CIRCLE, LV_PART_MAIN);
    lv_obj_set_style_bg_color(bar, lv_color_hex(ai_limit_color(limit)),
                              LV_PART_INDICATOR);
    lv_obj_set_style_bg_opa(bar, LV_OPA_COVER, LV_PART_INDICATOR);
    lv_obj_set_style_radius(bar, LV_RADIUS_CIRCLE, LV_PART_INDICATOR);
    lv_obj_clear_flag(bar, LV_OBJ_FLAG_CLICKABLE);
}

static lv_obj_t *screen_create(void)
{
    lv_obj_t *screen = lv_obj_create(NULL);
    lv_obj_remove_style_all(screen);
    lv_obj_clear_flag(screen, LV_OBJ_FLAG_SCROLLABLE);
    lv_obj_set_style_bg_color(screen, lv_color_hex(COLOR_BG_TOP), 0);
    lv_obj_set_style_bg_grad_color(screen, lv_color_hex(COLOR_BG_BOTTOM), 0);
    lv_obj_set_style_bg_grad_dir(screen, LV_GRAD_DIR_VER, 0);
    lv_obj_set_style_bg_opa(screen, LV_OPA_COVER, 0);
    return screen;
}

static void update_power_labels(void)
{
    power_status_t power;
    power_manager_get_status(&power);
    s_status_power_generation = power.generation;

    if (s_status_battery != NULL) {
        if (!power.available) {
            lv_label_set_text(s_status_battery, "BAT --");
        } else if (!power.battery_present) {
            lv_label_set_text(s_status_battery,
                              power.usb_present ? "USB" : "BAT --");
        } else if (power.charging) {
            lv_label_set_text_fmt(s_status_battery, LV_SYMBOL_CHARGE " %u%%",
                                  (unsigned)power.percent);
        } else {
            lv_label_set_text_fmt(s_status_battery, "%u%%",
                                  (unsigned)power.percent);
        }
    }
    if (s_quick_battery_title == NULL) {
        return;
    }

    if (!power.available) {
        lv_label_set_text(s_quick_battery_title, "Battery unavailable");
        lv_label_set_text(s_quick_battery_detail, "AXP2101 not detected");
    } else if (!power.battery_present) {
        lv_label_set_text(s_quick_battery_title,
                          power.usb_present ? "USB power" : "No battery");
        lv_label_set_text(s_quick_battery_detail,
                          power.usb_present ? "Powered through USB-C"
                                            : "Battery is not detected");
    } else {
        lv_label_set_text_fmt(s_quick_battery_title, "%u%%  %s",
                              (unsigned)power.percent,
                              power.charging ? "Charging"
                              : power.charge_complete ? "Charged"
                                                      : "On battery");
        if (power.voltage_mv > 0) {
            lv_label_set_text_fmt(s_quick_battery_detail, "%u.%02u V%s",
                                  (unsigned)(power.voltage_mv / 1000),
                                  (unsigned)((power.voltage_mv % 1000) / 10),
                                  power.usb_present ? "  -  USB-C connected" : "");
        } else {
            lv_label_set_text(s_quick_battery_detail,
                              power.usb_present ? "USB-C connected" : "Battery active");
        }
    }
    if (s_quick_battery_fill != NULL) {
        int width = power.battery_present ? (int)power.percent * 72 / 100 : 0;
        if (power.battery_present && width < 4) {
            width = 4;
        }
        lv_obj_set_width(s_quick_battery_fill, width);
        lv_obj_set_style_bg_color(
            s_quick_battery_fill,
            lv_color_hex(power.charging ? COLOR_GREEN
                         : power.percent <= 20 ? COLOR_RED : COLOR_CYAN), 0);
    }
}

static void update_status_bar(void)
{
    if (s_status_wifi == NULL && s_status_battery == NULL) {
        return;
    }

    update_power_labels();

    wm_wifi_status_t wifi;
    wireless_wifi_get_status(&wifi);
    if (wifi.generation == s_status_wifi_generation) {
        return;
    }
    s_status_wifi_generation = wifi.generation;
    if (s_status_wifi != NULL) {
        lv_label_set_text_fmt(s_status_wifi, "Wi-Fi %s",
                              wifi.connected ? "ON" : (wifi.enabled ? "~" : "OFF"));
    }
}

static void rotation_controls_sync(bool save_failed)
{
    bool enabled = screen_manager_get_auto_rotate();
    const char *detail = save_failed ? "Could not save. Try again." :
        !screen_manager_rotation_available() ? "Motion sensor unavailable" :
        enabled ? "Follows device orientation" : "Current direction locked";
    lv_obj_t *switches[] = {s_rotation_switch, s_quick_rotation_switch};
    lv_obj_t *labels[] = {s_rotation_detail, s_quick_rotation_detail};
    for (size_t i = 0; i < 2; ++i) {
        if (switches[i] != NULL) {
            if (enabled) {
                lv_obj_add_state(switches[i], LV_STATE_CHECKED);
            } else {
                lv_obj_remove_state(switches[i], LV_STATE_CHECKED);
            }
        }
        if (labels[i] != NULL) {
            lv_label_set_text(labels[i], detail);
        }
    }
}

static void rotation_switch_event(lv_event_t *event)
{
    bool enabled = lv_obj_has_state(lv_event_get_target_obj(event),
                                    LV_STATE_CHECKED);
    esp_err_t result = screen_manager_set_auto_rotate(enabled);
    rotation_controls_sync(result != ESP_OK);
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Auto rotation setting failed: %s", esp_err_to_name(result));
    }
}

static lv_obj_t *rotation_control_create(lv_obj_t *parent, int width,
                                         lv_obj_t **toggle, lv_obj_t **detail)
{
    lv_obj_t *row = lv_obj_create(parent);
    style_panel(row, COLOR_PANEL, 20);
    lv_obj_set_size(row, width, 76);
    lv_obj_t *title = label_create(row, "Auto-rotate",
                                    &lv_font_montserrat_20, COLOR_TEXT);
    lv_obj_set_pos(title, 17, 12);
    *detail = label_create(row, "", &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_set_pos(*detail, 17, 42);
    lv_obj_set_width(*detail, width - 106);
    *toggle = lv_switch_create(row);
    lv_obj_set_size(*toggle, 58, 32);
    lv_obj_align(*toggle, LV_ALIGN_RIGHT_MID, -17, 0);
    lv_obj_set_style_bg_color(*toggle, lv_color_hex(COLOR_GREEN),
                              LV_PART_INDICATOR | LV_STATE_CHECKED);
    lv_obj_add_event_cb(*toggle, rotation_switch_event, LV_EVENT_VALUE_CHANGED,
                        NULL);
    rotation_controls_sync(false);
    return row;
}

static void quick_panel_set_open(bool open)
{
    if (s_quick_panel == NULL || s_quick_panel_open == open) {
        return;
    }
    s_quick_panel_open = open;
    screen_manager_note_activity();
    if (!open) {
        lv_obj_add_flag(s_quick_panel, LV_OBJ_FLAG_HIDDEN);
        return;
    }
    update_power_labels();
    brightness_controls_sync(screen_manager_get_brightness(), NULL);
    rotation_controls_sync(false);
    lv_obj_remove_flag(s_quick_panel, LV_OBJ_FLAG_HIDDEN);
    lv_obj_set_y(s_quick_panel, -QUICK_PANEL_HEIGHT);
    lv_anim_t animation;
    lv_anim_init(&animation);
    lv_anim_set_var(&animation, s_quick_panel);
    lv_anim_set_values(&animation, -QUICK_PANEL_HEIGHT, 10);
    lv_anim_set_duration(&animation, 220);
    lv_anim_set_path_cb(&animation, lv_anim_path_ease_out);
    lv_anim_set_exec_cb(&animation, (lv_anim_exec_xcb_t)lv_obj_set_y);
    lv_anim_start(&animation);
}

static void quick_panel_toggle_event(lv_event_t *event)
{
    (void)event;
    quick_panel_set_open(!s_quick_panel_open);
}

static void quick_panel_gesture_event(lv_event_t *event)
{
    (void)event;
    lv_indev_t *indev = lv_indev_active();
    if (indev == NULL) {
        return;
    }
    lv_dir_t direction = lv_indev_get_gesture_dir(indev);
    if (direction == LV_DIR_TOP && s_quick_panel_open) {
        quick_panel_set_open(false);
        return;
    }
    if (direction == LV_DIR_BOTTOM && !s_quick_panel_open && s_touch_started_at_top) {
        quick_panel_set_open(true);
    }
}

static void quick_panel_create(lv_obj_t *screen)
{
    lv_obj_add_event_cb(screen, quick_panel_gesture_event, LV_EVENT_GESTURE,
                        NULL);

    s_quick_panel = lv_obj_create(lv_layer_top());
    style_panel(s_quick_panel, 0x111D30, 28);
    /* The overlay owns its swipe-to-dismiss gesture; the top layer has no handler. */
    lv_obj_remove_flag(s_quick_panel, LV_OBJ_FLAG_GESTURE_BUBBLE);
    lv_obj_set_size(s_quick_panel, 448, QUICK_PANEL_HEIGHT);
    lv_obj_align(s_quick_panel, LV_ALIGN_TOP_MID, 0, 10);
    lv_obj_set_style_border_color(s_quick_panel, lv_color_hex(0x3A5375), 0);
    lv_obj_set_style_shadow_width(s_quick_panel, 34, 0);
    lv_obj_set_style_shadow_color(s_quick_panel, lv_color_hex(0x000000), 0);
    lv_obj_set_style_shadow_opa(s_quick_panel, LV_OPA_50, 0);
    lv_obj_add_event_cb(s_quick_panel, quick_panel_gesture_event,
                        LV_EVENT_GESTURE, NULL);

    lv_obj_t *battery = lv_obj_create(s_quick_panel);
    lv_obj_remove_style_all(battery);
    lv_obj_set_size(battery, 84, 38);
    lv_obj_set_pos(battery, 22, 25);
    lv_obj_set_style_border_width(battery, 3, 0);
    lv_obj_set_style_border_color(battery, lv_color_hex(COLOR_TEXT), 0);
    lv_obj_set_style_border_opa(battery, LV_OPA_90, 0);
    lv_obj_set_style_radius(battery, 9, 0);
    lv_obj_clear_flag(battery, LV_OBJ_FLAG_CLICKABLE);
    s_quick_battery_fill = icon_shape(battery, 4, 4, 0, 24, COLOR_CYAN, 5, 0);
    icon_shape(s_quick_panel, 106, 36, 6, 16, COLOR_TEXT, 3, 0);

    s_quick_battery_title = label_create(s_quick_panel, "Battery",
                                          &lv_font_montserrat_20, COLOR_TEXT);
    lv_obj_set_pos(s_quick_battery_title, 128, 20);
    s_quick_battery_detail = label_create(s_quick_panel, "Reading AXP2101...",
                                           &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_set_pos(s_quick_battery_detail, 128, 48);

    lv_obj_t *divider = icon_shape(s_quick_panel, 22, 82, 404, 1,
                                   0x334762, 0, 0);
    lv_obj_set_style_bg_opa(divider, LV_OPA_70, 0);
    lv_obj_t *brightness = label_create(s_quick_panel, "Brightness",
                                        &lv_font_montserrat_18, COLOR_TEXT);
    lv_obj_set_pos(brightness, 22, 99);
    s_quick_brightness_value = label_create(s_quick_panel, "",
                                             &lv_font_montserrat_18, COLOR_CYAN);
    lv_label_set_text_fmt(s_quick_brightness_value, "%u%%",
                          (unsigned)screen_manager_get_brightness());
    lv_obj_align(s_quick_brightness_value, LV_ALIGN_TOP_RIGHT, -22, 98);

    lv_obj_t *slider = lv_slider_create(s_quick_panel);
    s_quick_brightness_slider = slider;
    lv_slider_set_range(slider, 10, 100);
    lv_slider_set_value(slider, screen_manager_get_brightness(), LV_ANIM_OFF);
    lv_obj_set_size(slider, 390, 17);
    lv_obj_set_pos(slider, 22, 142);
    lv_obj_set_style_bg_color(slider, lv_color_hex(0x31445F), LV_PART_MAIN);
    lv_obj_set_style_bg_color(slider, lv_color_hex(COLOR_CYAN),
                              LV_PART_INDICATOR);
    lv_obj_set_style_bg_color(slider, lv_color_hex(COLOR_TEXT), LV_PART_KNOB);
    lv_obj_set_style_pad_all(slider, 8, LV_PART_KNOB);
    lv_obj_add_event_cb(slider, brightness_preview_event,
                        LV_EVENT_VALUE_CHANGED, s_quick_brightness_value);
    lv_obj_add_event_cb(slider, brightness_save_event, LV_EVENT_RELEASED,
                        s_quick_brightness_value);

    lv_obj_t *rotation = rotation_control_create(
        s_quick_panel, 416, &s_quick_rotation_switch, &s_quick_rotation_detail);
    lv_obj_set_pos(rotation, 16, 178);

    lv_obj_t *handle = lv_button_create(s_quick_panel);
    lv_obj_remove_style_all(handle);
    lv_obj_set_size(handle, 150, 30);
    lv_obj_align(handle, LV_ALIGN_BOTTOM_MID, 0, 0);
    lv_obj_add_event_cb(handle, quick_panel_toggle_event, LV_EVENT_CLICKED, NULL);
    icon_shape(handle, 49, 13, 52, 4, COLOR_MUTED, LV_RADIUS_CIRCLE, 0);

    s_quick_panel_open = false;
    lv_obj_add_flag(s_quick_panel, LV_OBJ_FLAG_HIDDEN);
    update_power_labels();
}

static void home_indicator_event(lv_event_t *event)
{
    (void)event;
    if (s_page != PAGE_HOME) {
        navigate_to(PAGE_HOME, true);
    }
}

static void home_indicator_create(lv_obj_t *screen)
{
    lv_obj_t *target = lv_button_create(screen);
    lv_obj_remove_style_all(target);
    lv_obj_set_size(target, 180, 34);
    lv_obj_align(target, LV_ALIGN_BOTTOM_MID, 0, -3);
    lv_obj_set_style_bg_opa(target, LV_OPA_TRANSP, 0);
    lv_obj_add_event_cb(target, home_indicator_event, LV_EVENT_CLICKED, NULL);

    lv_obj_t *pill = lv_obj_create(target);
    lv_obj_remove_style_all(pill);
    lv_obj_clear_flag(pill, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(pill, 132, 5);
    lv_obj_align(pill, LV_ALIGN_BOTTOM_MID, 0, -9);
    lv_obj_set_style_bg_color(pill, lv_color_hex(COLOR_TEXT), 0);
    lv_obj_set_style_bg_opa(pill, LV_OPA_90, 0);
    lv_obj_set_style_radius(pill, LV_RADIUS_CIRCLE, 0);
}

static void status_bar_create(lv_obj_t *screen, bool show_home_indicator, bool always_on)
{
    s_status_wifi = label_create(screen, "Wi-Fi ~",
                                   &lv_font_montserrat_14, COLOR_MUTED);
    if (always_on) {
        lv_obj_align(s_status_wifi, LV_ALIGN_TOP_LEFT, SAFE_X, 16);
        lv_obj_t *awake = label_create(screen, "ALWAYS ON", &lv_font_montserrat_14, COLOR_GREEN);
        lv_obj_align(awake, LV_ALIGN_TOP_MID, 0, 16);
    } else {
        lv_obj_t *brand = label_create(screen, "HOME HUB", &lv_font_montserrat_14, COLOR_MUTED);
        lv_obj_align(brand, LV_ALIGN_TOP_LEFT, SAFE_X, 16);
        lv_obj_align(s_status_wifi, LV_ALIGN_TOP_MID, 32, 16);
    }
    s_status_battery = label_create(screen, "BAT --",
                                    &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_align(s_status_battery, LV_ALIGN_TOP_RIGHT, -SAFE_X, 16);

    lv_obj_t *status_target = lv_button_create(screen);
    lv_obj_remove_style_all(status_target);
    lv_obj_set_size(status_target, 480, always_on ? 36 : 52);
    lv_obj_align(status_target, LV_ALIGN_TOP_MID, 0, 0);
    lv_obj_set_style_bg_opa(status_target, LV_OPA_TRANSP, 0);
    lv_obj_add_event_cb(status_target, quick_panel_toggle_event,
                        LV_EVENT_CLICKED, NULL);
    lv_obj_add_event_cb(status_target, quick_panel_gesture_event,
                        LV_EVENT_GESTURE, NULL);
    update_status_bar();
    quick_panel_create(screen);
    if (show_home_indicator) {
        home_indicator_create(screen);
    }
}

static void navigation_event(lv_event_t *event)
{
    page_id_t target = (page_id_t)(uintptr_t)lv_event_get_user_data(event);
    ESP_LOGI(TAG, "Back to page %d", (int)target);
    navigate_to(target, true);
}

static void header_create(lv_obj_t *screen, const char *title, page_id_t back_page)
{
    status_bar_create(screen, true, false);

    lv_obj_t *back = lv_button_create(screen);
    lv_obj_remove_style_all(back);
    lv_obj_set_size(back, 96, 48);
    lv_obj_align(back, LV_ALIGN_TOP_LEFT, 20, 34);
    lv_obj_set_style_bg_opa(back, LV_OPA_TRANSP, 0);
    lv_obj_add_event_cb(back, navigation_event, LV_EVENT_CLICKED,
                        (void *)(uintptr_t)back_page);
    lv_obj_t *back_text = label_create(back, "< Back", &lv_font_montserrat_18,
                                       COLOR_BLUE);
    lv_obj_center(back_text);

    lv_obj_t *heading = label_create(screen, title, &lv_font_montserrat_26,
                                     COLOR_TEXT);
    lv_obj_align(heading, LV_ALIGN_TOP_MID, 0, 43);
}

static void navigate_to(page_id_t page, bool backward)
{
    screen_manager_note_activity();
    if (vibe_page(s_page) && !vibe_page(page)) {
        vibe_release_views();
    }
    cloud_watch_page(page);
    lv_obj_t *next = create_page(page);
    s_page = page;
    lv_screen_load_anim(next,
                        backward ? LV_SCR_LOAD_ANIM_MOVE_RIGHT
                                 : LV_SCR_LOAD_ANIM_MOVE_LEFT,
                        PAGE_TRANSITION_MS, 0, true);
}

static void app_navigation_event(lv_event_t *event)
{
    page_id_t target = (page_id_t)(uintptr_t)lv_event_get_user_data(event);
    ESP_LOGI(TAG, "Open page %d", (int)target);
    if (target == PAGE_ABOUT) {
        s_about_parent = s_page == PAGE_SETTINGS ? PAGE_SETTINGS : PAGE_HOME;
    } else if (target == PAGE_WIFI) {
        s_radio_parent = s_page;
    }
    navigate_to(target, false);
}

static lv_obj_t *app_icon_create(lv_obj_t *screen, int x, int y,
                                 const char *symbol, const char *name,
                                 uint32_t color, page_id_t page)
{
    lv_obj_t *button = lv_button_create(screen);
    lv_obj_remove_style_all(button);
    lv_obj_set_size(button, 104, 118);
    lv_obj_set_pos(button, x, y);
    lv_obj_set_style_bg_opa(button, LV_OPA_TRANSP, 0);
    lv_obj_add_event_cb(button, app_navigation_event, LV_EVENT_CLICKED,
                        (void *)(uintptr_t)page);

    lv_obj_t *icon = lv_obj_create(button);
    style_panel(icon, color, 23);
    /* 图标与文字共用整块应用按钮的触摸区域。 */
    lv_obj_remove_flag(icon, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(icon, 78, 78);
    lv_obj_align(icon, LV_ALIGN_TOP_MID, 0, 0);
    lv_obj_set_style_border_width(icon, 0, 0);

    if (page == PAGE_VIBE_DEVICES) {
        lv_obj_t *housing = icon_shape(icon, 23, 6, 32, 66, 0x0B1019, 13, 0);
        lv_obj_remove_flag(housing, LV_OBJ_FLAG_SCROLLABLE);
        const uint32_t colors[] = {COLOR_RED, VIBE_COLOR_YELLOW, COLOR_GREEN};
        for (size_t i = 0; i < sizeof(colors) / sizeof(colors[0]); ++i) {
            lv_obj_t *light = icon_shape(housing, 9, 7 + (int32_t)i * 19, 14, 14,
                                         colors[i], LV_RADIUS_CIRCLE, 0);
            lv_obj_remove_flag(light, LV_OBJ_FLAG_SCROLLABLE);
        }
    } else {
        lv_obj_t *letter = label_create(icon, symbol, &lv_font_montserrat_32, COLOR_TEXT);
        lv_obj_remove_flag(letter, LV_OBJ_FLAG_CLICKABLE);
        lv_obj_center(letter);
    }

    lv_obj_t *title = label_create(button, name, &lv_font_montserrat_16,
                                   COLOR_TEXT);
    lv_obj_remove_flag(title, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_align(title, LV_ALIGN_BOTTOM_MID, 0, 0);
    return button;
}

static lv_obj_t *home_page_create(void)
{
    lv_obj_t *screen = screen_create();
    status_bar_create(screen, true, false);

    lv_obj_t *greeting = label_create(screen, "EGGLEADER", &lv_font_montserrat_32,
                                      COLOR_TEXT);
    lv_obj_align(greeting, LV_ALIGN_TOP_LEFT, SAFE_X, 54);

    app_icon_create(screen, 96, 120, "AI", "AI Usage", COLOR_PURPLE,
                    PAGE_AI_USAGE);
    app_icon_create(screen, 280, 120, "", "Vibe Light", 0x1C2739,
                    PAGE_VIBE_DEVICES);
    app_icon_create(screen, 96, 282, "S", "Settings", 0x6B7280,
                    PAGE_SETTINGS);
    app_icon_create(screen, 280, 282, "B", "Buttons", COLOR_GREEN,
                    PAGE_BUTTONS);

    return screen;
}

static void unlock_event(lv_event_t *event)
{
    (void)event;
    if (screen_manager_get_state() != SCREEN_MANAGER_LOCKED ||
        esp_timer_get_time() - s_wake_time_us <
            (int64_t)WAKE_GUARD_MS * 1000) {
        return;
    }

    screen_manager_unlock();
    page_id_t target = s_lock_return_page;
    s_lock_return_page = PAGE_HOME;
    cloud_watch_page(target);
    lv_obj_t *next = create_page(target);
    s_page = target;
    lv_screen_load_anim(next, LV_SCR_LOAD_ANIM_FADE_IN, UNLOCK_FADE_MS, 0,
                        true);
}

static lv_obj_t *lock_page_create(void)
{
    lv_obj_t *screen = screen_create();
    lv_obj_add_flag(screen, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_add_event_cb(screen, unlock_event, LV_EVENT_CLICKED, NULL);

    lv_obj_t *lock = lv_obj_create(screen);
    style_panel(lock, 0x101C30, 32);
    lv_obj_clear_flag(lock, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(lock, CONTENT_WIDTH, 270);
    lv_obj_center(lock);
    lv_obj_set_style_border_color(lock, lv_color_hex(COLOR_PURPLE), 0);

    lv_obj_t *symbol = label_create(lock, "LOCKED",
                                    &lv_font_montserrat_32, COLOR_TEXT);
    lv_obj_align(symbol, LV_ALIGN_TOP_MID, 0, 54);
    lv_obj_t *title = label_create(lock, "Home Hub",
                                   &lv_font_montserrat_24, COLOR_CYAN);
    lv_obj_align(title, LV_ALIGN_CENTER, 0, -8);
    lv_obj_t *hint = label_create(lock, "Tap to unlock",
                                  &lv_font_montserrat_18, COLOR_MUTED);
    lv_obj_align(hint, LV_ALIGN_BOTTOM_MID, 0, -55);
    return screen;
}

static void show_lock_screen_and_off(void)
{
    if (s_page != PAGE_LOCK) {
        s_lock_return_page = vibe_page(s_page) || usage_page(s_page) ? s_page : PAGE_HOME;
        if (vibe_page(s_page)) {
            vibe_release_views();
        }
        lv_obj_t *lock = create_page(PAGE_LOCK);
        s_page = PAGE_LOCK;
        lv_screen_load_anim(lock, LV_SCR_LOAD_ANIM_NONE, 0, 0, true);
    }
    esp_err_t result = screen_manager_lock();
    if (screen_manager_get_state() == SCREEN_MANAGER_LOCKED) {
        s_wake_time_us = esp_timer_get_time();
    }
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Could not turn display off: %s",
                 esp_err_to_name(result));
    }
    lv_obj_invalidate(lv_screen_active());
}

static void wake_to_lock_screen(void)
{
    esp_err_t result = screen_manager_wake();
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Could not wake display: %s", esp_err_to_name(result));
        return;
    }
    s_wake_time_us = esp_timer_get_time();
    lv_obj_invalidate(lv_screen_active());
}

static lv_obj_t *settings_row_create(lv_obj_t *parent, const char *icon,
                                     const char *title, uint32_t color,
                                     page_id_t page, lv_obj_t **value_label)
{
    lv_obj_t *row = lv_obj_create(parent);
    style_panel(row, COLOR_PANEL, 18);
    lv_obj_set_size(row, CONTENT_WIDTH, 66);
    lv_obj_add_flag(row, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_add_event_cb(row, app_navigation_event, LV_EVENT_CLICKED,
                        (void *)(uintptr_t)page);

    lv_obj_t *icon_box = lv_obj_create(row);
    style_panel(icon_box, color, 10);
    /* Let taps on the icon reach the clickable settings row. */
    lv_obj_clear_flag(icon_box, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_style_border_width(icon_box, 0, 0);
    lv_obj_set_size(icon_box, 40, 40);
    lv_obj_align(icon_box, LV_ALIGN_LEFT_MID, 12, 0);
    lv_obj_t *icon_label = label_create(icon_box, icon, &lv_font_montserrat_20,
                                        COLOR_TEXT);
    lv_obj_center(icon_label);

    lv_obj_t *title_label = label_create(row, title, &lv_font_montserrat_20,
                                         COLOR_TEXT);
    lv_obj_align(title_label, LV_ALIGN_LEFT_MID, 66, 0);

    if (value_label != NULL) {
        *value_label = label_create(row, "...", &lv_font_montserrat_16,
                                    COLOR_MUTED);
        lv_obj_align(*value_label, LV_ALIGN_RIGHT_MID, -30, 0);
    }
    lv_obj_t *chevron = label_create(row, ">", &lv_font_montserrat_20,
                                     COLOR_MUTED);
    lv_obj_align(chevron, LV_ALIGN_RIGHT_MID, -12, 0);
    return row;
}

static void refresh_summary_labels(void)
{
    wm_wifi_status_t wifi;
    wireless_wifi_get_status(&wifi);
    if (wifi.generation == s_summary_wifi_generation) {
        return;
    }
    s_summary_wifi_generation = wifi.generation;

    const char *wifi_text = wifi.connected ? wifi.ssid
                            : wifi.connecting ? "Connecting"
                            : wifi.enabled ? "On" : "Off";

    if (s_settings_wifi_value != NULL) {
        lv_label_set_text(s_settings_wifi_value, wifi_text);
    }
    if (s_devices_wifi_value != NULL) {
        lv_label_set_text(s_devices_wifi_value, wifi_text);
    }
}

static const char *screen_timeout_label(uint32_t seconds)
{
    switch (seconds) {
    case 0:
        return "Never";
    case 30:
        return "30 sec";
    case 60:
        return "1 min";
    case 300:
        return "5 min";
    case 600:
        return "10 min";
    default:
        return "Custom";
    }
}

static void update_display_setting_value(void)
{
    if (s_settings_display_value != NULL) {
        lv_label_set_text_fmt(s_settings_display_value, "%u%%  •  %s",
                              (unsigned)screen_manager_get_brightness(),
                              screen_timeout_label(
                                  screen_manager_get_timeout_seconds()));
    }
}

static lv_obj_t *settings_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Settings", PAGE_HOME);

    lv_obj_t *list = lv_obj_create(screen);
    style_scroll_container(list);
    lv_obj_set_size(list, LIST_WIDTH, 352);
    lv_obj_align(list, LV_ALIGN_BOTTOM_MID, 0, -24);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_all(list, 7, 0);
    lv_obj_set_style_pad_row(list, 10, 0);

    settings_row_create(list, "W", "Wi-Fi", COLOR_BLUE, PAGE_WIFI,
                        &s_settings_wifi_value);
    settings_row_create(list, "D", "Display & Lock", COLOR_PURPLE,
                        PAGE_DISPLAY, &s_settings_display_value);
    settings_row_create(list, "i", "About This Device", COLOR_ORANGE,
                        PAGE_ABOUT, NULL);

    refresh_summary_labels();
    update_display_setting_value();
    return screen;
}

static void brightness_controls_sync(uint8_t brightness, lv_obj_t *active_slider)
{
    lv_obj_t *labels[] = {s_brightness_value_label, s_quick_brightness_value};
    lv_obj_t *sliders[] = {s_brightness_slider, s_quick_brightness_slider};
    for (size_t i = 0; i < 2; ++i) {
        if (labels[i] != NULL) {
            lv_label_set_text_fmt(labels[i], "%u%%", (unsigned)brightness);
        }
        if (sliders[i] != NULL && sliders[i] != active_slider) {
            lv_slider_set_value(sliders[i], brightness, LV_ANIM_OFF);
        }
    }
    update_display_setting_value();
}

static void brightness_adjust_from_button(int delta)
{
    screen_manager_note_activity();
    int current = screen_manager_get_brightness();
    int next = current + delta;
    if (next < 10) {
        next = 10;
    } else if (next > 100) {
        next = 100;
    }
    /* One debounced press is one step; do not write NVS again at a limit. */
    if (next != current) {
        esp_err_t result = screen_manager_set_brightness((uint8_t)next);
        if (result != ESP_OK) {
            ESP_LOGW(TAG, "Button brightness adjustment failed: %s",
                     esp_err_to_name(result));
        }
    }
    brightness_controls_sync(screen_manager_get_brightness(), NULL);
}

static void brightness_preview_event(lv_event_t *event)
{
    lv_obj_t *slider = lv_event_get_target_obj(event);
    uint8_t brightness = (uint8_t)lv_slider_get_value(slider);
    screen_manager_note_activity();
    brightness_controls_sync(brightness, slider);
    int64_t now_us = esp_timer_get_time();
    if (now_us - s_brightness_preview_time_us <
        (int64_t)BRIGHTNESS_PREVIEW_MS * 1000) {
        return;
    }
    s_brightness_preview_time_us = now_us;
    esp_err_t result = screen_manager_preview_brightness(brightness);
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Brightness preview failed: %s",
                 esp_err_to_name(result));
    }
}

static void brightness_save_event(lv_event_t *event)
{
    lv_obj_t *slider = lv_event_get_target_obj(event);
    uint8_t brightness = (uint8_t)lv_slider_get_value(slider);
    s_brightness_preview_time_us = esp_timer_get_time();
    esp_err_t result = screen_manager_set_brightness(brightness);
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Brightness save failed: %s", esp_err_to_name(result));
    }
    brightness_controls_sync(screen_manager_get_brightness(), NULL);
}

static uint16_t timeout_option_index(uint32_t seconds)
{
    static const uint32_t values[] = {30, 60, 300, 600, 0};
    for (uint16_t i = 0; i < sizeof(values) / sizeof(values[0]); ++i) {
        if (values[i] == seconds) {
            return i;
        }
    }
    return 1;
}

static void timeout_selection_event(lv_event_t *event)
{
    static const uint32_t values[] = {30, 60, 300, 600, 0};
    lv_obj_t *dropdown = lv_event_get_target_obj(event);
    uint16_t selected = lv_dropdown_get_selected(dropdown);
    if (selected >= sizeof(values) / sizeof(values[0])) {
        return;
    }
    esp_err_t result = screen_manager_set_timeout_seconds(values[selected]);
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Screen timeout save failed: %s",
                 esp_err_to_name(result));
    }
}

static lv_obj_t *display_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Display & Lock", PAGE_SETTINGS);

    lv_obj_t *brightness_card = lv_obj_create(screen);
    style_panel(brightness_card, COLOR_PANEL, 20);
    lv_obj_set_size(brightness_card, CONTENT_WIDTH, 102);
    lv_obj_align(brightness_card, LV_ALIGN_TOP_MID, 0, 92);
    lv_obj_t *brightness_title = label_create(
        brightness_card, "Brightness", &lv_font_montserrat_20, COLOR_TEXT);
    lv_obj_align(brightness_title, LV_ALIGN_TOP_LEFT, 17, 14);
    s_brightness_value_label = label_create(
        brightness_card, "", &lv_font_montserrat_18, COLOR_CYAN);
    lv_label_set_text_fmt(s_brightness_value_label, "%u%%",
                          (unsigned)screen_manager_get_brightness());
    lv_obj_align(s_brightness_value_label, LV_ALIGN_TOP_RIGHT, -17, 15);

    lv_obj_t *slider = lv_slider_create(brightness_card);
    s_brightness_slider = slider;
    lv_slider_set_range(slider, 10, 100);
    lv_slider_set_value(slider, screen_manager_get_brightness(), LV_ANIM_OFF);
    lv_obj_set_size(slider, 374, 18);
    lv_obj_align(slider, LV_ALIGN_BOTTOM_MID, 0, -23);
    lv_obj_set_style_bg_color(slider, lv_color_hex(0x31445F), LV_PART_MAIN);
    lv_obj_set_style_bg_color(slider, lv_color_hex(COLOR_CYAN),
                              LV_PART_INDICATOR);
    lv_obj_set_style_bg_color(slider, lv_color_hex(COLOR_TEXT), LV_PART_KNOB);
    lv_obj_set_style_pad_all(slider, 8, LV_PART_KNOB);
    lv_obj_add_event_cb(slider, brightness_preview_event,
                        LV_EVENT_VALUE_CHANGED, NULL);
    lv_obj_add_event_cb(slider, brightness_save_event, LV_EVENT_RELEASED, NULL);

    lv_obj_t *rotation = rotation_control_create(
        screen, CONTENT_WIDTH, &s_rotation_switch, &s_rotation_detail);
    lv_obj_align(rotation, LV_ALIGN_TOP_MID, 0, 204);

    lv_obj_t *timeout_card = lv_obj_create(screen);
    style_panel(timeout_card, COLOR_PANEL, 20);
    lv_obj_set_size(timeout_card, CONTENT_WIDTH, 108);
    lv_obj_align(timeout_card, LV_ALIGN_TOP_MID, 0, 290);
    lv_obj_t *timeout_title = label_create(
        timeout_card, "Turn off on battery after", &lv_font_montserrat_20,
        COLOR_TEXT);
    lv_obj_align(timeout_title, LV_ALIGN_TOP_LEFT, 17, 14);

    lv_obj_t *dropdown = lv_dropdown_create(timeout_card);
    lv_dropdown_set_options(dropdown,
                            "30 seconds\n1 minute\n5 minutes\n10 minutes\nNever");
    lv_dropdown_set_selected(
        dropdown, timeout_option_index(screen_manager_get_timeout_seconds()));
    lv_obj_set_size(dropdown, 374, 46);
    lv_obj_align(dropdown, LV_ALIGN_BOTTOM_MID, 0, -13);
    lv_obj_set_style_text_font(dropdown, &lv_font_montserrat_18, 0);
    lv_obj_set_style_radius(dropdown, 13, 0);
    lv_obj_add_event_cb(dropdown, timeout_selection_event,
                        LV_EVENT_VALUE_CHANGED, NULL);

    lv_obj_t *hint = label_create(
        screen,
        "Left -10% / Right +10% brightness.\nMiddle: tap to lock / hold 6s to power off.",
        &lv_font_montserrat_14, COLOR_MUTED);
    lv_label_set_long_mode(hint, LV_LABEL_LONG_WRAP);
    lv_obj_set_width(hint, CONTENT_WIDTH);
    lv_obj_set_style_text_align(hint, LV_TEXT_ALIGN_CENTER, 0);
    lv_obj_align(hint, LV_ALIGN_BOTTOM_MID, 0, -42);
    return screen;
}

static lv_obj_t *devices_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Devices", PAGE_HOME);

    lv_obj_t *hero = lv_obj_create(screen);
    style_panel(hero, 0x17345A, 24);
    lv_obj_set_size(hero, CONTENT_WIDTH, 88);
    lv_obj_align(hero, LV_ALIGN_TOP_MID, 0, 90);
    lv_obj_t *hero_title = label_create(hero, "Your connected home",
                                        &lv_font_montserrat_22, COLOR_TEXT);
    lv_obj_align(hero_title, LV_ALIGN_TOP_LEFT, 18, 14);
    lv_obj_t *hero_hint = label_create(hero, "Manage Wi-Fi connections",
                                       &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_align(hero_hint, LV_ALIGN_BOTTOM_LEFT, 18, -14);

    lv_obj_t *list = lv_obj_create(screen);
    style_scroll_container(list);
    lv_obj_set_size(list, LIST_WIDTH, 225);
    lv_obj_align(list, LV_ALIGN_TOP_MID, 0, 190);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_all(list, 7, 0);
    lv_obj_set_style_pad_row(list, 10, 0);

    settings_row_create(list, "W", "Wi-Fi devices", COLOR_BLUE, PAGE_WIFI,
                        &s_devices_wifi_value);
    refresh_summary_labels();
    return screen;
}

static void wifi_switch_event(lv_event_t *event)
{
    lv_obj_t *toggle = lv_event_get_target_obj(event);
    wireless_wifi_set_enabled(lv_obj_has_state(toggle, LV_STATE_CHECKED));
}

static void wifi_scan_event(lv_event_t *event)
{
    (void)event;
    wireless_wifi_scan();
}

static void wifi_disconnect_event(lv_event_t *event)
{
    (void)event;
    wireless_wifi_disconnect();
}

static void wifi_network_event(lv_event_t *event)
{
    wm_wifi_network_t *network = lv_event_get_user_data(event);
    copy_text(s_selected_ssid, sizeof(s_selected_ssid), network->ssid);
    s_selected_wifi_secured = network->secured;
    if (network->secured) {
        navigate_to(PAGE_WIFI_JOIN, false);
    } else {
        wireless_wifi_connect(network->ssid, "");
        refresh_wifi_page();
    }
}

static lv_obj_t *radio_control_card(lv_obj_t *screen, const char *name,
                                    lv_obj_t **status_label,
                                    lv_obj_t **toggle)
{
    lv_obj_t *card = lv_obj_create(screen);
    style_panel(card, COLOR_PANEL, 20);
    lv_obj_set_size(card, CONTENT_WIDTH, 72);
    lv_obj_align(card, LV_ALIGN_TOP_MID, 0, 84);

    lv_obj_t *name_label = label_create(card, name, &lv_font_montserrat_20,
                                        COLOR_TEXT);
    lv_obj_align(name_label, LV_ALIGN_TOP_LEFT, 17, 11);
    *status_label = label_create(card, "Starting...", &lv_font_montserrat_14,
                                 COLOR_MUTED);
    lv_obj_align(*status_label, LV_ALIGN_BOTTOM_LEFT, 17, -10);

    *toggle = lv_switch_create(card);
    lv_obj_set_size(*toggle, 56, 30);
    lv_obj_align(*toggle, LV_ALIGN_RIGHT_MID, -15, 0);
    lv_obj_set_style_bg_color(*toggle, lv_color_hex(COLOR_GREEN),
                              LV_PART_INDICATOR | LV_STATE_CHECKED);
    return card;
}

static lv_obj_t *action_button_create(lv_obj_t *screen, const char *text,
                                      lv_event_cb_t callback,
                                      lv_obj_t **text_label)
{
    lv_obj_t *button = lv_button_create(screen);
    style_panel(button, COLOR_PANEL_LIGHT, 18);
    lv_obj_set_size(button, CONTENT_WIDTH, 48);
    lv_obj_align(button, LV_ALIGN_TOP_MID, 0, 166);
    lv_obj_add_event_cb(button, callback, LV_EVENT_CLICKED, NULL);
    lv_obj_t *label = label_create(button, text, &lv_font_montserrat_18,
                                   COLOR_BLUE);
    lv_obj_center(label);
    if (text_label != NULL) {
        *text_label = label;
    }
    return button;
}

static lv_obj_t *result_list_create(lv_obj_t *screen)
{
    lv_obj_t *list = lv_obj_create(screen);
    style_scroll_container(list);
    lv_obj_set_size(list, LIST_WIDTH, 236);
    lv_obj_align(list, LV_ALIGN_BOTTOM_MID, 0, -SAFE_BOTTOM);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_all(list, 7, 0);
    lv_obj_set_style_pad_row(list, 8, 0);
    return list;
}

static lv_obj_t *wifi_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Wi-Fi", s_radio_parent);
    radio_control_card(screen, "2.4 GHz Wi-Fi", &s_wifi_status_label,
                       &s_wifi_switch);

    wm_wifi_status_t status;
    wireless_wifi_get_status(&status);
    if (status.enabled) {
        lv_obj_add_state(s_wifi_switch, LV_STATE_CHECKED);
    }
    lv_obj_add_event_cb(s_wifi_switch, wifi_switch_event,
                        LV_EVENT_VALUE_CHANGED, NULL);

    action_button_create(screen, "Scan for networks", wifi_scan_event,
                         &s_wifi_scan_label);
    s_wifi_list = result_list_create(screen);
    s_wifi_generation = UINT32_MAX;
    refresh_wifi_page();
    return screen;
}

static void add_empty_result(lv_obj_t *list, const char *message)
{
    lv_obj_t *empty = label_create(list, message, &lv_font_montserrat_16,
                                   COLOR_MUTED);
    lv_obj_set_width(empty, 410);
    lv_obj_set_style_text_align(empty, LV_TEXT_ALIGN_CENTER, 0);
}

static void refresh_wifi_page(void)
{
    if (s_wifi_list == NULL) {
        return;
    }

    wm_wifi_status_t status;
    wireless_wifi_get_status(&status);
    if (status.generation == s_wifi_generation) {
        return;
    }
    s_wifi_generation = status.generation;

    if (!status.enabled) {
        lv_label_set_text(s_wifi_status_label, "Off");
        lv_label_set_text(s_wifi_scan_label, "Turn on Wi-Fi to scan");
    } else if (status.connected) {
        lv_label_set_text_fmt(s_wifi_status_label, "%s  •  %s",
                              status.ssid, status.ip);
        lv_label_set_text(s_wifi_scan_label, "Disconnect");
    } else if (status.connecting) {
        lv_label_set_text_fmt(s_wifi_status_label, "Connecting to %s...",
                              status.ssid);
        lv_label_set_text(s_wifi_scan_label, "Connecting...");
    } else if (status.scanning) {
        lv_label_set_text(s_wifi_status_label, "Searching nearby networks...");
        lv_label_set_text(s_wifi_scan_label, "Scanning...");
    } else if (status.disconnect_reason != 0) {
        lv_label_set_text_fmt(s_wifi_status_label, "Connection failed (%u)",
                              status.disconnect_reason);
        lv_label_set_text(s_wifi_scan_label, "Scan again");
    } else {
        lv_label_set_text(s_wifi_status_label, "Not connected");
        lv_label_set_text(s_wifi_scan_label, "Scan for networks");
    }

    lv_obj_t *action = lv_obj_get_parent(s_wifi_scan_label);
    lv_obj_remove_event_cb(action, wifi_scan_event);
    lv_obj_remove_event_cb(action, wifi_disconnect_event);
    lv_obj_add_event_cb(action,
                        status.connected ? wifi_disconnect_event : wifi_scan_event,
                        LV_EVENT_CLICKED, NULL);

    int32_t previous_scroll_y = lv_obj_get_scroll_y(s_wifi_list);
    lv_obj_clean(s_wifi_list);
    if (!status.enabled) {
        add_empty_result(s_wifi_list, "Wi-Fi is turned off");
        return;
    }

    size_t count = wireless_wifi_get_networks(s_wifi_rows, WM_MAX_WIFI_NETWORKS);
    if (count == 0) {
        add_empty_result(s_wifi_list,
                         status.scanning ? "Scanning..." : "No networks found");
        return;
    }

    for (size_t i = 0; i < count; ++i) {
        lv_obj_t *row = lv_obj_create(s_wifi_list);
        style_panel(row, COLOR_PANEL, 16);
        lv_obj_set_size(row, CONTENT_WIDTH, 58);
        lv_obj_add_flag(row, LV_OBJ_FLAG_CLICKABLE);
        lv_obj_add_event_cb(row, wifi_network_event, LV_EVENT_CLICKED,
                            &s_wifi_rows[i]);

        lv_obj_t *name = label_create(row, s_wifi_rows[i].ssid,
                                      &lv_font_montserrat_18, COLOR_TEXT);
        lv_obj_align(name, LV_ALIGN_LEFT_MID, 14, -9);
        lv_obj_t *detail = label_create(row, "", &lv_font_montserrat_14,
                                        COLOR_MUTED);
        lv_label_set_text_fmt(detail, "CH %u  •  %d dBm",
                              s_wifi_rows[i].channel, s_wifi_rows[i].rssi);
        lv_obj_align(detail, LV_ALIGN_LEFT_MID, 14, 13);

        const char *right = status.connected &&
                                    strcmp(status.ssid, s_wifi_rows[i].ssid) == 0
                                ? "Connected"
                                : (s_wifi_rows[i].secured ? "Locked  >" : "Open  >");
        lv_obj_t *security = label_create(row, right, &lv_font_montserrat_14,
                                          status.connected ? COLOR_GREEN : COLOR_MUTED);
        lv_obj_align(security, LV_ALIGN_RIGHT_MID, -13, 0);
    }
    lv_obj_update_layout(s_wifi_list);
    lv_obj_scroll_to_y(s_wifi_list, previous_scroll_y, LV_ANIM_OFF);
}

static void join_connect_event(lv_event_t *event)
{
    (void)event;
    const char *password = lv_textarea_get_text(s_password_area);
    if (s_selected_wifi_secured && strlen(password) < 8) {
        lv_label_set_text(s_join_error, "Password must contain at least 8 characters");
        return;
    }
    esp_err_t result = wireless_wifi_connect(s_selected_ssid, password);
    if (result != ESP_OK) {
        lv_label_set_text_fmt(s_join_error, "Could not start: %s",
                              esp_err_to_name(result));
        return;
    }
    navigate_to(PAGE_WIFI, true);
}

static lv_obj_t *wifi_join_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Join Network", PAGE_WIFI);

    lv_obj_t *ssid = label_create(screen, s_selected_ssid,
                                  &lv_font_montserrat_22, COLOR_TEXT);
    lv_obj_align(ssid, LV_ALIGN_TOP_LEFT, SAFE_X, 91);

    s_password_area = lv_textarea_create(screen);
    lv_obj_set_size(s_password_area, CONTENT_WIDTH, 54);
    lv_obj_align(s_password_area, LV_ALIGN_TOP_MID, 0, 122);
    lv_textarea_set_one_line(s_password_area, true);
    lv_textarea_set_password_mode(s_password_area, true);
    lv_textarea_set_placeholder_text(s_password_area, "Wi-Fi password");
    lv_obj_set_style_text_font(s_password_area, &lv_font_montserrat_18, 0);
    lv_obj_set_style_radius(s_password_area, 14, 0);

    lv_obj_t *join = lv_button_create(screen);
    style_panel(join, COLOR_BLUE, 14);
    lv_obj_set_style_border_width(join, 0, 0);
    lv_obj_set_size(join, 104, 42);
    lv_obj_align(join, LV_ALIGN_TOP_RIGHT, -SAFE_X, 185);
    lv_obj_add_event_cb(join, join_connect_event, LV_EVENT_CLICKED, NULL);
    lv_obj_t *join_text = label_create(join, "Connect",
                                       &lv_font_montserrat_16, COLOR_TEXT);
    lv_obj_center(join_text);

    s_join_error = label_create(screen, "Password is stored in ESP32 NVS",
                                &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_align(s_join_error, LV_ALIGN_TOP_LEFT, SAFE_X + 1, 198);

    lv_obj_t *keyboard = lv_keyboard_create(screen);
    lv_obj_set_size(keyboard, CONTENT_WIDTH, 214);
    lv_obj_align(keyboard, LV_ALIGN_BOTTOM_MID, 0, -24);
    lv_obj_set_style_text_font(keyboard, &lv_font_montserrat_16, 0);
    lv_keyboard_set_textarea(keyboard, s_password_area);
    return screen;
}

static bool button_pressed(const button_state_t *button, int level)
{
    return button->active_low ? level == 0 : level != 0;
}

static void update_button_card(button_state_t *button, bool pressed)
{
    if (button->card == NULL || button->state_label == NULL) {
        return;
    }
    lv_obj_set_style_bg_color(button->card,
                              lv_color_hex(pressed ? button->color : COLOR_PANEL), 0);
    lv_obj_set_style_border_color(button->card, lv_color_hex(button->color), 0);
    lv_obj_set_style_border_width(button->card, pressed ? 3 : 1, 0);
    lv_label_set_text(button->state_label, pressed ? "PRESSED" : "released");
    lv_obj_set_style_text_color(button->state_label,
                                lv_color_hex(pressed ? COLOR_TEXT : COLOR_MUTED), 0);
}

static void button_timer_callback(lv_timer_t *timer)
{
    (void)timer;
    for (size_t i = 0; i < 3; ++i) {
        button_state_t *button = &s_buttons[i];
        int level = gpio_get_level(button->gpio);
        if (level != button->candidate_level) {
            button->candidate_level = level;
            button->candidate_ms = 0;
            continue;
        }
        if (level == button->stable_level) {
            continue;
        }
        button->candidate_ms += BUTTON_POLL_MS;
        if (button->candidate_ms < BUTTON_DEBOUNCE_MS) {
            continue;
        }
        button->stable_level = level;
        bool pressed = button_pressed(button, level);
        update_button_card(button, pressed);
        if (i == 1 && !pressed && s_middle_press_started_us != 0) {
            int64_t held_us = esp_timer_get_time() - s_middle_press_started_us;
            /* Clear before locking: the sleep call consumes the next wake
             * press and release before returning to this timer. */
            s_middle_press_started_us = 0;
            screen_manager_note_activity();
            if (held_us < (int64_t)MIDDLE_SHORT_PRESS_MS * 1000) {
                show_lock_screen_and_off();
            }
        }
        if (pressed) {
            screen_manager_state_t screen_state =
                screen_manager_get_state();
            if (i == 1) {
                if (screen_state == SCREEN_MANAGER_OFF) {
                    s_middle_press_started_us = 0;
                    wake_to_lock_screen();
                } else {
                    /* Decide a short press only on release. The AXP2101
                     * handles a continuous 6 s hold without entering sleep. */
                    s_middle_press_started_us = esp_timer_get_time();
                    screen_manager_note_activity();
                }
            } else if (screen_state == SCREEN_MANAGER_OFF) {
                wake_to_lock_screen();
            } else {
                brightness_adjust_from_button(i == 0 ? -BRIGHTNESS_BUTTON_STEP
                                                     : BRIGHTNESS_BUTTON_STEP);
            }
            ++s_button_event_count;
            if (s_button_last_label != NULL) {
                lv_label_set_text_fmt(s_button_last_label,
                                      "Last: %s / %s  •  #%" PRIu32,
                                      button->position, button->function,
                                      s_button_event_count);
            }
        }
        ESP_LOGI(TAG, "%s/%s GPIO%d -> %s", button->position, button->function,
                 button->gpio, pressed ? "PRESSED" : "RELEASED");
    }
}

static lv_obj_t *buttons_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "Button Lab", PAGE_HOME);

    s_button_last_label = label_create(screen, "Press a hardware key",
                                       &lv_font_montserrat_16, COLOR_MUTED);
    lv_obj_align(s_button_last_label, LV_ALIGN_TOP_MID, 0, 84);

    for (size_t i = 0; i < 3; ++i) {
        button_state_t *button = &s_buttons[i];
        button->card = lv_obj_create(screen);
        style_panel(button->card, COLOR_PANEL, 20);
        lv_obj_set_size(button->card, CONTENT_WIDTH, 88);
        lv_obj_align(button->card, LV_ALIGN_TOP_MID, 0, 116 + (int)i * 98);

        lv_obj_t *position = label_create(button->card, button->position,
                                          &lv_font_montserrat_18, COLOR_TEXT);
        lv_obj_align(position, LV_ALIGN_TOP_LEFT, 16, 13);
        lv_obj_t *function = label_create(button->card, button->function,
                                          &lv_font_montserrat_20, button->color);
        lv_obj_align(function, LV_ALIGN_BOTTOM_LEFT, 16, -12);
        lv_obj_t *pin = label_create(button->card, button->pin,
                                     &lv_font_montserrat_14, COLOR_MUTED);
        lv_obj_align(pin, LV_ALIGN_BOTTOM_LEFT, 135, -15);
        button->state_label = label_create(button->card, "released",
                                           &lv_font_montserrat_18, COLOR_MUTED);
        lv_obj_align(button->state_label, LV_ALIGN_RIGHT_MID, -16, 0);
        update_button_card(button, button_pressed(button, button->stable_level));
    }
    return screen;
}

static void ai_usage_refresh_feedback(void)
{
    ai_usage_refresh_state_t state;
    home_hub_cloud_get_refresh_state(&state);
    const char *text = ai_usage_refresh_text(state.phase);
    const char *connection = "";
    switch (home_hub_cloud_connection()) {
    case CLOUD_CONN_UNCONFIGURED: connection = "请先配置云端访问"; break;
    case CLOUD_CONN_NO_WIFI: connection = "云端离线"; break;
    case CLOUD_CONN_ERROR: connection = "请检查网页控制台"; break;
    case CLOUD_CONN_RECONNECTING: connection = "正在重连云端..."; break;
    case CLOUD_CONN_CONNECTING:
        if (!s_ai_snapshot_available) connection = "正在同步云端...";
        break;
    case CLOUD_CONN_LIVE: break;
    }
    if (s_ai_overview_refresh_label != NULL) {
        const char *summary = connection[0] != '\0' ? connection : s_ai_overview_summary;
        ai_usage_set_text(s_ai_overview_refresh_label, text[0] != '\0' ? text : summary);
    }
    if (s_ai_detail_refresh_label != NULL) {
        bool applies = state.target.provider_id[0] == '\0' ||
            (strcmp(state.target.provider_id, s_ai_selection.provider_id) == 0 &&
             strcmp(state.target.account_id, s_ai_selection.account_id) == 0);
        if (applies && text[0] != '\0') {
            ai_usage_set_text(s_ai_detail_refresh_label, text);
        } else if (connection[0] != '\0') {
            ai_usage_set_text(s_ai_detail_refresh_label, connection);
        } else {
            char age[64];
            ai_usage_format_age(age, sizeof(age), s_ai_detail_updated_at, s_ai_time_known, s_ai_now);
            ai_usage_set_text(s_ai_detail_refresh_label, age);
        }
    }
}

static bool ai_usage_refresh_busy(void)
{
    ai_usage_refresh_state_t state;
    home_hub_cloud_get_refresh_state(&state);
    return ai_usage_refresh_active(&state);
}

static void ai_usage_identity_free(lv_event_t *event)
{
    lv_free(lv_event_get_user_data(event));
}

static void ai_usage_detail_event(lv_event_t *event)
{
    const ai_usage_selection_t *identity = lv_event_get_user_data(event);
    if (identity == NULL) return;
    s_ai_selection = *identity;
    navigate_to(PAGE_AI_USAGE_DETAIL, false);
}

static void ai_usage_refresh_event(lv_event_t *event)
{
    (void)event;
    if (ai_usage_refresh_busy()) return;
    screen_manager_note_activity();
    home_hub_cloud_request_usage_refresh(NULL, NULL);
    ai_usage_refresh_feedback();
}

static void ai_usage_detail_refresh_event(lv_event_t *event)
{
    (void)event;
    if (ai_usage_refresh_busy()) return;
    screen_manager_note_activity();
    home_hub_cloud_request_usage_refresh(s_ai_selection.provider_id, s_ai_selection.account_id);
    ai_usage_refresh_feedback();
}

static lv_obj_t *ai_usage_line(lv_obj_t *parent, const char *text,
                               const lv_font_t *font, uint32_t color, int32_t width)
{
    lv_obj_t *label = label_create(parent, text, font, color);
    lv_obj_set_size(label, width, lv_font_get_line_height(font));
    lv_label_set_long_mode(label, LV_LABEL_LONG_DOT);
    return label;
}

static lv_obj_t *ai_usage_header_create(lv_obj_t *screen, int32_t height,
                                        int32_t back_size, page_id_t back_page)
{
    lv_obj_t *header = lv_obj_create(screen);
    lv_obj_remove_style_all(header);
    lv_obj_remove_flag(header, LV_OBJ_FLAG_SCROLLABLE | LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(header, CONTENT_WIDTH, height);
    lv_obj_set_pos(header, SAFE_X, AI_HEADER_TOP);

    lv_obj_t *back = lv_button_create(header);
    style_panel(back, COLOR_PANEL_LIGHT, 12);
    lv_obj_set_size(back, back_size, back_size);
    lv_obj_align(back, LV_ALIGN_LEFT_MID, 0, 0);
    lv_obj_add_event_cb(back, navigation_event, LV_EVENT_CLICKED, (void *)(uintptr_t)back_page);
    lv_obj_t *arrow = label_create(back, "<", home_hub_font_20(), COLOR_TEXT);
    lv_obj_center(arrow);
    return header;
}

static lv_obj_t *ai_usage_list_create(lv_obj_t *screen, int32_t top, int32_t gap)
{
    lv_obj_t *list = lv_obj_create(screen);
    s_ai_usage_list = list;
    style_scroll_container(list);
    lv_obj_set_size(list, CONTENT_WIDTH, AI_LIST_BOTTOM - top);
    lv_obj_set_pos(list, SAFE_X, top);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_row(list, gap, 0);
    lv_obj_set_scrollbar_mode(list, LV_SCROLLBAR_MODE_OFF);
    return list;
}

static void ai_usage_overview_header_create(lv_obj_t *screen, const ai_usage_snapshot_t *snapshot)
{
    size_t alerts = 0;
    size_t limited = 0;
    for (size_t i = 0; i < snapshot->subscription_count; ++i) {
        ai_usage_status_t status = snapshot->subscriptions[i].status;
        alerts += ai_usage_status_is_alert(status);
        limited += status == AI_USAGE_STATUS_RATE_LIMITED;
    }
    if (snapshot->subscription_count == 0) {
        copy_text(s_ai_overview_summary, sizeof(s_ai_overview_summary), "暂无订阅数据");
    } else if (alerts == 0) {
        snprintf(s_ai_overview_summary, sizeof(s_ai_overview_summary), "%u 个订阅 · 正常",
                 (unsigned)snapshot->subscription_count);
    } else if (limited == alerts) {
        snprintf(s_ai_overview_summary, sizeof(s_ai_overview_summary), "%u 个受限", (unsigned)limited);
    } else {
        snprintf(s_ai_overview_summary, sizeof(s_ai_overview_summary), "%u 个需关注", (unsigned)alerts);
    }

    lv_obj_t *header = ai_usage_header_create(screen, 48, 36, PAGE_HOME);
    lv_obj_t *title = ai_usage_line(header, "AI 订阅", home_hub_font_18(), COLOR_TEXT, 264);
    lv_obj_set_pos(title, 46, 4);
    s_ai_overview_refresh_label = ai_usage_line(header, s_ai_overview_summary, home_hub_font_14(),
                                               COLOR_MUTED, 264);
    lv_obj_set_pos(s_ai_overview_refresh_label, 46, 26);

    lv_obj_t *refresh = lv_button_create(header);
    style_panel(refresh, COLOR_BLUE, 12);
    lv_obj_set_style_border_width(refresh, 0, 0);
    lv_obj_set_style_bg_color(refresh, lv_color_hex(0x006ED6), LV_STATE_PRESSED);
    lv_obj_set_size(refresh, 96, 36);
    lv_obj_align(refresh, LV_ALIGN_RIGHT_MID, 0, 0);
    lv_obj_t *label = label_create(refresh, "刷新", home_hub_font_16(), COLOR_TEXT);
    lv_obj_center(label);
    lv_obj_add_event_cb(refresh, ai_usage_refresh_event, LV_EVENT_CLICKED, NULL);
}

static void ai_usage_overview_metric_create(lv_obj_t *card, const ai_usage_limit_t *limit,
                                            int32_t x, int32_t width, bool progress)
{
    char title[65];
    ai_usage_format_label(title, sizeof(title), limit);
    char value[AI_USAGE_VALUE_CAPACITY];
    ai_usage_format_value(value, sizeof(value), limit, false);
    const lv_font_t *font = home_hub_font_14();
    const int32_t gap = 8;
    const int32_t max_value_width = width - 64 - gap;
    lv_point_t value_size;
    lv_text_get_size(&value_size, value, font, 0, 0, max_value_width, LV_TEXT_FLAG_EXPAND);
    if (value_size.x > max_value_width || value_size.y > lv_font_get_line_height(font)) {
        copy_text(value, sizeof(value), "见网页");
        lv_text_get_size(&value_size, value, font, 0, 0, max_value_width, LV_TEXT_FLAG_EXPAND);
    }
    int32_t label_width = width - value_size.x - gap;
    lv_obj_t *label = ai_usage_line(card, title, font, COLOR_MUTED, label_width);
    lv_obj_set_pos(label, x, 54);
    lv_obj_t *amount = ai_usage_line(card, value, font, ai_limit_color(limit), value_size.x);
    lv_obj_set_style_text_align(amount, LV_TEXT_ALIGN_RIGHT, 0);
    lv_obj_set_pos(amount, x + label_width + gap, 54);
    if (progress) {
        ai_progress_bar_create(card, limit, x, 76, width);
    }
}

static void ai_usage_provider_card_create(lv_obj_t *parent,
                                         const ai_usage_subscription_t *subscription, size_t index)
{
    size_t overview_indices[2];
    size_t shown = ai_usage_overview_indices(subscription, overview_indices);
    bool progress[2] = {false, false};
    for (size_t i = 0; i < shown; ++i) {
        progress[i] = ai_usage_limit_has_progress(&subscription->limits[overview_indices[i]]);
    }
    uint32_t accent = ai_provider_accent(subscription->provider_id, index);

    lv_obj_t *card = lv_obj_create(parent);
    style_panel(card, COLOR_PANEL, 16);
    lv_obj_set_size(card, CONTENT_WIDTH, progress[0] || progress[1] ? 94 : 86);
    lv_obj_add_flag(card, LV_OBJ_FLAG_CLICKABLE);
    ai_usage_selection_t *identity = lv_malloc(sizeof(*identity));
    if (identity != NULL) {
        ai_usage_selection_set(identity, subscription);
        lv_obj_add_event_cb(card, ai_usage_detail_event, LV_EVENT_CLICKED, identity);
        lv_obj_add_event_cb(card, ai_usage_identity_free, LV_EVENT_DELETE, identity);
    }
    lv_obj_set_style_border_color(card, lv_color_hex(accent), 0);

    lv_obj_t *icon = ai_provider_icon_create(card, subscription->provider_id, accent);
    lv_obj_set_pos(icon, 10, 7);
    lv_obj_t *name = ai_usage_line(card, subscription->name, home_hub_font_16(), COLOR_TEXT, 204);
    lv_obj_set_pos(name, 58, 17);

    const char *status_text = ai_usage_status_label(subscription->status);
    lv_obj_t *status = ai_usage_line(card, status_text, home_hub_font_14(),
                                     ai_status_color(subscription->status), 134);
    lv_obj_set_style_text_align(status, LV_TEXT_ALIGN_RIGHT, 0);
    lv_obj_align(status, LV_ALIGN_TOP_RIGHT, -12, 8);
    size_t more = subscription->limit_count - shown + subscription->omitted_windows;
    if (more > 0) {
        lv_label_set_text_fmt(status, "%s  +%u", status_text, (unsigned)more);
    }

    lv_obj_t *age = ai_usage_line(card, "", home_hub_font_14(), COLOR_MUTED, 134);
    lv_obj_set_style_text_align(age, LV_TEXT_ALIGN_RIGHT, 0);
    lv_obj_align(age, LV_ALIGN_TOP_RIGHT, -12, 27);
    ai_usage_bind_age(age, subscription->last_updated_at);

    if (shown == 0) {
        const char *message = subscription->message;
        lv_obj_t *label = ai_usage_line(card, message != NULL && message[0] != '\0' ? message : "暂无额度数据",
                                        home_hub_font_14(), COLOR_MUTED, 388);
        lv_obj_set_pos(label, 14, 54);
    }
    for (size_t i = 0; i < shown; ++i) {
        ai_usage_overview_metric_create(card, &subscription->limits[overview_indices[i]],
                                        14 + (int32_t)i * 200, shown == 2 ? 188 : 388, progress[i]);
    }
}

static lv_obj_t *ai_usage_empty_card_create(lv_obj_t *parent)
{
    lv_obj_t *card = lv_obj_create(parent);
    style_panel(card, COLOR_PANEL, 22);
    lv_obj_set_size(card, CONTENT_WIDTH, 210);

    lv_obj_t *icon = lv_obj_create(card);
    style_panel(icon, COLOR_PURPLE, 20);
    lv_obj_set_style_border_width(icon, 0, 0);
    lv_obj_set_size(icon, 72, 72);
    lv_obj_align(icon, LV_ALIGN_TOP_MID, 0, 22);
    lv_obj_t *icon_text = label_create(icon, "AI", &lv_font_montserrat_28,
                                       COLOR_TEXT);
    lv_obj_center(icon_text);

    lv_obj_t *title = label_create(card, "暂无订阅数据",
                                   home_hub_font_22(), COLOR_TEXT);
    lv_obj_align(title, LV_ALIGN_TOP_MID, 0, 108);
    lv_obj_t *hint = label_create(card,
                                  "请在网页控制台配置账号，\n然后点击刷新同步。",
                                  home_hub_font_16(), COLOR_MUTED);
    lv_obj_set_width(hint, 360);
    lv_obj_set_style_text_align(hint, LV_TEXT_ALIGN_CENTER, 0);
    lv_obj_align(hint, LV_ALIGN_TOP_MID, 0, 143);
    return card;
}

static lv_obj_t *ai_usage_page_create(void)
{
    ai_usage_track_metadata();
    ai_usage_update_time();
    bool store_locked = false;
    const ai_usage_snapshot_t *snapshot = ai_usage_current_snapshot(
        &store_locked);
    lv_obj_t *screen = screen_create();
    status_bar_create(screen, true, true);
    ai_usage_overview_header_create(screen, snapshot);

    lv_obj_t *list = ai_usage_list_create(screen, AI_OVERVIEW_TOP, 6);
    if (snapshot->subscription_count == 0) {
        ai_usage_empty_card_create(list);
    }
    for (size_t i = 0; i < snapshot->subscription_count; ++i) {
        ai_usage_provider_card_create(list, &snapshot->subscriptions[i], i);
    }
    ai_usage_current_snapshot_release(store_locked);
    ai_usage_refresh_feedback();
    return screen;
}

static void ai_usage_limit_detail_create(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                        ai_usage_card_variant_t variant)
{
    lv_obj_t *reset_label = NULL;
    ai_usage_quota_card_create_variant(parent, limit, variant, ai_limit_color(limit),
                                       s_ai_time_known, s_ai_now, &reset_label);
    if (reset_label != NULL && s_ai_reset_count < AI_USAGE_MAX_LIMITS) {
        s_ai_reset_labels[s_ai_reset_count] = reset_label;
        s_ai_reset_epochs[s_ai_reset_count++] = limit->reset_at;
    }
}

static lv_obj_t *ai_usage_no_limits_create(
    lv_obj_t *parent, const ai_usage_subscription_t *subscription)
{
    lv_obj_t *card = lv_obj_create(parent);
    style_panel(card, COLOR_PANEL, 20);
    lv_obj_set_size(card, CONTENT_WIDTH, 150);
    lv_obj_set_style_border_color(
        card, lv_color_hex(ai_status_color(subscription->status)), 0);

    lv_obj_t *title = label_create(card,
                                   ai_usage_status_label(subscription->status),
                                   home_hub_font_22(),
                                   ai_status_color(subscription->status));
    lv_obj_align(title, LV_ALIGN_TOP_LEFT, 16, 16);
    const char *detail = subscription->message;
    lv_obj_t *message = label_create(card, detail != NULL && detail[0] != '\0' ? detail : "暂无额度数据",
                                     home_hub_font_16(), COLOR_TEXT);
    lv_obj_set_size(message, 380, 3 * lv_font_get_line_height(home_hub_font_16()));
    lv_label_set_long_mode(message, LV_LABEL_LONG_DOT);
    lv_obj_align(message, LV_ALIGN_TOP_LEFT, 16, 55);
    lv_obj_t *hint = label_create(card, "设备将保留上次有效快照",
                                  home_hub_font_14(), COLOR_MUTED);
    lv_obj_align(hint, LV_ALIGN_BOTTOM_LEFT, 16, -15);
    return card;
}

static void ai_usage_detail_update_scroll_hint(void)
{
    lv_obj_t *list = s_ai_usage_list;
    lv_obj_t *hint = s_ai_detail_scroll_hint;
    if (hint == NULL) {
        return;
    }
    if (lv_obj_get_scroll_bottom(list) <= 0) {
        lv_obj_add_flag(hint, LV_OBJ_FLAG_HIDDEN);
        return;
    }

    lv_area_t viewport;
    lv_obj_get_coords(list, &viewport);
    size_t more = s_ai_detail_omitted;
    for (size_t i = 0; i < s_ai_detail_card_count; ++i) {
        lv_area_t card;
        lv_obj_get_coords(lv_obj_get_child(list, (int32_t)i), &card);
        more += card.y2 > viewport.y2;
    }
    char text[24];
    snprintf(text, sizeof(text), "v +%u", (unsigned)more);
    ai_usage_set_text(hint, text);
    lv_obj_remove_flag(hint, LV_OBJ_FLAG_HIDDEN);
}

static void ai_usage_detail_scroll_event(lv_event_t *event)
{
    if (lv_event_get_target_obj(event) == s_ai_usage_list) {
        ai_usage_detail_update_scroll_hint();
    }
}

static void ai_usage_detail_header_set(lv_obj_t *header, const ai_usage_subscription_t *subscription,
                                       size_t index)
{
    uint32_t accent = ai_provider_accent(subscription->provider_id, index);
    lv_obj_t *refresh = lv_button_create(header);
    style_panel(refresh, COLOR_PANEL, 11);
    lv_obj_set_style_border_width(refresh, 0, 0);
    lv_obj_set_size(refresh, 44, 44);
    lv_obj_align(refresh, LV_ALIGN_LEFT_MID, 48, 0);
    lv_obj_add_event_cb(refresh, ai_usage_detail_refresh_event, LV_EVENT_CLICKED, NULL);
    lv_obj_t *icon = ai_provider_icon_create(refresh, subscription->provider_id, accent);
    lv_obj_center(icon);

    lv_obj_t *badge = lv_obj_create(refresh);
    style_panel(badge, COLOR_BLUE, LV_RADIUS_CIRCLE);
    lv_obj_set_style_border_width(badge, 0, 0);
    lv_obj_remove_flag(badge, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(badge, 18, 18);
    lv_obj_align(badge, LV_ALIGN_BOTTOM_RIGHT, 0, 0);
    lv_obj_t *symbol = label_create(badge, LV_SYMBOL_REFRESH, home_hub_font_14(), COLOR_TEXT);
    lv_obj_center(symbol);

    lv_obj_t *name = ai_usage_line(header, subscription->name, home_hub_font_20(), COLOR_TEXT, 312);
    lv_obj_set_pos(name, 104, 11);
    s_ai_detail_refresh_label = ai_usage_line(header, "", home_hub_font_14(), COLOR_MUTED, 312);
    lv_obj_set_pos(s_ai_detail_refresh_label, 104, 37);
    s_ai_detail_updated_at = subscription->last_updated_at;
}

static lv_obj_t *ai_usage_detail_page_create(void)
{
    ai_usage_track_metadata();
    ai_usage_update_time();
    bool store_locked = false;
    const ai_usage_snapshot_t *snapshot = ai_usage_current_snapshot(&store_locked);
    lv_obj_t *screen = screen_create();
    status_bar_create(screen, false, true);
    lv_obj_t *header = ai_usage_header_create(screen, 66, 40, PAGE_AI_USAGE);

    size_t selected_index = ai_usage_selection_find(&s_ai_selection, snapshot);
    if (selected_index == SIZE_MAX) {
        lv_obj_t *message = label_create(screen, "账号已移除或停用\n返回 AI 订阅页重新选择",
                                         home_hub_font_18(), COLOR_MUTED);
        lv_obj_set_width(message, CONTENT_WIDTH);
        lv_obj_set_style_text_align(message, LV_TEXT_ALIGN_CENTER, 0);
        lv_obj_center(message);
        ai_usage_current_snapshot_release(store_locked);
        return screen;
    }

    const ai_usage_subscription_t *subscription = &snapshot->subscriptions[selected_index];
    ai_usage_detail_header_set(header, subscription, selected_index);

    size_t sorted[AI_USAGE_MAX_LIMITS];
    size_t count = ai_usage_sort_limits(subscription, sorted, AI_USAGE_MAX_LIMITS);
    bool payg = ai_usage_subscription_is_payg(subscription);
    size_t pct_count = 0;
    for (size_t i = 0; i < count; ++i) {
        pct_count += ai_usage_limit_has_progress(&subscription->limits[sorted[i]]);
    }
    size_t compact_count = count - pct_count;
    bool compact = !payg && (pct_count >= 3 || compact_count > 0);
    lv_obj_t *list = ai_usage_list_create(screen, AI_DETAIL_TOP, compact ? 8 : 10);

    if (count == 0) {
        ai_usage_no_limits_create(list, subscription);
    }
    for (size_t i = 0; i < count; ++i) {
        const ai_usage_limit_t *limit = &subscription->limits[sorted[i]];
        ai_usage_card_variant_t variant = AI_CARD_COMPACT_ROW;
        if (payg && i == 0 && ai_usage_limit_is_balance(limit)) {
            variant = AI_CARD_HERO_BALANCE;
        } else if (!payg && ai_usage_limit_has_progress(limit)) {
            variant = compact ? AI_CARD_PERCENT_COMPACT : AI_CARD_PERCENT_COMFORT;
        }
        ai_usage_limit_detail_create(list, limit, variant);
    }
    s_ai_detail_card_count = count;
    s_ai_detail_omitted = subscription->omitted_windows;
    if (s_ai_detail_omitted > 0) {
        lv_obj_t *more = ai_usage_line(list, "", home_hub_font_14(), COLOR_MUTED, CONTENT_WIDTH);
        lv_label_set_text_fmt(more, "%u 项更多额度 · 见网页", (unsigned)s_ai_detail_omitted);
        lv_obj_set_style_pad_left(more, 16, 0);
    }

    ESP_LOGI(TAG, "Subscription focus view: %s (auto sleep paused)", subscription->provider_id);
    ai_usage_current_snapshot_release(store_locked);
    ai_usage_refresh_feedback();

    /* 提示贴在列表右下角的留白处，滚动时也不会遮住额度。 */
    s_ai_detail_scroll_hint = ai_usage_line(screen, "", home_hub_font_14(), COLOR_MUTED, 88);
    lv_obj_set_style_text_align(s_ai_detail_scroll_hint, LV_TEXT_ALIGN_RIGHT, 0);
    lv_obj_align(s_ai_detail_scroll_hint, LV_ALIGN_TOP_RIGHT, -SAFE_X - 8, AI_LIST_BOTTOM + 2);
    lv_obj_add_event_cb(list, ai_usage_detail_scroll_event, LV_EVENT_SCROLL, NULL);
    lv_obj_update_layout(list);
    ai_usage_detail_update_scroll_hint();
    return screen;
}

static lv_obj_t *about_row(lv_obj_t *parent, const char *title, const char *value)
{
    lv_obj_t *row = lv_obj_create(parent);
    style_panel(row, COLOR_PANEL, 16);
    lv_obj_set_size(row, CONTENT_WIDTH, 57);
    lv_obj_t *left = label_create(row, title, &lv_font_montserrat_16, COLOR_TEXT);
    lv_obj_align(left, LV_ALIGN_LEFT_MID, 15, 0);
    lv_obj_t *right = label_create(row, value, &lv_font_montserrat_14, COLOR_MUTED);
    lv_obj_align(right, LV_ALIGN_RIGHT_MID, -15, 0);
    return row;
}

static lv_obj_t *about_page_create(void)
{
    lv_obj_t *screen = screen_create();
    header_create(screen, "About", s_about_parent);

    lv_obj_t *list = lv_obj_create(screen);
    style_scroll_container(list);
    lv_obj_set_size(list, LIST_WIDTH, 354);
    lv_obj_align(list, LV_ALIGN_BOTTOM_MID, 0, -22);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_all(list, 7, 0);
    lv_obj_set_style_pad_row(list, 8, 0);

    esp_chip_info_t chip;
    esp_chip_info(&chip);
    uint32_t flash_size = 0;
    esp_flash_get_size(NULL, &flash_size);
    size_t psram_size = heap_caps_get_total_size(MALLOC_CAP_SPIRAM);
    const esp_app_desc_t *app = esp_app_get_description();
    uint8_t wifi_mac[6] = {0};
    esp_read_mac(wifi_mac, ESP_MAC_WIFI_STA);

    char value[64];
    about_row(list, "Model", "ESP32-S3 Touch AMOLED 2.16");
    snprintf(value, sizeof(value), "ESP32-S3 rev v%d.%d",
             chip.revision / 100, chip.revision % 100);
    about_row(list, "Processor", value);
    snprintf(value, sizeof(value), "%u cores @ 240 MHz", chip.cores);
    about_row(list, "CPU", value);
    snprintf(value, sizeof(value), "%" PRIu32 " MB", flash_size / (1024 * 1024));
    about_row(list, "Flash", value);
    snprintf(value, sizeof(value), "%u MB", (unsigned)(psram_size / (1024 * 1024)));
    about_row(list, "PSRAM", value);
    about_row(list, "Display", "480 x 480 AMOLED");
    about_row(list, "Wireless", "2.4 GHz Wi-Fi");
    about_row(list, "ESP-IDF", esp_get_idf_version());
    about_row(list, "Firmware", app->project_name);
    snprintf(value, sizeof(value), "%02X:%02X:%02X:%02X:%02X:%02X",
             wifi_mac[0], wifi_mac[1], wifi_mac[2], wifi_mac[3], wifi_mac[4],
             wifi_mac[5]);
    about_row(list, "Wi-Fi MAC", value);
    return screen;
}

static uint32_t vibe_state_color(vibe_state_t state)
{
    switch (state) {
    case VIBE_STATE_WAITING_INPUT: return VIBE_COLOR_YELLOW;
    case VIBE_STATE_RUNNING: return COLOR_RED;
    case VIBE_STATE_IDLE: return COLOR_GREEN;
    case VIBE_STATE_OFFLINE: return VIBE_COLOR_GRAY;
    }
    return VIBE_COLOR_GRAY;
}

static const char *vibe_state_text(vibe_state_t state)
{
    switch (state) {
    case VIBE_STATE_WAITING_INPUT: return "INPUT NEEDED";
    case VIBE_STATE_RUNNING: return "RUNNING";
    case VIBE_STATE_IDLE: return "ALL IDLE";
    case VIBE_STATE_OFFLINE: return "OFFLINE";
    }
    return "OFFLINE";
}

static const char *vibe_device_name(const vibe_device_t *device)
{
    return device->device_name[0] != '\0' ? device->device_name : device->device_id;
}

static void vibe_counts(char *text, size_t capacity, const vibe_device_t *device, bool overview)
{
    if (vibe_light_device_state(device) == VIBE_STATE_OFFLINE) {
        copy_text(text, capacity, "Offline");
    } else if (device->waiting_count > 0 && device->running_count > 0) {
        snprintf(text, capacity, "%" PRIu32 " input · %" PRIu32 " run", device->waiting_count, device->running_count);
    } else if (device->waiting_count > 0) {
        snprintf(text, capacity, "%" PRIu32 " input", device->waiting_count);
    } else if (device->running_count > 0) {
        snprintf(text, capacity, "%" PRIu32 " run", device->running_count);
    } else if (overview && device->idle_count > 0) {
        snprintf(text, capacity, "%" PRIu32 " idle", device->idle_count);
    } else if (device->state == VIBE_STATE_WAITING_INPUT) {
        copy_text(text, capacity, "Waiting for input");
    } else if (device->state == VIBE_STATE_RUNNING) {
        copy_text(text, capacity, "In progress");
    } else {
        copy_text(text, capacity, "Idle");
    }
}

static lv_obj_t *vibe_line(lv_obj_t *parent, const char *text, const lv_font_t *font,
                           uint32_t color, int32_t x, int32_t y, int32_t width)
{
    lv_obj_t *label = label_create(parent, text, font, color);
    lv_obj_set_pos(label, x, y);
    lv_obj_set_size(label, width, lv_font_get_line_height(font));
    lv_label_set_long_mode(label, LV_LABEL_LONG_DOT);
    lv_obj_remove_flag(label, LV_OBJ_FLAG_CLICKABLE);
    return label;
}

static lv_obj_t *vibe_glow(lv_obj_t *parent, int32_t x, int32_t y, int32_t size, uint32_t color)
{
    lv_obj_t *light = icon_shape(parent, x, y, size, size, color, LV_RADIUS_CIRCLE, 0);
    lv_obj_remove_flag(light, LV_OBJ_FLAG_SCROLLABLE);
    lv_obj_set_style_shadow_width(light, size / 2 + 5, 0);
    lv_obj_set_style_shadow_color(light, lv_color_hex(color), 0);
    lv_obj_set_style_shadow_opa(light, LV_OPA_50, 0);
    return light;
}

static void vibe_format_age(char *text, size_t capacity, int64_t now, int64_t updated_at)
{
    int64_t updated = vibe_light_timestamp_seconds(updated_at);
    if (now == 0 || updated <= 0) {
        text[0] = '\0';
        return;
    }
    int64_t age = LV_MAX(0, now - updated);
    if (age < 60) {
        snprintf(text, capacity, "%" PRId64 "s ago", age);
    } else if (age < 3600) {
        snprintf(text, capacity, "%" PRId64 "m ago", age / 60);
    } else if (age < 86400) {
        snprintf(text, capacity, "%" PRId64 "h ago", age / 3600);
    } else {
        snprintf(text, capacity, "%" PRId64 "d ago", age / 86400);
    }
}

static void *vibe_allocate(size_t count, size_t size)
{
#ifdef HOME_HUB_SIMULATOR
    return calloc(count, size);
#else
    return heap_caps_calloc(count, size, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
#endif
}

static void vibe_refresh_age(void)
{
    int64_t now = s_vibe_view.server_time == 0 ? 0 :
        s_vibe_view.server_time + (esp_timer_get_time() - s_vibe_view.clock_anchor_us) / 1000000;
    for (size_t i = 0; i < s_vibe_view.age_count; ++i) {
        const vibe_age_label_t *age = &s_vibe_view.ages[i];
        char text[32];
        vibe_format_age(text, sizeof(text), now, age->updated_at);
        if (age->card_text != NULL) {
            if (strcmp(age->card_text, text) != 0) {
                strcpy(age->card_text, text);
                lv_area_t area;
                lv_obj_get_coords(age->object, &area);
                area.x1 += 290;
                lv_obj_invalidate_area(age->object, &area);
            }
        } else if (strcmp(lv_label_get_text(age->object), text) != 0) {
            lv_label_set_text(age->object, text);
        }
    }
}

enum {
    VIBE_DEVICE_TITLE_WIDTH = 325,
    VIBE_AGENT_HARNESS_WIDTH = 65,
    VIBE_AGENT_PROJECT_WIDTH = 300,
    VIBE_AGENT_TITLE_WIDTH = 383,
    VIBE_AGENT_DETAIL_WIDTH = 287,
};

typedef struct {
    vibe_device_t device;
    char title[VIBE_DEVICE_ID_CAPACITY + 3];
    char counts[48];
    char age[32];
} vibe_device_card_t;

typedef struct {
    uint32_t color;
    char harness[36];
    char project[132];
    char title[148];
    char caption[196];
    char age[32];
} vibe_agent_card_t;

static void vibe_fit_text(char *out, size_t capacity, const char *text, const lv_font_t *font, int32_t width)
{
    vibe_light_copy_utf8(out, capacity, text);
    size_t end = strcspn(out, "\r\n");
    out[end] = '\0';
    lv_point_t measured;
    lv_text_get_size(&measured, out, font, 0, 0, width, LV_TEXT_FLAG_EXPAND);
    while (measured.x > width && end != 0) {
        /* 从上一个完整的 UTF-8 字符处截断，保留省略号的空间。 */
        do {
            --end;
        } while (end != 0 && ((unsigned char)out[end] & 0xC0) == 0x80);
        if (end + sizeof("...") <= capacity) {
            memcpy(out + end, "...", sizeof("..."));
            lv_text_get_size(&measured, out, font, 0, 0, width, LV_TEXT_FLAG_EXPAND);
        }
    }
}

static lv_area_t vibe_card_area(const lv_area_t *card, int32_t x, int32_t y, int32_t width, int32_t height)
{
    int32_t left = card->x1 + x + 1;
    int32_t top = card->y1 + y + 1;
    return (lv_area_t){left, top, left + width - 1, top + height - 1};
}

static void vibe_draw_line(lv_layer_t *layer, const lv_area_t *card, const char *text, const lv_font_t *font,
                           uint32_t color, int32_t x, int32_t y, int32_t width, lv_text_align_t align)
{
    lv_draw_label_dsc_t label;
    lv_draw_label_dsc_init(&label);
    label.text = text;
    label.text_length = strlen(text);
    label.font = font;
    label.color = lv_color_hex(color);
    label.align = align;
    lv_area_t area = vibe_card_area(card, x, y, width, lv_font_get_line_height(font));
    lv_draw_label(layer, &label, &area);
}

static void vibe_draw_mark(lv_layer_t *layer, lv_area_t area, uint32_t color, lv_opa_t opacity, int32_t radius)
{
    lv_draw_rect_dsc_t rect;
    lv_draw_rect_dsc_init(&rect);
    rect.bg_color = lv_color_hex(color);
    rect.bg_opa = opacity;
    rect.radius = radius;
    lv_draw_rect(layer, &rect, &area);
}

static void vibe_free_card(lv_event_t *event)
{
    free(lv_event_get_user_data(event));
}

static void vibe_detail_event(lv_event_t *event)
{
    const vibe_device_card_t *data = lv_event_get_user_data(event);
    s_vibe_selected = data->device;
    navigate_to(PAGE_VIBE_DETAIL, false);
}

static void vibe_device_draw(lv_event_t *event)
{
    const vibe_device_card_t *data = lv_event_get_user_data(event);
    lv_layer_t *layer = lv_event_get_layer(event);
    lv_area_t card;
    lv_obj_get_coords(lv_event_get_current_target_obj(event), &card);
    uint32_t color = vibe_state_color(vibe_light_device_state(&data->device));
    vibe_draw_mark(layer, vibe_card_area(&card, 12, 26, 21, 21), color, LV_OPA_10, LV_RADIUS_CIRCLE);
    vibe_draw_mark(layer, vibe_card_area(&card, 16, 30, 13, 13), color, LV_OPA_COVER, LV_RADIUS_CIRCLE);
    vibe_draw_line(layer, &card, data->title, home_hub_font_20(), COLOR_TEXT, 44, 9, VIBE_DEVICE_TITLE_WIDTH, LV_TEXT_ALIGN_LEFT);
    vibe_draw_line(layer, &card, data->counts, home_hub_font_14(), COLOR_MUTED, 44, 42, 236, LV_TEXT_ALIGN_LEFT);
    vibe_draw_line(layer, &card, data->age, home_hub_font_14(), COLOR_MUTED, 290, 42, 82, LV_TEXT_ALIGN_RIGHT);
    vibe_draw_line(layer, &card, ">", home_hub_font_18(), COLOR_MUTED, 386, 23, 18, LV_TEXT_ALIGN_LEFT);
}

static void vibe_device_card(lv_obj_t *list, const vibe_device_t *device)
{
    /* 卡片文字与装饰在同一个对象上绘制，满列表时也可保留页面切换动画。 */
    vibe_device_card_t *data = vibe_allocate(1, sizeof(*data));
    if (data == NULL) {
        return;
    }
    data->device = *device;
    vibe_fit_text(data->title, sizeof(data->title), vibe_device_name(device), home_hub_font_20(), VIBE_DEVICE_TITLE_WIDTH);
    vibe_counts(data->counts, sizeof(data->counts), device, false);
    vibe_fit_text(data->counts, sizeof(data->counts), data->counts, home_hub_font_14(), 236);
    lv_obj_t *card = lv_button_create(list);
    if (card == NULL) {
        free(data);
        return;
    }
    style_panel(card, COLOR_PANEL, 15);
    lv_obj_set_size(card, CONTENT_WIDTH, 74);
    lv_obj_set_style_bg_color(card, lv_color_hex(COLOR_PANEL_LIGHT), LV_STATE_PRESSED);
    lv_obj_add_event_cb(card, vibe_device_draw, LV_EVENT_DRAW_MAIN, data);
    lv_obj_add_event_cb(card, vibe_detail_event, LV_EVENT_CLICKED, data);
    lv_obj_add_event_cb(card, vibe_free_card, LV_EVENT_DELETE, data);
    s_vibe_view.ages[s_vibe_view.age_count++] = (vibe_age_label_t){card, data->age, device->updated_at};
}

static const char *vibe_harness(const char *harness)
{
    if (strcasecmp(harness, "codex") == 0 || strcasecmp(harness, "openai.codex") == 0) {
        return "CODEX";
    }
    if (strcasecmp(harness, "antigravity") == 0 || strcasecmp(harness, "agy") == 0) {
        return "AGY";
    }
    if (strcasecmp(harness, "claude") == 0 || strcasecmp(harness, "claude-code") == 0) {
        return "CLAUDE";
    }
    return harness[0] != '\0' ? harness : "AGENT";
}

static void vibe_agent_draw(lv_event_t *event)
{
    const vibe_agent_card_t *data = lv_event_get_user_data(event);
    lv_layer_t *layer = lv_event_get_layer(event);
    lv_area_t card;
    lv_obj_get_coords(lv_event_get_current_target_obj(event), &card);
    vibe_draw_mark(layer, vibe_card_area(&card, 5, 12, 4, 68), data->color, LV_OPA_COVER, LV_RADIUS_CIRCLE);
    vibe_draw_mark(layer, vibe_card_area(&card, 17, 10, 69, 23), COLOR_PANEL_LIGHT, LV_OPA_COVER, 8);
    vibe_draw_line(layer, &card, data->harness, home_hub_font_14(), data->color, 19, 12, VIBE_AGENT_HARNESS_WIDTH, LV_TEXT_ALIGN_CENTER);
    vibe_draw_line(layer, &card, data->project, home_hub_font_16(), COLOR_MUTED, 100, 10, VIBE_AGENT_PROJECT_WIDTH, LV_TEXT_ALIGN_LEFT);
    vibe_draw_line(layer, &card, data->title, home_hub_font_18(), COLOR_TEXT, 17, 35, VIBE_AGENT_TITLE_WIDTH, LV_TEXT_ALIGN_LEFT);
    vibe_draw_line(layer, &card, data->caption, home_hub_font_14(), COLOR_MUTED, 17, 65, VIBE_AGENT_DETAIL_WIDTH, LV_TEXT_ALIGN_LEFT);
    vibe_draw_line(layer, &card, data->age, home_hub_font_14(), COLOR_MUTED, 313, 65, 87, LV_TEXT_ALIGN_RIGHT);
}

static void vibe_agent_card(lv_obj_t *list, const vibe_agent_item_t *agent)
{
    vibe_agent_card_t *data = vibe_allocate(1, sizeof(*data));
    if (data == NULL) {
        return;
    }
    data->color = vibe_state_color(agent->state);
    const char *project = agent->project[0] != '\0' ? agent->project : agent->session_id;
    const char *title = agent->title[0] != '\0' ? agent->title : "Untitled session";
    const char *detail = agent->detail[0] != '\0' ? agent->detail : vibe_state_text(agent->state);
    vibe_fit_text(data->harness, sizeof(data->harness), vibe_harness(agent->harness), home_hub_font_14(), VIBE_AGENT_HARNESS_WIDTH);
    vibe_fit_text(data->project, sizeof(data->project), project, home_hub_font_16(), VIBE_AGENT_PROJECT_WIDTH);
    vibe_fit_text(data->title, sizeof(data->title), title, home_hub_font_18(), VIBE_AGENT_TITLE_WIDTH);
    vibe_fit_text(data->caption, sizeof(data->caption), detail, home_hub_font_14(), VIBE_AGENT_DETAIL_WIDTH);
    lv_obj_t *card = lv_obj_create(list);
    if (card == NULL) {
        free(data);
        return;
    }
    style_panel(card, COLOR_PANEL, 14);
    lv_obj_remove_flag(card, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(card, CONTENT_WIDTH, 94);
    lv_obj_add_event_cb(card, vibe_agent_draw, LV_EVENT_DRAW_MAIN, data);
    lv_obj_add_event_cb(card, vibe_free_card, LV_EVENT_DELETE, data);
    s_vibe_view.ages[s_vibe_view.age_count++] = (vibe_age_label_t){card, data->age, agent->updated_at};
}

static void vibe_notice(lv_obj_t *list, const char *title, const char *body, uint32_t color, bool open_wifi)
{
    lv_obj_t *card = open_wifi ? lv_button_create(list) : lv_obj_create(list);
    style_panel(card, COLOR_PANEL, 15);
    lv_obj_set_size(card, CONTENT_WIDTH, 98);
    if (open_wifi) {
        lv_obj_set_style_bg_color(card, lv_color_hex(COLOR_PANEL_LIGHT), LV_STATE_PRESSED);
        lv_obj_add_event_cb(card, app_navigation_event, LV_EVENT_CLICKED, (void *)(uintptr_t)PAGE_WIFI);
        vibe_line(card, ">", home_hub_font_18(), COLOR_BLUE, 383, 15, 18);
    } else {
        lv_obj_remove_flag(card, LV_OBJ_FLAG_CLICKABLE);
    }
    vibe_line(card, title, home_hub_font_18(), color, 17, 13, 358);
    lv_obj_t *message = label_create(card, body, home_hub_font_16(), COLOR_MUTED);
    lv_obj_set_pos(message, 17, 43);
    lv_obj_set_width(message, 374);
    lv_obj_remove_flag(message, LV_OBJ_FLAG_CLICKABLE);
}

static void vibe_header(lv_obj_t *screen, bool detail)
{
    status_bar_create(screen, false, true);
    lv_obj_t *back = lv_button_create(screen);
    style_panel(back, COLOR_PANEL_LIGHT, 12);
    lv_obj_set_size(back, 40, 40);
    lv_obj_set_pos(back, SAFE_X, 42);
    lv_obj_add_event_cb(back, navigation_event, LV_EVENT_CLICKED,
                        (void *)(uintptr_t)(detail ? PAGE_VIBE_DEVICES : PAGE_HOME));
    lv_obj_t *arrow = label_create(back, "<", home_hub_font_20(), COLOR_TEXT);
    lv_obj_remove_flag(arrow, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_center(arrow);

    const char *title = detail ? vibe_device_name(&s_vibe_selected) : "Vibe Light";
    s_vibe_view.title = vibe_line(screen, title, home_hub_font_22(), COLOR_TEXT, SAFE_X + 52, 49, 263);
    s_vibe_view.badge = icon_shape(screen, SAFE_X + CONTENT_WIDTH - 89, 48, 89, 28, COLOR_PANEL, 11, 0);
    lv_obj_remove_flag(s_vibe_view.badge, LV_OBJ_FLAG_SCROLLABLE);
    lv_obj_set_style_border_width(s_vibe_view.badge, 1, 0);
    lv_obj_set_style_border_opa(s_vibe_view.badge, LV_OPA_40, 0);
    s_vibe_view.badge_label = label_create(s_vibe_view.badge, "OFF", home_hub_font_14(), COLOR_MUTED);
    lv_obj_remove_flag(s_vibe_view.badge_label, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_center(s_vibe_view.badge_label);
}

static void vibe_hero(lv_obj_t *screen)
{
    lv_obj_t *card = lv_obj_create(screen);
    style_panel(card, 0x0B111B, 22);
    lv_obj_remove_flag(card, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_pos(card, SAFE_X, 95);
    lv_obj_set_size(card, CONTENT_WIDTH, 145);
    s_vibe_view.halo = icon_shape(card, 19, 27, 88, 88, VIBE_COLOR_GRAY, LV_RADIUS_CIRCLE, 0);
    lv_obj_remove_flag(s_vibe_view.halo, LV_OBJ_FLAG_SCROLLABLE);
    lv_obj_set_style_bg_opa(s_vibe_view.halo, LV_OPA_10, 0);
    lv_obj_set_style_border_width(s_vibe_view.halo, 1, 0);
    lv_obj_set_style_border_opa(s_vibe_view.halo, LV_OPA_30, 0);
    s_vibe_view.lamp = vibe_glow(card, 35, 43, 56, VIBE_COLOR_GRAY);
    s_vibe_view.state_label = vibe_line(card, "", &lv_font_montserrat_28, COLOR_TEXT, 122, 22, 278);
    s_vibe_view.counts_label = vibe_line(card, "", home_hub_font_18(), COLOR_MUTED, 124, 65, 275);
    s_vibe_view.ages[0].object = vibe_line(card, "", home_hub_font_14(), COLOR_MUTED, 124, 102, 275);
}

static void vibe_update_header(const home_hub_cloud_snapshot_t *snapshot, bool detail)
{
    vibe_state_t state = vibe_light_device_state(&s_vibe_selected);
    const char *badge = detail ? "OFFLINE" : "OFF";
    uint32_t badge_color = VIBE_COLOR_GRAY;
    if (snapshot->connection == CLOUD_CONN_LIVE && (!detail || state != VIBE_STATE_OFFLINE)) {
        badge = "LIVE";
        badge_color = COLOR_GREEN;
    } else if (snapshot->connection == CLOUD_CONN_CONNECTING || snapshot->connection == CLOUD_CONN_RECONNECTING) {
        badge = "SYNC";
        badge_color = COLOR_ORANGE;
    } else if (snapshot->connection == CLOUD_CONN_ERROR) {
        badge_color = COLOR_RED;
    }
    lv_label_set_text(s_vibe_view.badge_label, badge);
    lv_obj_set_style_text_color(s_vibe_view.badge_label, lv_color_hex(badge_color), 0);
    lv_obj_set_style_border_color(s_vibe_view.badge, lv_color_hex(badge_color), 0);

    if (detail) {
        lv_label_set_text(s_vibe_view.title, vibe_device_name(&s_vibe_selected));
        lv_color_t color = lv_color_hex(vibe_state_color(state));
        lv_obj_set_style_bg_color(s_vibe_view.halo, color, 0);
        lv_obj_set_style_border_color(s_vibe_view.halo, color, 0);
        lv_obj_set_style_bg_color(s_vibe_view.lamp, color, 0);
        lv_obj_set_style_shadow_color(s_vibe_view.lamp, color, 0);
        lv_obj_set_style_text_color(s_vibe_view.state_label, color, 0);
        lv_label_set_text(s_vibe_view.state_label, vibe_state_text(state));
        char counts[48];
        vibe_counts(counts, sizeof(counts), &s_vibe_selected, true);
        lv_label_set_text(s_vibe_view.counts_label, counts);
        s_vibe_view.ages[0].updated_at = s_vibe_selected.updated_at;
    }
}

static home_hub_cloud_conn_state_t vibe_list_state(const home_hub_cloud_snapshot_t *snapshot, bool detail)
{
    bool available = detail ? snapshot->has_detail : snapshot->has_devices;
    if (snapshot->connection == CLOUD_CONN_UNCONFIGURED || snapshot->connection == CLOUD_CONN_NO_WIFI ||
        (snapshot->connection == CLOUD_CONN_ERROR && !available)) {
        return snapshot->connection;
    }
    return available ? CLOUD_CONN_LIVE : CLOUD_CONN_CONNECTING;
}

static bool vibe_connection_notice(lv_obj_t *list, const home_hub_cloud_snapshot_t *snapshot, bool detail)
{
    switch (vibe_list_state(snapshot, detail)) {
    case CLOUD_CONN_UNCONFIGURED:
        vibe_notice(list, "Cloud not configured", "Set HOME_HUB_CLOUD_BASE_URL in home_hub_cloud_local.h.", COLOR_ORANGE, false);
        return true;
    case CLOUD_CONN_NO_WIFI:
        vibe_notice(list, "Wi-Fi disconnected", "Open Wi-Fi settings to connect.", COLOR_BLUE, true);
        return true;
    case CLOUD_CONN_ERROR:
        vibe_notice(list, "Cloud unavailable", snapshot->error, COLOR_RED, false);
        return true;
    case CLOUD_CONN_CONNECTING:
    case CLOUD_CONN_RECONNECTING:
        vibe_notice(list, "Syncing with cloud", "Waiting for the first snapshot.", COLOR_MUTED, false);
        return true;
    case CLOUD_CONN_LIVE:
        return false;
    }
    return false;
}

static void vibe_rebuild_rows(const home_hub_cloud_snapshot_t *snapshot, bool detail)
{
    lv_obj_t *list = s_vibe_view.list;
    int32_t offset = lv_obj_get_scroll_y(list);
    lv_obj_clean(list);
    s_vibe_view.age_count = detail ? 1 : 0;
    if (!vibe_connection_notice(list, snapshot, detail)) {
        if (detail) {
            vibe_state_t state = vibe_light_device_state(&s_vibe_selected);
            if (state == VIBE_STATE_OFFLINE) {
                vibe_notice(list, "Device offline", "Agent status will update when the device reconnects.", VIBE_COLOR_GRAY, false);
            } else if (state == VIBE_STATE_IDLE) {
                vibe_notice(list, "All agents idle", "New work will appear here.", COLOR_GREEN, false);
            } else if (snapshot->detail.agent_count == 0) {
                vibe_notice(list, "No agent sessions yet", "Agent sessions will appear as the device reports them.", COLOR_MUTED, false);
            }
            for (size_t i = 0; i < snapshot->detail.agent_count; ++i) {
                vibe_agent_card(list, &snapshot->detail.agents[i]);
            }
        } else if (snapshot->devices.device_count == 0) {
            vibe_notice(list, "No devices yet", "Devices will appear once they report to the cloud.", COLOR_MUTED, false);
        } else {
            for (size_t i = 0; i < snapshot->devices.device_count; ++i) {
                vibe_device_card(list, &snapshot->devices.devices[i]);
            }
        }
    }
    lv_obj_update_layout(list);
    lv_obj_scroll_to_y(list, offset, LV_ANIM_OFF);
}

static bool vibe_rows_changed(const home_hub_cloud_snapshot_t *shown, const home_hub_cloud_snapshot_t *next, bool detail)
{
    home_hub_cloud_conn_state_t state = vibe_list_state(next, detail);
    if (vibe_list_state(shown, detail) != state) {
        return true;
    }
    if (state != CLOUD_CONN_LIVE) {
        return state == CLOUD_CONN_ERROR && strcmp(shown->error, next->error) != 0;
    }
    if (detail) {
        return shown->detail.agent_count != next->detail.agent_count ||
            vibe_light_device_state(&shown->detail.device) != vibe_light_device_state(&next->detail.device) ||
            memcmp(shown->detail.agents, next->detail.agents, next->detail.agent_count * sizeof(vibe_agent_item_t)) != 0;
    }
    return shown->devices.device_count != next->devices.device_count ||
        memcmp(shown->devices.devices, next->devices.devices, next->devices.device_count * sizeof(vibe_device_t)) != 0;
}

static void vibe_page_refresh(bool detail, bool defer)
{
    if (s_vibe_snapshots == NULL) {
        return;
    }
    home_hub_cloud_snapshot_t *shown = &s_vibe_snapshots[0];
    home_hub_cloud_snapshot_t *next = &s_vibe_snapshots[1];
    home_hub_cloud_get_state(next);
    s_vibe_view.refresh_pending = !s_vibe_view.rendered || shown->generation != next->generation;
    if (defer) {
        return;
    }
    if (s_vibe_view.refresh_pending) {
        bool header_changed = !s_vibe_view.rendered || shown->connection != next->connection;
        if (detail && next->has_detail && memcmp(&s_vibe_selected, &next->detail.device, sizeof(s_vibe_selected)) != 0) {
            header_changed = true;
        }
        if (detail && next->has_detail) {
            s_vibe_selected = next->detail.device;
        }
        int64_t epoch = detail && next->has_detail ? next->detail.server_time : next->devices.server_time;
        int64_t server_time = vibe_light_timestamp_seconds(epoch);
        if (server_time != s_vibe_view.server_time) {
            s_vibe_view.server_time = server_time;
            s_vibe_view.clock_anchor_us = esp_timer_get_time();
        }
        if (header_changed) {
            vibe_update_header(next, detail);
        }
        if (!s_vibe_view.rendered || vibe_rows_changed(shown, next, detail)) {
            vibe_rebuild_rows(next, detail);
        }
        memcpy(shown, next, sizeof(*shown));
        s_vibe_view.rendered = true;
        s_vibe_view.refresh_pending = false;
    }
    vibe_refresh_age();
}

static lv_obj_t *vibe_page_create(bool detail)
{
    memset(&s_vibe_view, 0, sizeof(s_vibe_view));
    lv_obj_t *screen = screen_create();
    vibe_header(screen, detail);
    if (detail) {
        vibe_hero(screen);
    }

    int32_t top = detail ? 252 : 95;
    lv_obj_t *list = lv_obj_create(screen);
    s_vibe_view.list = list;
    style_scroll_container(list);
    lv_obj_set_pos(list, SAFE_X, top);
    lv_obj_set_size(list, CONTENT_WIDTH, VIBE_LIST_BOTTOM - top);
    lv_obj_set_flex_flow(list, LV_FLEX_FLOW_COLUMN);
    lv_obj_set_style_pad_row(list, 8, 0);
    lv_obj_set_scrollbar_mode(list, LV_SCROLLBAR_MODE_OFF);

    if (s_vibe_snapshots == NULL) {
        s_vibe_snapshots = vibe_allocate(2, sizeof(*s_vibe_snapshots));
    }
    if (s_vibe_snapshots == NULL) {
        vibe_notice(list, "Vibe Light unavailable", "Could not allocate the device view.", COLOR_RED, false);
    } else {
        vibe_page_refresh(detail, false);
    }
    return screen;
}

static lv_obj_t *create_page(page_id_t page)
{
    if (s_quick_panel != NULL) {
        lv_obj_delete(s_quick_panel);
    }
    s_status_wifi = NULL;
    s_status_battery = NULL;
    s_quick_panel = NULL;
    s_quick_battery_title = NULL;
    s_quick_battery_detail = NULL;
    s_quick_battery_fill = NULL;
    s_quick_brightness_value = NULL;
    s_quick_brightness_slider = NULL;
    s_quick_rotation_switch = NULL;
    s_quick_rotation_detail = NULL;
    s_quick_panel_open = false;
    s_status_wifi_generation = UINT32_MAX;
    s_status_power_generation = UINT32_MAX;
    s_summary_wifi_generation = UINT32_MAX;
    s_settings_wifi_value = NULL;
    s_settings_display_value = NULL;
    s_devices_wifi_value = NULL;
    s_wifi_status_label = NULL;
    s_wifi_list = NULL;
    s_wifi_switch = NULL;
    s_wifi_scan_label = NULL;
    s_button_last_label = NULL;
    s_brightness_value_label = NULL;
    s_brightness_slider = NULL;
    s_rotation_switch = NULL;
    s_rotation_detail = NULL;
    s_ai_detail_refresh_label = NULL;
    s_ai_detail_scroll_hint = NULL;
    s_ai_overview_refresh_label = NULL;
    s_ai_usage_list = NULL;
    s_ai_age_count = 0;
    s_ai_reset_count = 0;
    for (size_t i = 0; i < 3; ++i) {
        s_buttons[i].card = NULL;
        s_buttons[i].state_label = NULL;
    }

    switch (page) {
    case PAGE_HOME:
        return home_page_create();
    case PAGE_DEVICES:
        return devices_page_create();
    case PAGE_BUTTONS:
        return buttons_page_create();
    case PAGE_SETTINGS:
        return settings_page_create();
    case PAGE_DISPLAY:
        return display_page_create();
    case PAGE_WIFI:
        return wifi_page_create();
    case PAGE_ABOUT:
        return about_page_create();
    case PAGE_WIFI_JOIN:
        return wifi_join_page_create();
    case PAGE_AI_USAGE:
        return ai_usage_page_create();
    case PAGE_AI_USAGE_DETAIL:
        return ai_usage_detail_page_create();
    case PAGE_VIBE_DEVICES:
        return vibe_page_create(false);
    case PAGE_VIBE_DETAIL:
        return vibe_page_create(true);
    case PAGE_LOCK:
        return lock_page_create();
    default:
        return home_page_create();
    }
}

static void ui_refresh_timer(lv_timer_t *timer)
{
    (void)timer;
    /* Read power before either timeout, including on the lock screen where
     * status-bar updates are skipped. Polling once per UI tick also keeps a
     * newly connected charger from being hidden by the old 5 s cache. */
    esp_err_t power_result = power_manager_refresh();
    if (power_result != ESP_OK) {
        ESP_LOGD(TAG, "Battery refresh failed: %s", esp_err_to_name(power_result));
    }
    /* Do not let either inactivity timeout blank the screen while the user
     * is holding PWR to shut down, including a press not yet debounced. */
    if (s_middle_press_started_us != 0 || gpio_get_level(GPIO_NUM_16) != 0) {
        screen_manager_note_activity();
    }
    /* AI Usage 和 Vibe Light 保持常亮，离开页面时由导航重置超时计时。 */
    bool ai_usage_page = usage_page(s_page);
    bool vibe_active = vibe_page(s_page);
    if (!ai_usage_page && !vibe_active &&
        screen_manager_active_timeout_due()) {
        show_lock_screen_and_off();
        return;
    }
    if (screen_manager_locked_timeout_due()) {
        show_lock_screen_and_off();
        return;
    }
    if (screen_manager_get_state() != SCREEN_MANAGER_ACTIVE) {
        return;
    }
    update_status_bar();
    if (ai_usage_page) {
        ai_usage_refresh_time_labels();
        ai_usage_refresh_feedback();
    }
    /* 滚动惯性和页面过渡结束后再用新快照重建界面。 */
    lv_display_t *display = lv_display_get_default();
    lv_indev_t *touch = bsp_display_get_input_dev();
    bool interacting = touch_is_pressed() ||
        (touch != NULL && lv_indev_get_scroll_obj(touch) != NULL) ||
        lv_display_get_screen_loading(display) != NULL;
    if (vibe_active) {
        bool scrolling = s_vibe_view.list != NULL && lv_obj_is_scrolling(s_vibe_view.list);
        vibe_page_refresh(s_page == PAGE_VIBE_DETAIL, interacting || scrolling);
        return;
    }
    if (interacting || (s_ai_usage_list != NULL && lv_obj_is_scrolling(s_ai_usage_list))) {
        return;
    }
    if (s_page == PAGE_SETTINGS || s_page == PAGE_DEVICES) {
        refresh_summary_labels();
    } else if (s_page == PAGE_WIFI) {
        refresh_wifi_page();
    } else if (ai_usage_page) {
        ai_usage_store_metadata_t metadata = {0};
        ai_usage_store_get_metadata(&metadata);
        if (metadata.available != s_ai_snapshot_available ||
            metadata.snapshot_id != s_ai_snapshot_id ||
            metadata.crc32 != s_ai_snapshot_crc) {
            ESP_LOGI(TAG, "Refreshing AI Usage snapshot #%" PRIu32,
                     metadata.snapshot_id);
            int32_t scroll_y = s_ai_usage_list != NULL ? lv_obj_get_scroll_y(s_ai_usage_list) : 0;
            lv_obj_t *next = create_page(s_page);
            if (s_ai_usage_list != NULL) {
                lv_obj_scroll_to_y(s_ai_usage_list, scroll_y, LV_ANIM_OFF);
            }
            /* 直接替换快照界面，避免每次同步时整屏渐变。 */
            lv_screen_load_anim(next, LV_SCR_LOAD_ANIM_NONE, 0, 0, true);
        }
    }
}

static void configure_buttons(void)
{
    gpio_config_t config = {
        .pin_bit_mask = (1ULL << GPIO_NUM_0) | (1ULL << GPIO_NUM_16) |
                        (1ULL << GPIO_NUM_18),
        .mode = GPIO_MODE_INPUT,
        .pull_up_en = GPIO_PULLUP_DISABLE,
        .pull_down_en = GPIO_PULLDOWN_DISABLE,
        .intr_type = GPIO_INTR_DISABLE,
    };
    ESP_ERROR_CHECK(gpio_config(&config));
    gpio_pullup_en(GPIO_NUM_0);
    gpio_pullup_en(GPIO_NUM_18);

    for (size_t i = 0; i < 3; ++i) {
        int level = gpio_get_level(s_buttons[i].gpio);
        s_buttons[i].stable_level = level;
        s_buttons[i].candidate_level = level;
    }
}

static void touch_debug_event(lv_event_t *event)
{
    lv_indev_t *touch = (lv_indev_t *)lv_event_get_target(event);
    lv_point_t point = {0};
    lv_indev_get_point(touch, &point);

    lv_event_code_t code = lv_event_get_code(event);
    if (code == LV_EVENT_PRESSED) {
        s_touch_started_at_top = point.y < 100;
        if (screen_manager_get_state() == SCREEN_MANAGER_OFF) {
            wake_to_lock_screen();
        } else {
            screen_manager_note_activity();
        }
    }
    ESP_LOGD(TAG, "Touch %s at (%d, %d)",
             code == LV_EVENT_PRESSED ? "PRESSED" : "RELEASED",
             (int)point.x, (int)point.y);
}

#if CONFIG_HOME_HUB_UI_STRESS_TEST || CONFIG_HOME_HUB_UI_DIAGNOSTICS
#include "../tests/hardware/ui_stress.inc"
#endif

void ui_shell_start(void)
{
    configure_buttons();
    lv_indev_t *touch = bsp_display_get_input_dev();
    if (touch != NULL) {
        lv_timer_t *read_timer = lv_indev_get_read_timer(touch);
        if (read_timer != NULL) {
            lv_timer_set_period(read_timer, TOUCH_READ_MS);
        }
        lv_indev_set_scroll_limit(touch, TOUCH_SCROLL_LIMIT);
        lv_indev_set_scroll_throw(touch, TOUCH_SCROLL_THROW);
        lv_indev_add_event_cb(touch, touch_debug_event, LV_EVENT_PRESSED, NULL);
        lv_indev_add_event_cb(touch, touch_debug_event, LV_EVENT_RELEASED, NULL);
        ESP_LOGI(TAG, "Touch tuning: read=%dms limit=%dpx throw=%d%%",
                 TOUCH_READ_MS, TOUCH_SCROLL_LIMIT, TOUCH_SCROLL_THROW);
    } else {
        ESP_LOGW(TAG, "Touch input device is not available");
    }
    lv_obj_t *home = create_page(PAGE_HOME);
    s_page = PAGE_HOME;
    /* The first screen has no predecessor, so an animation only wastes QSPI
     * transactions during boot. Page-to-page navigation remains animated. */
    lv_screen_load(home);
    lv_timer_create(ui_refresh_timer, UI_REFRESH_MS, NULL);
    lv_timer_create(button_timer_callback, BUTTON_POLL_MS, NULL);
    ESP_LOGI(TAG, "iOS-style app shell created");
#if CONFIG_HOME_HUB_UI_STRESS_TEST || CONFIG_HOME_HUB_UI_DIAGNOSTICS
    ui_stress_start();
#endif
}

#ifdef HOME_HUB_SIMULATOR
static const char *const s_page_names[] = {
    [PAGE_HOME] = "home",
    [PAGE_DEVICES] = "devices",
    [PAGE_BUTTONS] = "buttons",
    [PAGE_SETTINGS] = "settings",
    [PAGE_DISPLAY] = "display",
    [PAGE_WIFI] = "wifi",
    [PAGE_ABOUT] = "about",
    [PAGE_WIFI_JOIN] = "wifi_join",
    [PAGE_AI_USAGE] = "usage",
    [PAGE_AI_USAGE_DETAIL] = "detail",
    [PAGE_VIBE_DEVICES] = "vibe_devices",
    [PAGE_VIBE_DETAIL] = "vibe_detail",
    [PAGE_LOCK] = "lock",
};

/* 模拟器调试入口使用固件的页面工厂和导航流程。 */
void ui_shell_simulator_open(const char *page)
{
    for (size_t i = 0; i < sizeof(s_page_names) / sizeof(s_page_names[0]); ++i) {
        if (strcmp(page, s_page_names[i]) == 0 && i != PAGE_AI_USAGE_DETAIL && i != PAGE_WIFI_JOIN) {
            if (i == PAGE_LOCK) {
                show_lock_screen_and_off();
                return;
            }
            screen_manager_unlock();
            page_id_t target = (page_id_t)i;
            if (target == PAGE_VIBE_DETAIL && s_vibe_selected.device_id[0] == '\0') {
                target = PAGE_VIBE_DEVICES;
            }
            navigate_to(target, false);
            return;
        }
    }
}

void ui_shell_simulator_sync(void)
{
    ui_refresh_timer(NULL);
}

const char *ui_shell_simulator_page(void)
{
    return s_page_names[s_page];
}
#endif
