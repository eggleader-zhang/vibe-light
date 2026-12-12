#include "orientation_filter.h"
#include "screen_rotation.h"

#include <assert.h>
#include <stdio.h>
#include <string.h>

#define SIDE 480
#define TILE_PIXELS (SIDE * 12)

static uint16_t source[TILE_PIXELS];
static uint16_t guarded[TILE_PIXELS + 2];

static void check_tile(lv_display_t *display, lv_area_t logical)
{
    int width = lv_area_get_width(&logical);
    int height = lv_area_get_height(&logical);
    size_t count = (size_t)width * height;
    assert(count <= TILE_PIXELS);
    for (size_t i = 0; i < count; ++i) {
        /* Asymmetric byte patterns also catch unintended RGB565 swapping. */
        source[i] = (uint16_t)(0xA501 ^ i);
    }
    memset(guarded, 0, sizeof(guarded));
    guarded[0] = 0xBEEF;
    guarded[count + 1] = 0xCAFE;
    lv_area_t physical;
    const void *pixels = NULL;
    assert(screen_rotation_prepare(display, &logical, source, guarded + 1,
                                    count * 2, &physical, &pixels));
    assert(lv_area_get_size(&physical) == count);
    assert(physical.x1 >= 0 && physical.y1 >= 0 &&
           physical.x2 < SIDE && physical.y2 < SIDE);
    const uint16_t *output = pixels;
    size_t index = 0;
    for (int y = physical.y1; y <= physical.y2; ++y) {
        for (int x = physical.x1; x <= physical.x2; ++x) {
            /* A touch on each emitted pixel must hit its original UI point.
             * This uses the real LVGL input transform, not a mock. */
            lv_point_t touch = {x, y};
            lv_display_rotate_point(display, &touch);
            assert(touch.x >= logical.x1 && touch.x <= logical.x2);
            assert(touch.y >= logical.y1 && touch.y <= logical.y2);
            size_t original = (touch.y - logical.y1) * width + touch.x - logical.x1;
            assert(output[index++] == source[original]);
        }
    }
    assert(guarded[0] == 0xBEEF && guarded[count + 1] == 0xCAFE);
}

int main(void)
{
    lv_init();
    lv_display_t *display = lv_display_create(SIDE, SIDE);
    assert(display != NULL);
    lv_display_set_color_format(display, LV_COLOR_FORMAT_RGB565);
    const lv_area_t tiles[] = {
        {0, 0, 479, 11}, {0, 468, 479, 479},
        {0, 0, 11, 479}, {468, 0, 479, 479},
        {32, 94, 447, 103}, {110, 70, 139, 109},
        {0, 0, 1, 1}, {478, 478, 479, 479},
    };
    for (unsigned rotation = 0; rotation < 4; ++rotation) {
        lv_display_set_rotation(display, (lv_display_rotation_t)rotation);
        for (size_t t = 0; t < sizeof(tiles) / sizeof(tiles[0]); ++t) {
            check_tile(display, tiles[t]);
        }
    }

    /* Device pose in clockwise quarter turns, derived from the PCB's +X
     * right/+Y up markings. An off-centre marker must remain at the same
     * world position after combining gravity selection and pixel rotation. */
    const float acceleration[4][2] = {{0, 1}, {-1, 0}, {0, -1}, {1, 0}};
    for (unsigned pose = 0; pose < 4; ++pose) {
        orientation_filter_t filter;
        orientation_filter_reset(&filter);
        unsigned selected = 99;
        bool changed = false;
        for (int64_t ms = 0; ms <= 500; ms += 50) {
            changed |= orientation_filter_update(&filter,
                acceleration[pose][0], -acceleration[pose][1], 0,
                ms, (pose + 1) % 4, &selected);
        }
        assert(changed && selected == pose);
        lv_display_set_rotation(display, (lv_display_rotation_t)selected);
        lv_area_t logical = {123, 45, 123, 45}, physical;
        const void *pixels;
        assert(screen_rotation_prepare(display, &logical, source, guarded + 1,
                                        2, &physical, &pixels));
        int x = physical.x1, y = physical.y1;
        for (unsigned i = 0; i < pose; ++i) {
            int next_x = SIDE - 1 - y;
            y = x;
            x = next_x;
        }
        assert(x == logical.x1 && y == logical.y1);
    }

    lv_area_t logical = {0, 0, 479, 11}, physical;
    const void *pixels;
    lv_display_set_rotation(display, LV_DISPLAY_ROTATION_90);
    assert(!screen_rotation_prepare(display, &logical, source, guarded + 1,
                                     sizeof(source) - 1, &physical, &pixels));
    assert(!screen_rotation_prepare(display, &logical, source, source,
                                     sizeof(source), &physical, &pixels));
    logical.x2 = SIDE;
    assert(!screen_rotation_prepare(display, &logical, source, guarded + 1,
                                     sizeof(source), &physical, &pixels));
    logical.x2 = SIDE - 1;
    lv_display_set_rotation(display, LV_DISPLAY_ROTATION_0);
    assert(screen_rotation_prepare(display, &logical, source, NULL, 0,
                                    &physical, &pixels));
    assert(pixels == source);
    lv_display_delete(display);
    lv_deinit();
    puts("Rotation: four device poses, partial-flush pixels, touch inverse, RGB565 byte order and buffer bounds passed");
    return 0;
}
