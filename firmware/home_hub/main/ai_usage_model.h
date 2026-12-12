#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

typedef enum {
    AI_USAGE_STATUS_OK,
    AI_USAGE_STATUS_STALE,
    AI_USAGE_STATUS_SIGN_IN,
    AI_USAGE_STATUS_RATE_LIMITED,
    AI_USAGE_STATUS_ERROR,
} ai_usage_status_t;

typedef struct {
    const char *window_id;
    const char *label;
    const char *window_kind;
    const char *unit;
    uint16_t percent_remaining_bp;
    uint32_t reset_at;
    ai_usage_status_t status;
    bool has_percent_remaining;
    bool has_reset_at;
    bool exceeded;
    /* 通用展示字段，未知类别和角色按文本显示。 */
    const char *value_text;
    const char *presentation_kind;
    const char *role;
    const char *pool_id;
    const char *amount;
    const char *currency;
    const char *status_text;
    const char *tone;
    const char *group_title;
    bool has_overview;
    bool show_in_overview;
    bool is_blocking;
    bool is_unlimited;
    uint64_t remaining;
    bool has_remaining;
} ai_usage_limit_t;

typedef struct {
    const char *provider_id;
    const char *account_id;
    const char *name;
    const char *source;
    const char *message;
    uint32_t last_updated_at;
    ai_usage_status_t status;
    const ai_usage_limit_t *limits;
    size_t limit_count;
    uint16_t omitted_windows;
} ai_usage_subscription_t;

typedef struct {
    uint16_t schema_version;
    uint32_t snapshot_id;
    uint32_t generated_at;
    const ai_usage_subscription_t *subscriptions;
    size_t subscription_count;
} ai_usage_snapshot_t;

typedef enum {
    AI_USAGE_DEMO_MIXED,
    AI_USAGE_DEMO_ERRORS,
    AI_USAGE_DEMO_EMPTY,
    AI_USAGE_DEMO_COUNT,
} ai_usage_demo_mode_t;

const ai_usage_snapshot_t *ai_usage_demo_snapshot(ai_usage_demo_mode_t mode);
const char *ai_usage_demo_mode_label(ai_usage_demo_mode_t mode);
const char *ai_usage_status_label(ai_usage_status_t status);
bool ai_usage_status_is_alert(ai_usage_status_t status);
