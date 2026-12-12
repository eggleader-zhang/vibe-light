#pragma once

#include <stdbool.h>
#include <stdint.h>

typedef struct {
    int64_t last_activity_us;
    bool external_power;
} screen_idle_t;

void screen_idle_note_activity(screen_idle_t *idle, int64_t now_us);
void screen_idle_set_external_power(screen_idle_t *idle, bool connected,
                                    int64_t now_us);
bool screen_idle_timeout_due(const screen_idle_t *idle, uint32_t timeout_seconds,
                              int64_t now_us);
