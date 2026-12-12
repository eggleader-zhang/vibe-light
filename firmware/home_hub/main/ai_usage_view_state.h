#pragma once

#include "ai_usage_model.h"

/* v1 和 v2 快照每个订阅最多包含八个窗口。 */
enum { AI_USAGE_MAX_LIMITS = 8 };

/* 复制账号标识，快照替换后原字符串可能已释放。 */
typedef struct {
    char provider_id[41];
    char account_id[41];
} ai_usage_selection_t;

void ai_usage_selection_set(ai_usage_selection_t *selection,
                            const ai_usage_subscription_t *subscription);
size_t ai_usage_selection_find(const ai_usage_selection_t *selection,
                               const ai_usage_snapshot_t *snapshot);
bool ai_usage_limit_is_balance(const ai_usage_limit_t *limit);
bool ai_usage_limit_is_auxiliary(const ai_usage_limit_t *limit);
bool ai_usage_subscription_is_payg(const ai_usage_subscription_t *subscription);
size_t ai_usage_sort_limits(const ai_usage_subscription_t *subscription,
                            size_t *out_indices, size_t max_count);
size_t ai_usage_overview_indices(const ai_usage_subscription_t *subscription,
                                 size_t indices[2]);

typedef enum {
    AI_REFRESH_IDLE = 0,
    AI_REFRESH_WAITING = 1,
    AI_REFRESH_QUERYING = 2,
    AI_REFRESH_TRANSFERRING = 3,
    AI_REFRESH_DONE = 4,
    AI_REFRESH_AUTH_REQUIRED = 5,
    AI_REFRESH_PARTIAL = 6,
    AI_REFRESH_FAILED = 7,
    AI_REFRESH_OFFLINE = 8,
    AI_REFRESH_UNCONFIGURED = 9,
    AI_REFRESH_TIMEOUT = 10,
} ai_usage_refresh_phase_t;

#define AI_USAGE_REFRESH_ID_CAPACITY 129
#define AI_USAGE_REFRESH_TIMEOUT_MS 45000u

typedef struct {
    char request_id[AI_USAGE_REFRESH_ID_CAPACITY];
    ai_usage_selection_t target; /* 两个标识都为空时刷新全部账号。 */
    ai_usage_refresh_phase_t phase;
    uint64_t started_ms;
    uint64_t updated_ms;
} ai_usage_refresh_state_t;

bool ai_usage_refresh_active(const ai_usage_refresh_state_t *state);
void ai_usage_refresh_begin(ai_usage_refresh_state_t *state, const char *provider_id,
                            const char *account_id, uint64_t now_ms);
bool ai_usage_refresh_bind(ai_usage_refresh_state_t *state, const char *request_id, uint64_t now_ms);
bool ai_usage_refresh_receive(ai_usage_refresh_state_t *state, const char *request_id,
                              ai_usage_refresh_phase_t phase, uint64_t now_ms);
void ai_usage_refresh_finish(ai_usage_refresh_state_t *state,
                              ai_usage_refresh_phase_t phase, uint64_t now_ms);
void ai_usage_refresh_tick(ai_usage_refresh_state_t *state, uint64_t now_ms);
const char *ai_usage_refresh_text(ai_usage_refresh_phase_t phase);
