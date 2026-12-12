#pragma once

#include <stddef.h>
#include <stdlib.h>

#ifdef ESP_PLATFORM
#include "esp_heap_caps.h"
#endif

/* Snapshot data is never used by DMA/ISRs. Keep even its small JSON nodes out
 * of internal RAM, which the radio, FreeRTOS locks and LCD bounce buffers need.
 * Exhausted PSRAM must fail the transfer, not consume the radio's reserve. */
static inline void *ai_usage_data_malloc(size_t size)
{
#ifdef ESP_PLATFORM
    return heap_caps_malloc(size, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
#else
    return malloc(size);
#endif
}

static inline void *ai_usage_data_calloc(size_t count, size_t size)
{
#ifdef ESP_PLATFORM
    return heap_caps_calloc(count, size, MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT);
#else
    return calloc(count, size);
#endif
}
