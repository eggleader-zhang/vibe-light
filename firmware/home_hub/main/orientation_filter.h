#pragma once

#include <stdbool.h>
#include <stdint.h>

/* Quarter turns use LVGL's convention: 90 means the image turns CCW.
 * Inputs are accelerometer g in the unrotated screen's right/down basis. */
typedef struct {
    float x, y, z;
    int candidate;
    int64_t candidate_since_ms;
    int64_t last_sample_ms;
    bool initialized;
} orientation_filter_t;

void orientation_filter_reset(orientation_filter_t *filter);
bool orientation_filter_update(orientation_filter_t *filter,
                               float x, float y, float z, int64_t now_ms,
                               unsigned current, unsigned *next);
