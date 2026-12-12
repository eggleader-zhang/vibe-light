#include "ai_usage_view_state.h"

#include <stdio.h>
#include <string.h>

void ai_usage_selection_set(ai_usage_selection_t *selection,
                            const ai_usage_subscription_t *subscription)
{
    snprintf(selection->provider_id, sizeof(selection->provider_id), "%s", subscription->provider_id);
    snprintf(selection->account_id, sizeof(selection->account_id), "%s", subscription->account_id);
}

size_t ai_usage_selection_find(const ai_usage_selection_t *selection,
                               const ai_usage_snapshot_t *snapshot)
{
    for (size_t i = 0; i < snapshot->subscription_count; ++i) {
        const ai_usage_subscription_t *item = &snapshot->subscriptions[i];
        if (strcmp(selection->provider_id, item->provider_id) == 0 &&
            strcmp(selection->account_id, item->account_id) == 0) return i;
    }
    return SIZE_MAX;
}

static bool text_is(const char *text, const char *expected)
{
    return text != NULL && strcmp(text, expected) == 0;
}

static bool limit_is_prepaid(const ai_usage_limit_t *limit)
{
    return text_is(limit->window_kind, "prepaid") || text_is(limit->role, "balance");
}

bool ai_usage_limit_is_balance(const ai_usage_limit_t *limit)
{
    return limit_is_prepaid(limit) || text_is(limit->unit, "cents");
}

static bool limit_is_reset_card(const ai_usage_limit_t *limit)
{
    return text_is(limit->window_id, "reset_cards") || text_is(limit->window_id, "reset_credits") ||
           text_is(limit->window_id, "available_resets") ||
           text_is(limit->unit, "cards") || text_is(limit->unit, "resets");
}

static bool limit_is_extra(const ai_usage_limit_t *limit)
{
    return text_is(limit->window_id, "extra_credits") || text_is(limit->window_id, "purchased_usd") ||
           text_is(limit->window_id, "credits") || text_is(limit->window_id, "extra_balance") ||
           text_is(limit->window_id, "purchased_balance") || text_is(limit->window_id, "prepaid_balance") ||
           limit_is_prepaid(limit);
}

bool ai_usage_limit_is_auxiliary(const ai_usage_limit_t *limit)
{
    return limit_is_reset_card(limit) || limit_is_extra(limit) || text_is(limit->unit, "cents");
}

bool ai_usage_subscription_is_payg(const ai_usage_subscription_t *subscription)
{
    const char *provider_id = subscription->provider_id;
    if (text_is(provider_id, "deepseek.api") ||
        (provider_id != NULL && strncmp(provider_id, "deepseek.api.", sizeof("deepseek.api.") - 1) == 0)) {
        return true;
    }

    bool has_balance = false;
    for (size_t i = 0; i < subscription->limit_count; ++i) {
        const ai_usage_limit_t *limit = &subscription->limits[i];
        if (text_is(limit->window_kind, "rolling") || text_is(limit->window_kind, "calendar") ||
            text_is(limit->presentation_kind, "percent") || text_is(limit->unit, "percent") ||
            text_is(limit->unit, "basis_points") ||
            (limit->presentation_kind == NULL && limit->has_percent_remaining && !ai_usage_limit_is_auxiliary(limit))) {
            return false;
        }
        has_balance |= ai_usage_limit_is_balance(limit);
    }
    return has_balance;
}

static unsigned limit_priority(const ai_usage_limit_t *limit, bool payg)
{
    if (payg) {
        return ai_usage_limit_is_balance(limit) ? 0 : 1;
    }

    static const char *const periods[][4] = {
        {"rolling_5h", "primary_5h", "requests_5h", "5h"},
        {"rolling_2h", "requests_2h", "daily", "requests_24h"},
        {"weekly", "secondary_7d", "requests_weekly", "7d"},
        {"monthly", "requests_monthly", "month_total", "month_code"},
    };
    for (unsigned priority = 0; priority < sizeof(periods) / sizeof(periods[0]); ++priority) {
        for (size_t i = 0; i < sizeof(periods[0]) / sizeof(periods[0][0]); ++i) {
            const char *id = periods[priority][i];
            if (id != NULL && text_is(limit->window_id, id)) {
                return priority;
            }
        }
    }
    if (limit_is_reset_card(limit)) {
        return 4;
    }
    return limit_is_extra(limit) ? 5 : 6;
}

static size_t sort_limits(const ai_usage_subscription_t *subscription,
                          size_t *indices, size_t max_count, bool overview_only)
{
    bool payg = ai_usage_subscription_is_payg(subscription);
    unsigned last_priority = payg ? 1 : 6;
    size_t count = 0;
    /* 每个优先级按快照顺序扫描，即使输出空间不足也保留全局优先级。 */
    for (unsigned priority = 0; priority <= last_priority && count < max_count; ++priority) {
        for (size_t i = 0; i < subscription->limit_count && count < max_count; ++i) {
            const ai_usage_limit_t *limit = &subscription->limits[i];
            if ((!overview_only || (limit->has_overview && limit->show_in_overview)) &&
                limit_priority(limit, payg) == priority) {
                indices[count++] = i;
            }
        }
    }
    return count;
}

