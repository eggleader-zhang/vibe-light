#include "usb_touch.h"

#include <string.h>
#include "esp_err.h"
#include "bsp/display.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/queue.h"

typedef struct {
    uint32_t ticket, contact;
    lv_point_t point;
    char phase;
    int64_t deadline;
} touch_sample_t;

typedef struct {
    uint32_t ticket;
    const char *status;
} touch_reply_t;

static QueueHandle_t samples, replies;
static lv_indev_read_cb_t physical_read;
static uint32_t owner;
static lv_point_t point, start;
static bool dragged;
static int64_t expires;

/* LVGL's board pointer uses its default of 3 px per read. USB has variable
 * gaps between real move samples, so keep its gesture distance across polls. */
enum { PHYSICAL_GESTURE_VELOCITY = 3, DRAG_DISTANCE = 12 };

static void end_contact(lv_indev_t *indev)
{
    owner = 0;
    lv_indev_set_gesture_min_velocity(indev, PHYSICAL_GESTURE_VELOCITY);
}

static void cancel_contact(lv_indev_t *indev)
{
    lv_indev_reset(indev, NULL);  /* Clear the pressed widget without clicking it. */
    end_contact(indev);
}

static void filter_drag_click(lv_event_t *event)
{
    // A press-locked button can get CLICKED after a swipe across a list
    // that already fits on screen. Preserve release events used by sliders.
    if (dragged) lv_indev_stop_processing(lv_event_get_target(event));
}

static const char *apply_sample(lv_indev_t *indev, const touch_sample_t *sample,
                                bool physical_press, int64_t now)
{
    if (now >= sample->deadline) return "expired";
    if (physical_press) return "busy";
    if (sample->phase == 'D') {
        if (owner || lv_indev_get_state(indev) == LV_INDEV_STATE_PRESSED) return "busy";
        owner = sample->contact;
        start = sample->point;
        lv_indev_set_gesture_min_velocity(indev, 0);
    } else if (owner != sample->contact) {
        return "inactive";
    }
    point = sample->point;
    int32_t dx = point.x - start.x, dy = point.y - start.y;
    if (dx * dx + dy * dy >= DRAG_DISTANCE * DRAG_DISTANCE) dragged = true;
    expires = now + 1200000;
    if (sample->phase == 'C') cancel_contact(indev);
    else if (sample->phase == 'U') end_contact(indev);
    return "ok";
}

static void read_touch(lv_indev_t *indev, lv_indev_data_t *data)
{
    physical_read(indev, data);
    bool physical_press = data->state == LV_INDEV_STATE_PRESSED;
    bool was_remote = owner != 0;
    if (!was_remote) dragged = false;
    int64_t now = esp_timer_get_time();
    if (owner && (physical_press || now >= expires)) cancel_contact(indev);

    touch_sample_t sample;
    if (xQueueReceive(samples, &sample, 0) == pdTRUE) {
        touch_reply_t reply = {sample.ticket, apply_sample(indev, &sample, physical_press, now)};
        xQueueOverwrite(replies, &reply);
    }
    if (owner || was_remote) {
        // The screenshot and the calibrated physical pointer both use panel
        // coordinates. LVGL applies the current display rotation to each.
        data->point = point;
        data->state = owner ? LV_INDEV_STATE_PRESSED : LV_INDEV_STATE_RELEASED;
    }
}

void usb_touch_init(lv_indev_t *touch)
{
    if (!touch || !lv_indev_get_read_cb(touch)) return;
    samples = xQueueCreate(1, sizeof(touch_sample_t));
    replies = xQueueCreate(1, sizeof(touch_reply_t));
    if (!samples || !replies) {
        if (samples) vQueueDelete(samples);
        if (replies) vQueueDelete(replies);
        samples = replies = NULL;
        return;
    }
    physical_read = lv_indev_get_read_cb(touch);
    lv_indev_set_read_cb(touch, read_touch);
    lv_indev_add_event_cb(touch, filter_drag_click, LV_EVENT_SHORT_CLICKED, NULL);
    lv_indev_add_event_cb(touch, filter_drag_click, LV_EVENT_CLICKED, NULL);
}

bool usb_touch_available(void)
{
    return samples != NULL;
}

static bool read_hex(const char *s, size_t count, uint32_t *out)
{
    uint32_t value = 0;
    for (size_t i = 0; i < count; ++i) {
        char c = s[i];
        if (c >= '0' && c <= '9') value = value * 16 + (c - '0');
        else if (c >= 'a' && c <= 'f') value = value * 16 + (c - 'a' + 10);
        else return false;
    }
    *out = value;
    return true;
}

const char *usb_touch_submit(const char *payload)
{
    static uint32_t ticket;  /* Single producer: the USB serial reader. */
    if (!samples) return "unavailable";
    uint32_t id, x, y;
    if (!strchr("DMUC", payload[0]) || !read_hex(payload + 1, 8, &id) || !id ||
        !read_hex(payload + 9, 3, &x) || !read_hex(payload + 12, 3, &y) ||
        x >= BSP_LCD_H_RES || y >= BSP_LCD_V_RES) return "invalid";
    int64_t deadline = esp_timer_get_time() + 300000;
    touch_sample_t sample = {++ticket, id, {(int32_t)x, (int32_t)y}, payload[0], deadline};
    if (xQueueSend(samples, &sample, 0) != pdTRUE) return "busy";
    touch_reply_t reply;
    do {
        int64_t left = deadline - esp_timer_get_time();
        if (left <= 0 || !xQueueReceive(replies, &reply, pdMS_TO_TICKS(left / 1000) + 1)) break;
        if (reply.ticket == sample.ticket) return reply.status;
    } while (true);
    return "expired";
}
