#pragma once

#include <stdbool.h>
#include <stddef.h>
#include "lvgl.h"

/* The adapter supplies tightly packed RGB565 pixels, already byte-swapped
 * for QSPI. Rotating uint16_t pixels preserves that byte order. Scratch must
 * remain alive until this flush's panel IO completion callback runs. */
bool screen_rotation_prepare(lv_display_t *display, const lv_area_t *logical,
                             const void *pixels, void *scratch, size_t capacity,
                             lv_area_t *physical, const void **rotated_pixels);
