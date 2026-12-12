#include "screen_rotation.h"

#include "src/draw/sw/lv_draw_sw_utils.h"

bool screen_rotation_prepare(lv_display_t *display, const lv_area_t *logical,
                             const void *pixels, void *scratch, size_t capacity,
                             lv_area_t *physical, const void **rotated_pixels)
{
    if (display == NULL || logical == NULL || pixels == NULL ||
        physical == NULL || rotated_pixels == NULL ||
        lv_display_get_color_format(display) != LV_COLOR_FORMAT_RGB565 ||
        logical->x1 < 0 || logical->y1 < 0 ||
        logical->x2 < logical->x1 || logical->y2 < logical->y1 ||
        logical->x2 >= lv_display_get_horizontal_resolution(display) ||
        logical->y2 >= lv_display_get_vertical_resolution(display)) {
        return false;
    }
    *physical = *logical;
    *rotated_pixels = pixels;
    lv_display_rotation_t rotation = lv_display_get_rotation(display);
    if (rotation == LV_DISPLAY_ROTATION_0) {
        return true;
    }
    int32_t width = lv_area_get_width(logical);
    int32_t height = lv_area_get_height(logical);
    if (scratch == NULL || scratch == pixels ||
        (size_t)width * height > capacity / sizeof(uint16_t)) {
        return false;
    }
    /* Use the inverse of LVGL's touch-point rotation for the flush area and
     * pixels. Leave the CO5300 in its working, unrotated board orientation. */
    lv_display_rotate_area(display, physical);
    lv_draw_sw_rotate(pixels, scratch, width, height,
                      width * sizeof(uint16_t),
                      lv_area_get_width(physical) * sizeof(uint16_t),
                      rotation, LV_COLOR_FORMAT_RGB565);
    *rotated_pixels = scratch;
    return true;
}
