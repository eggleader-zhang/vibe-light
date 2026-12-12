#include "screen_idle.h"

#include <assert.h>
#include <stdio.h>

#define SECONDS(value) ((int64_t)(value) * 1000000)

int main(void)
{
    const uint32_t timeouts[] = {15, 30, 60, 300, 600};
    for (unsigned i = 0; i < sizeof(timeouts) / sizeof(timeouts[0]); ++i) {
        uint32_t timeout = timeouts[i];
        screen_idle_t idle = {0};
        screen_idle_note_activity(&idle, SECONDS(10));
        assert(!screen_idle_timeout_due(&idle, timeout,
                                         SECONDS(10 + timeout) - 1));
        assert(screen_idle_timeout_due(&idle, timeout, SECONDS(10 + timeout)));

        /* Connecting at the timeout boundary must win over auto-off. */
        screen_idle_set_external_power(&idle, true, SECONDS(10 + timeout));
        assert(!screen_idle_timeout_due(&idle, timeout, SECONDS(10 + timeout)));
        assert(!screen_idle_timeout_due(&idle, timeout, SECONDS(86400)));
        /* A fully charged battery keeps the same external-power state. */
        screen_idle_set_external_power(&idle, true, SECONDS(86400));
        assert(!screen_idle_timeout_due(&idle, timeout, SECONDS(172800)));

        /* Unplugging starts a complete timeout on both active/lock screens. */
        screen_idle_set_external_power(&idle, false, SECONDS(172800));
        assert(!screen_idle_timeout_due(&idle, timeout, SECONDS(172800)));
        assert(!screen_idle_timeout_due(&idle, timeout,
                                         SECONDS(172800 + timeout) - 1));
        /* Repeated battery readings must not restart the countdown. */
        screen_idle_set_external_power(&idle, false, SECONDS(172801));
        assert(screen_idle_timeout_due(&idle, timeout,
                                        SECONDS(172800 + timeout)));
        screen_idle_note_activity(&idle, SECONDS(172800 + timeout));
        assert(!screen_idle_timeout_due(&idle, timeout,
                                         SECONDS(172800 + timeout + 1)));
    }

    screen_idle_t idle = {0};
    assert(!screen_idle_timeout_due(&idle, 0, SECONDS(86400)));
    screen_idle_set_external_power(&idle, true, SECONDS(86400));
    screen_idle_set_external_power(&idle, false, SECONDS(172800));
    assert(!screen_idle_timeout_due(&idle, 0, SECONDS(259200)));
    /* Repeated plug/unplug cycles use the last disconnection as the origin. */
    screen_idle_set_external_power(&idle, true, SECONDS(259201));
    screen_idle_set_external_power(&idle, false, SECONDS(259210));
    screen_idle_set_external_power(&idle, true, SECONDS(259220));
    screen_idle_set_external_power(&idle, false, SECONDS(259230));
    assert(!screen_idle_timeout_due(&idle, 30, SECONDS(259259)));
    assert(screen_idle_timeout_due(&idle, 30, SECONDS(259260)));
    puts("PASS: battery timeouts, charger hold, full charge, unplug grace, activity, never, reconnect");
    return 0;
}
