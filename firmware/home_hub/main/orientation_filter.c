#include "orientation_filter.h"

#include <math.h>
#include <string.h>

void orientation_filter_reset(orientation_filter_t *filter)
{
    memset(filter, 0, sizeof(*filter));
    filter->candidate = -1;
}

bool orientation_filter_update(orientation_filter_t *filter,
                               float x, float y, float z, int64_t now_ms,
                               unsigned current, unsigned *next)
{
    float magnitude = x * x + y * y + z * z;
    if (!isfinite(magnitude) || magnitude < 0.49f || magnitude > 1.69f) {
        /* A shake/free fall is not a new orientation. */
        orientation_filter_reset(filter);
        return false;
    }
    if (filter->initialized &&
        (now_ms < filter->last_sample_ms ||
         now_ms - filter->last_sample_ms > 250)) {
        orientation_filter_reset(filter);
    }
    if (!filter->initialized) {
        filter->x = x;
        filter->y = y;
        filter->z = z;
        filter->initialized = true;
    } else {
        filter->x += 0.3f * (x - filter->x);
        filter->y += 0.3f * (y - filter->y);
        filter->z += 0.3f * (z - filter->z);
    }
    filter->last_sample_ms = now_ms;

    float ax = fabsf(filter->x);
    float ay = fabsf(filter->y);
    float major = fmaxf(ax, ay);
    float minor = fminf(ax, ay);
    /* Require a clearly upright edge; retain the current direction when
     * flat or near a diagonal, including while passing through flat. */
    if (x * x + y * y < 0.30f || ax * ax + ay * ay < 0.30f ||
        major < minor * 1.35f) {
        filter->candidate = -1;
        return false;
    }
    int candidate = ax > ay ? (filter->x < 0 ? 1 : 3)
                            : (filter->y < 0 ? 0 : 2);
    if ((unsigned)candidate == current) {
        filter->candidate = -1;
        return false;
    }
    if (candidate != filter->candidate) {
        filter->candidate = candidate;
        filter->candidate_since_ms = now_ms;
        return false;
    }
    if (now_ms - filter->candidate_since_ms < 450) {
        return false;
    }
    *next = (unsigned)candidate;
    return true;
}
