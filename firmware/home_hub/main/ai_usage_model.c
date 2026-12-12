#include "ai_usage_model.h"

#define ARRAY_SIZE(array) (sizeof(array) / sizeof((array)[0]))

/* The values mirror protocol/fixtures/valid-three-providers.source.json.
 * They are deliberately synthetic and contain no account credentials. */
static const ai_usage_limit_t s_openai_limits[] = {
    {
        .window_id = "primary_5h",
        .label = "5 hours",
        .window_kind = "rolling",
        .unit = "basis_points",
        .percent_remaining_bp = 5700,
        .reset_at = 1788072000,
        .status = AI_USAGE_STATUS_OK,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
    {
        .window_id = "secondary_7d",
        .label = "7 days",
        .window_kind = "rolling",
        .unit = "basis_points",
        .percent_remaining_bp = 8200,
        .reset_at = 1788480000,
        .status = AI_USAGE_STATUS_OK,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
};

static const ai_usage_limit_t s_kimi_limits[] = {
    {
        .window_id = "rolling_5h",
        .label = "5 hours",
        .window_kind = "rolling",
        .unit = "basis_points",
        .percent_remaining_bp = 7900,
        .reset_at = 1788075600,
        .status = AI_USAGE_STATUS_STALE,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
    {
        .window_id = "weekly",
        .label = "Weekly",
        .window_kind = "calendar",
        .unit = "basis_points",
        .percent_remaining_bp = 3600,
        .reset_at = 1788480000,
        .status = AI_USAGE_STATUS_STALE,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
};

static const ai_usage_limit_t s_opencode_limits[] = {
    {
        .window_id = "rolling_5h",
        .label = "5 hours",
        .window_kind = "rolling",
        .unit = "basis_points",
        .percent_remaining_bp = 0,
        .reset_at = 1788068400,
        .status = AI_USAGE_STATUS_RATE_LIMITED,
        .has_percent_remaining = true,
        .has_reset_at = true,
        .exceeded = true,
    },
    {
        .window_id = "weekly",
        .label = "Weekly",
        .window_kind = "calendar",
        .unit = "basis_points",
        .percent_remaining_bp = 6000,
        .reset_at = 1788480000,
        .status = AI_USAGE_STATUS_OK,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
    {
        .window_id = "monthly",
        .label = "Monthly",
        .window_kind = "calendar",
        .unit = "basis_points",
        .percent_remaining_bp = 7500,
        .reset_at = 1790793600,
        .status = AI_USAGE_STATUS_OK,
        .has_percent_remaining = true,
        .has_reset_at = true,
    },
};

static const ai_usage_subscription_t s_mixed_subscriptions[] = {
    {
        .provider_id = "openai.codex",
        .account_id = "personal-demo",
        .name = "ChatGPT / Codex",
        .source = "demo",
        .message = "Personal subscription demo",
        .last_updated_at = 1788061140,
        .status = AI_USAGE_STATUS_OK,
        .limits = s_openai_limits,
        .limit_count = ARRAY_SIZE(s_openai_limits),
    },
    {
        .provider_id = "kimi.coding_plan",
        .account_id = "personal-demo",
        .name = "Kimi Coding Plan",
        .source = "demo",
        .message = "Waiting for cloud sync",
        .last_updated_at = 1788057600,
        .status = AI_USAGE_STATUS_STALE,
        .limits = s_kimi_limits,
        .limit_count = ARRAY_SIZE(s_kimi_limits),
    },
    {
        .provider_id = "opencode.go",
        .account_id = "personal-demo",
        .name = "OpenCode Go",
        .source = "demo",
        .message = "5-hour window is over the limit",
        .last_updated_at = 1788061180,
        .status = AI_USAGE_STATUS_RATE_LIMITED,
        .limits = s_opencode_limits,
        .limit_count = ARRAY_SIZE(s_opencode_limits),
    },
};

static const ai_usage_subscription_t s_error_subscriptions[] = {
    {
        .provider_id = "openai.codex",
        .account_id = "personal-demo",
        .name = "ChatGPT / Codex",
        .source = "demo",
        .message = "Sign in via web console",
        .last_updated_at = 1788061200,
        .status = AI_USAGE_STATUS_SIGN_IN,
    },
    {
        .provider_id = "kimi.coding_plan",
        .account_id = "personal-demo",
        .name = "Kimi Coding Plan",
        .source = "demo",
        .message = "Provider request failed",
        .last_updated_at = 1788057600,
        .status = AI_USAGE_STATUS_ERROR,
    },
    {
        .provider_id = "opencode.go",
        .account_id = "personal-demo",
        .name = "OpenCode Go",
        .source = "demo",
        .message = "Cached data is out of date",
        .last_updated_at = 1787974800,
        .status = AI_USAGE_STATUS_STALE,
        .limits = &s_opencode_limits[1],
        .limit_count = 1,
    },
};

static const ai_usage_snapshot_t s_snapshots[AI_USAGE_DEMO_COUNT] = {
    [AI_USAGE_DEMO_MIXED] = {
        .schema_version = 1,
        .snapshot_id = 42,
        .generated_at = 1788061200,
        .subscriptions = s_mixed_subscriptions,
        .subscription_count = ARRAY_SIZE(s_mixed_subscriptions),
    },
    [AI_USAGE_DEMO_ERRORS] = {
        .schema_version = 1,
        .snapshot_id = 43,
        .generated_at = 1788061200,
        .subscriptions = s_error_subscriptions,
        .subscription_count = ARRAY_SIZE(s_error_subscriptions),
    },
    [AI_USAGE_DEMO_EMPTY] = {
        .schema_version = 1,
        .snapshot_id = 44,
        .generated_at = 1788061200,
    },
};

const ai_usage_snapshot_t *ai_usage_demo_snapshot(ai_usage_demo_mode_t mode)
{
    if (mode < 0 || mode >= AI_USAGE_DEMO_COUNT) {
        mode = AI_USAGE_DEMO_MIXED;
    }
    return &s_snapshots[mode];
}

const char *ai_usage_demo_mode_label(ai_usage_demo_mode_t mode)
{
    switch (mode) {
    case AI_USAGE_DEMO_MIXED:
        return "Mixed";
    case AI_USAGE_DEMO_ERRORS:
        return "Errors";
    case AI_USAGE_DEMO_EMPTY:
        return "Empty";
    default:
        return "Mixed";
    }
}

const char *ai_usage_status_label(ai_usage_status_t status)
{
    switch (status) {
    case AI_USAGE_STATUS_OK:
        return "可用";
    case AI_USAGE_STATUS_STALE:
        return "缓存";
    case AI_USAGE_STATUS_SIGN_IN:
        return "需登录";
    case AI_USAGE_STATUS_RATE_LIMITED:
        return "受限";
    case AI_USAGE_STATUS_ERROR:
        return "异常";
    default:
        return "未知";
    }
}

bool ai_usage_status_is_alert(ai_usage_status_t status)
{
    return status != AI_USAGE_STATUS_OK;
}
