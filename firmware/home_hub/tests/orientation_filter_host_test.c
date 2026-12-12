#include "orientation_filter.h"

#include <assert.h>
#include <math.h>
#include <stdio.h>

static bool feed(orientation_filter_t *filter, float x, float y, float z,
                 int64_t *time_ms, unsigned current, unsigned *next,
                 unsigned count)
{
    bool changed = false;
    for (unsigned i = 0; i < count; ++i) {
        changed |= orientation_filter_update(filter, x, y, z, *time_ms,
                                               current, next);
        *time_ms += 50;
    }
    return changed;
}

int main(void)
{
    /* All four upright edges, approached from every existing direction. */
    const float edges[4][3] = {
        {0, -1, 0}, {-1, 0, 0}, {0, 1, 0}, {1, 0, 0},
    };
    orientation_filter_t filter;
    unsigned next = 99;
    int64_t time_ms;
    for (unsigned from = 0; from < 4; ++from) {
        for (unsigned to = 0; to < 4; ++to) {
            orientation_filter_reset(&filter);
            time_ms = 0;
            assert(!feed(&filter, edges[to][0], edges[to][1], edges[to][2],
                         &time_ms, from, &next, 9));
            bool changed = feed(&filter, edges[to][0], edges[to][1], edges[to][2],
                                 &time_ms, from, &next, 1);
            assert(changed == (from != to));
            if (changed) assert(next == to);
        }
    }
    orientation_filter_reset(&filter);
    time_ms = 0;
    /* Flat face-up/down, diagonal ambiguity, freefall and shaking must hold. */
    const float ambiguous[][3] = {
        {0, 0, 1}, {0, 0, -1}, {0.7f, 0.7f, 0},
        {0, 0, 0}, {2, 0, 0}, {NAN, 0, 1}, {INFINITY, 0, 0},
    };
    for (unsigned i = 0; i < sizeof(ambiguous) / sizeof(ambiguous[0]); ++i) {
        orientation_filter_reset(&filter);
        assert(!feed(&filter, ambiguous[i][0], ambiguous[i][1], ambiguous[i][2],
                     &time_ms, 0, &next, 30));
    }
    /* A brief tilt followed by flat cannot complete a pending turn. */
    orientation_filter_reset(&filter);
    assert(!feed(&filter, -1, 0, 0, &time_ms, 0, &next, 8));
    assert(!feed(&filter, 0, 0, 1, &time_ms, 0, &next, 30));
    /* A long sleep/I2C gap must require fresh stable samples after waking. */
    orientation_filter_reset(&filter);
    assert(!feed(&filter, -1, 0, 0, &time_ms, 0, &next, 8));
    time_ms += 60000;
    assert(!feed(&filter, -1, 0, 0, &time_ms, 0, &next, 9));
    assert(feed(&filter, -1, 0, 0, &time_ms, 0, &next, 1) && next == 1);
    /* A normal tilted stand with sensor noise still settles reliably. */
    orientation_filter_reset(&filter);
    for (int i = 0; i < 30; ++i) {
        bool changed = orientation_filter_update(&filter, -0.8f,
            (i % 2 ? 0.03f : -0.03f), 0.6f, time_ms, 0, &next);
        time_ms += 50;
        if (i < 9) assert(!changed);
        else assert(changed && next == 1);
    }
    puts("Orientation: 4 edges, debounce, flat/diagonal, motion rejection, wake gap, noise passed");
    return 0;
}
