/* Compiled only into an explicitly selected diagnostic build. Keeping this
 * beside the tests lets it exercise the actual static page factories without
 * exposing test-only navigation in the production API. */
#include <stdatomic.h>
#include "esp_debug_helpers.h"
#include "esp_heap_caps.h"
#include "freertos/FreeRTOS.h"
#include "freertos/idf_additions.h"
#include "freertos/task.h"

static _Atomic uint32_t s_stress_steps;
static _Atomic uint32_t s_stress_frames;
static _Atomic uint32_t s_stress_flushes;
static _Atomic uint32_t s_stress_stage;

static void ui_stress_display_event(lv_event_t *event)
{
    switch (lv_event_get_code(event)) {
    case LV_EVENT_RENDER_START: atomic_store(&s_stress_stage, 1); break;
    case LV_EVENT_RENDER_READY: atomic_store(&s_stress_stage, 2); break;
    case LV_EVENT_FLUSH_START: atomic_store(&s_stress_stage, 3); break;
    case LV_EVENT_FLUSH_FINISH:
        atomic_fetch_add(&s_stress_flushes, 1);
        atomic_store(&s_stress_stage, 4);
        break;
    case LV_EVENT_FLUSH_WAIT_START: atomic_store(&s_stress_stage, 5); break;
    case LV_EVENT_FLUSH_WAIT_FINISH: atomic_store(&s_stress_stage, 6); break;
    case LV_EVENT_REFR_READY:
        atomic_fetch_add(&s_stress_frames, 1);
        atomic_store(&s_stress_stage, 0);
        break;
    default: break;
    }
}

static void ui_stress_tick(lv_timer_t *timer)
{
#if CONFIG_HOME_HUB_UI_STRESS_TEST
    uint32_t step = atomic_load(&s_stress_steps);
    lv_display_t *display = lv_display_get_default();
    if (lv_display_get_screen_loading(display) != NULL) return;
    if (step == 480) {
        ESP_LOGI("ui_stress", "PASS: 480 operations completed");
        lv_timer_delete(timer);
        return;
    }
    screen_manager_note_activity();
    switch (step % 8) {
    case 0: navigate_to(PAGE_AI_USAGE, false); break;
    case 1:
    case 3:
    case 5:
        lv_display_set_rotation(display, (lv_display_rotation_t)((step / 8 + step / 2) % 4));
        lv_indev_reset(bsp_display_get_input_dev(), NULL);
        lv_obj_invalidate(lv_screen_active());
        lv_obj_invalidate(lv_layer_top());
        break;
    case 2: {
        bool locked = false;
        const ai_usage_snapshot_t *snapshot = ai_usage_current_snapshot(&locked);
        bool available = snapshot->subscription_count > 0;
        if (available) {
            ai_usage_selection_set(&s_ai_selection,
                &snapshot->subscriptions[(step / 8) % snapshot->subscription_count]);
        }
        ai_usage_current_snapshot_release(locked);
        navigate_to(available ? PAGE_AI_USAGE_DETAIL : PAGE_SETTINGS, false);
        break;
    }
    case 4:
        /* Force the production refresh path without changing stored data. */
        s_ai_snapshot_crc ^= 1;
        ui_refresh_timer(NULL);
        break;
    case 6:
        if (s_ai_usage_list != NULL) {
            lv_obj_scroll_to_y(s_ai_usage_list, 324, LV_ANIM_ON);
        }
        break;
    case 7: navigate_to(PAGE_HOME, true); break;
    }
    atomic_fetch_add(&s_stress_steps, 1);
#else
    (void)timer;
    atomic_fetch_add(&s_stress_steps, 1);
#endif
}

static void ui_stress_observer(void *arg)
{
    (void)arg;
    uint32_t previous = UINT32_MAX;
    unsigned stagnant = 0;
    for (;;) {
        vTaskDelay(pdMS_TO_TICKS(2000));
        uint32_t steps = atomic_load(&s_stress_steps);
        ESP_LOGI("ui_stress", "steps=%lu frames=%lu flushes=%lu stage=%lu internal=%u min-internal=%u dma-largest=%u psram=%u",
            (unsigned long)steps, (unsigned long)atomic_load(&s_stress_frames),
            (unsigned long)atomic_load(&s_stress_flushes),
            (unsigned long)atomic_load(&s_stress_stage),
            (unsigned)heap_caps_get_free_size(MALLOC_CAP_INTERNAL),
            (unsigned)heap_caps_get_minimum_free_size(MALLOC_CAP_INTERNAL),
            (unsigned)heap_caps_get_largest_free_block(MALLOC_CAP_DMA),
            (unsigned)heap_caps_get_free_size(MALLOC_CAP_SPIRAM));
#if CONFIG_HOME_HUB_UI_STRESS_TEST
        if (steps >= 480) break;
#endif
        if (screen_manager_get_state() == SCREEN_MANAGER_OFF) {
            previous = steps;
            stagnant = 0;
            continue;
        }
        stagnant = previous == steps ? stagnant + 1 : 0;
        previous = steps;
        if (stagnant == 3) {
            ESP_LOGE("ui_stress", "STALLED: collecting task backtraces");
            esp_backtrace_print_all_tasks(24);
            break;
        }
    }
    vTaskDeleteWithCaps(NULL);
}

static void ui_stress_start(void)
{
    lv_display_add_event_cb(lv_display_get_default(), ui_stress_display_event,
                           LV_EVENT_ALL, NULL);
    lv_timer_create(ui_stress_tick, 500, NULL);
    BaseType_t result = xTaskCreateWithCaps(ui_stress_observer, "ui_observer", 4096,
                                          NULL, 2, NULL, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
    ESP_ERROR_CHECK(result == pdPASS ? ESP_OK : ESP_ERR_NO_MEM);
#if CONFIG_HOME_HUB_UI_STRESS_TEST
    ESP_LOGI("ui_stress", "START: automatic stress; LV_USE_OS=%d", LV_USE_OS);
#else
    ESP_LOGI("ui_stress", "START: manual diagnostics; LV_USE_OS=%d", LV_USE_OS);
#endif
}
