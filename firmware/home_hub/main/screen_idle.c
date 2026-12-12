#include "screen_idle.h"

void screen_idle_note_activity(screen_idle_t *idle, int64_t now_us)
{
    idle->last_activity_us = now_us;
}

void screen_idle_set_external_power(screen_idle_t *idle, bool connected,
                                    int64_t now_us)
{
    if (idle->external_power != connected) {
        idle->external_power = connected;
        /* Start a full battery timeout after unplugging, even after hours
         * on a charger without touching the screen. */
        screen_idle_note_activity(idle, now_us);
    }
}

bool screen_idle_timeout_due(const screen_idle_t *idle, uint32_t timeout_seconds,
                              int64_t now_us)
{
    return !idle->external_power && timeout_seconds != 0 &&
           now_us - idle->last_activity_us >=
               (int64_t)timeout_seconds * 1000000;
}