size_t ai_usage_sort_limits(const ai_usage_subscription_t *subscription,
                            size_t *out_indices, size_t max_count)
{
    return sort_limits(subscription, out_indices, max_count, false);
}

size_t ai_usage_overview_indices(const ai_usage_subscription_t *subscription,
                                 size_t indices[2])
{
    size_t fallback[2];
    size_t available = ai_usage_sort_limits(subscription, fallback, 2);
    size_t count = sort_limits(subscription, indices, 2, true);
    for (size_t i = 0; i < available && count < 2; ++i) {
        if (count == 0 || indices[0] != fallback[i]) {
            indices[count++] = fallback[i];
        }
    }
    return count;
}

bool ai_usage_refresh_active(const ai_usage_refresh_state_t *state)
{
    return state->phase >= AI_REFRESH_WAITING && state->phase <= AI_REFRESH_TRANSFERRING;
}

void ai_usage_refresh_begin(ai_usage_refresh_state_t *state, const char *provider_id,
                            const char *account_id, uint64_t now_ms)
{
    *state = (ai_usage_refresh_state_t){.phase = AI_REFRESH_WAITING, .updated_ms = now_ms};
    snprintf(state->target.provider_id, sizeof(state->target.provider_id), "%s", provider_id != NULL ? provider_id : "");
    snprintf(state->target.account_id, sizeof(state->target.account_id), "%s", account_id != NULL ? account_id : "");
}

bool ai_usage_refresh_bind(ai_usage_refresh_state_t *state, const char *request_id, uint64_t now_ms)
{
    if (state->phase != AI_REFRESH_WAITING || state->request_id[0] != '\0' || request_id == NULL) return false;
    size_t length = strlen(request_id);
    if (length == 0 || length >= sizeof(state->request_id)) return false;

    memcpy(state->request_id, request_id, length + 1);
    state->started_ms = now_ms;
    state->updated_ms = now_ms;
    return true;
}

bool ai_usage_refresh_receive(ai_usage_refresh_state_t *state, const char *request_id,
                              ai_usage_refresh_phase_t phase, uint64_t now_ms)
{
    ai_usage_refresh_tick(state, now_ms);
    /* 忽略重连时重放的旧阶段及其他请求的反馈。 */
    if (!ai_usage_refresh_active(state) || state->request_id[0] == '\0' || request_id == NULL ||
        strcmp(request_id, state->request_id) != 0 || phase < state->phase || phase > AI_REFRESH_FAILED) {
        return false;
    }
    ai_usage_refresh_finish(state, phase, now_ms);
    return true;
}

void ai_usage_refresh_finish(ai_usage_refresh_state_t *state,
                              ai_usage_refresh_phase_t phase, uint64_t now_ms)
{
    state->phase = phase;
    state->updated_ms = now_ms;
}

void ai_usage_refresh_tick(ai_usage_refresh_state_t *state, uint64_t now_ms)
{
    if (now_ms < state->updated_ms) return;
    if (ai_usage_refresh_active(state)) {
        if (state->request_id[0] != '\0' && now_ms - state->started_ms >= AI_USAGE_REFRESH_TIMEOUT_MS) {
            ai_usage_refresh_finish(state, AI_REFRESH_TIMEOUT, now_ms);
        }
    } else if (state->phase != AI_REFRESH_IDLE && now_ms - state->updated_ms >= 10000) {
        /* 清除已显示十秒的结果，恢复快照摘要。 */
        *state = (ai_usage_refresh_state_t){0};
    }
}

const char *ai_usage_refresh_text(ai_usage_refresh_phase_t phase)
{
    switch (phase) {
    case AI_REFRESH_WAITING: return "等待云端响应...";
    case AI_REFRESH_QUERYING: return "正在查询额度...";
    case AI_REFRESH_TRANSFERRING: return "正在接收更新...";
    case AI_REFRESH_DONE: return "刷新完成";
    case AI_REFRESH_AUTH_REQUIRED: return "请在网页控制台登录";
    case AI_REFRESH_PARTIAL: return "部分更新 · 请看网页";
    case AI_REFRESH_FAILED: return "刷新失败 · 点击重试";
    case AI_REFRESH_OFFLINE: return "云端离线";
    case AI_REFRESH_UNCONFIGURED: return "请先配置云端访问";
    case AI_REFRESH_TIMEOUT: return "刷新超时 · 点击重试";
    case AI_REFRESH_IDLE: default: return "";
    }
}
