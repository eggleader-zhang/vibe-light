#include "usb_screen.h"
#include "screen_wire.h"
#include "usb_touch.h"

#include <unistd.h>
#include <stdlib.h>
#include "esp_heap_caps.h"
#include "bsp/display.h"
#include "esp_log.h"
#include "esp_lv_adapter.h"
#include "esp_timer.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

enum { WIDTH = BSP_LCD_H_RES, HEIGHT = BSP_LCD_V_RES, FRAME_BYTES = WIDTH * HEIGHT * 2 };

// The LVGL lock owns the mirror and generation. Encoding and USB writes use a
// private copy so a disconnected or slow host never holds the display lock.
static uint16_t *mirror;
static uint32_t generation;
static bool panel_on = true;
static bool seed_frame;
static bool frame_ready;

void usb_screen_tile(const lv_area_t *area, const void *pixels, bool last)
{
    if (!mirror || !panel_on) return;
    size_t width = (size_t)(area->x2 - area->x1 + 1);
    const uint8_t *source = pixels;
    for (int y = area->y1; y <= area->y2; ++y) {
        memcpy(mirror + y * WIDTH + area->x1, source, width * 2);
        source += width * 2;
    }
    if (last) {
        ++generation;
        frame_ready = true;
    }
}

void usb_screen_panel_power(bool on)
{
    panel_on = on;
    if (mirror) {
        if (on) seed_frame = true;
        else memset(mirror, 0, FRAME_BYTES);
        ++generation;
    }
}

static bool write_line(const char *line, size_t size)
{
    return write(STDOUT_FILENO, line, size) == (ssize_t)size;
}

static void respond(uint8_t request, uint16_t **copy, uint32_t *previous)
{
    if (!*copy) *copy = heap_caps_malloc(FRAME_BYTES, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
    if (!*copy || esp_lv_adapter_lock(250) != ESP_OK) {
        write_line("@SC1 ERR busy\n", sizeof("@SC1 ERR busy\n") - 1);
        return;
    }
    if (!mirror) {
        mirror = heap_caps_calloc(1, FRAME_BYTES, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
        seed_frame = true;
    }
    if (!mirror) {
        esp_lv_adapter_unlock();
        write_line("@SC1 ERR memory\n", sizeof("@SC1 ERR memory\n") - 1);
        return;
    }
    if (seed_frame && panel_on) {
        lv_display_t *display = lv_display_get_default();
        lv_obj_invalidate(lv_display_get_screen_active(display));
        lv_obj_invalidate(lv_display_get_layer_top(display));
        // The ordinary LVGL task renders its own full frame on its own stack.
        frame_ready = false;
        seed_frame = false;
    }
    if (panel_on && !frame_ready) {
        esp_lv_adapter_unlock();
        write_line("@SC1 WAIT\n", sizeof("@SC1 WAIT\n") - 1);
        return;
    }
    uint32_t current = generation;
    bool unchanged = request == SCREEN_NEXT && *previous == current;
    if (!unchanged) memcpy(*copy, mirror, FRAME_BYTES);
    esp_lv_adapter_unlock();
    if (request == SCREEN_FULL && usb_touch_available()) {
        write_line("\n@TC1 READY\n", sizeof("\n@TC1 READY\n") - 1);
    }
    if (unchanged) screen_send_same(write_line, current);
    else if (screen_send_frame(write_line, "home-hub", *copy, WIDTH, HEIGHT, current))
        *previous = current;
}

static void usb_screen_task(void *arg)
{
    (void)arg;
    uint16_t *copy = NULL;
    uint32_t previous = 0;
    int64_t last_request = 0;
    char payload[USB_TOUCH_PAYLOAD + 1];
    int used = -1;
    size_t burst = 0;
    for (;;) {
        uint8_t bytes[64];
        ssize_t n = read(STDIN_FILENO, bytes, sizeof(bytes));
        for (ssize_t i = 0; i < n; ++i) {
            uint8_t c = bytes[i];
            if (c == SCREEN_FULL || c == SCREEN_NEXT) {
                used = -1;
                last_request = esp_timer_get_time();
                respond(c, &copy, &previous);
            } else if (c == USB_TOUCH_PREFIX) {
                used = 0;
            } else if (c == '\n' && used == USB_TOUCH_PAYLOAD) {
                payload[used] = 0;
                const char *status = usb_touch_submit(payload);
                char ack[56];
                int len = snprintf(ack, sizeof(ack), "\n@TC1 %s %s\n", payload, status);
                write_line(ack, (size_t)len);
                used = -1;
            } else if (used >= 0 && used < USB_TOUCH_PAYLOAD && c >= '0' && c <= 'f') {
                payload[used++] = (char)c;
            } else {
                used = -1;
            }
        }
        if (copy && esp_timer_get_time() - last_request > 5000000 &&
                   esp_lv_adapter_lock(50) == ESP_OK) {
            free(mirror);
            mirror = NULL;
            esp_lv_adapter_unlock();
            free(copy);
            copy = NULL;
        }
        // The unbuffered USB console can return a single byte per read even
        // with a complete packet in its FIFO. Drain it before the next tick.
        if (n > 0) burst += (size_t)n;
        if (n <= 0 || burst >= sizeof(bytes)) {
            burst = 0;
            vTaskDelay(1);
        }
    }
}

void usb_screen_start(void)
{
    if (xTaskCreate(usb_screen_task, "usb_screen", 5120, NULL, 3, NULL) != pdPASS)
        ESP_LOGE("usb_screen", "Could not start screen reader");
}
