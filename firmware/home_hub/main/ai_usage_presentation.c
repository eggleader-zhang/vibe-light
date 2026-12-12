#include "ai_usage_presentation.h"

#include <inttypes.h>
#include <stdio.h>
#include <string.h>
#include <strings.h>
#include "ai_usage_view_state.h"

#define ARRAY_SIZE(array) (sizeof(array) / sizeof((array)[0]))

typedef struct {
    const char *english;
    const char *chinese;
} text_translation_t;

static const char *translate_text(const char *text, const text_translation_t *translations, size_t count)
{
    if (text != NULL) {
        for (size_t i = 0; i < count; ++i) {
            if (strcasecmp(text, translations[i].english) == 0) return translations[i].chinese;
        }
    }
    return NULL;
}

static bool contains_non_ascii(const char *text)
{
    for (const unsigned char *byte = (const unsigned char *)text; *byte != '\0'; ++byte) {
        if (*byte >= 0x80) return true;
    }
    return false;
}

void ai_usage_clock_anchor(ai_usage_clock_t *clock, uint32_t epoch, uint64_t monotonic_ms)
{
    clock->epoch_seconds = epoch;
    clock->monotonic_ms = monotonic_ms;
    clock->valid = epoch > 0;
}

bool ai_usage_clock_now(const ai_usage_clock_t *clock, uint64_t monotonic_ms, uint32_t *epoch)
{
    if (!clock->valid || monotonic_ms < clock->monotonic_ms) return false;
    uint64_t now = clock->epoch_seconds + (monotonic_ms - clock->monotonic_ms) / 1000;
    if (now > UINT32_MAX) return false;
    *epoch = (uint32_t)now;
    return true;
}

bool ai_usage_limit_has_progress(const ai_usage_limit_t *limit)
{
    return !limit->is_unlimited && limit->has_percent_remaining && !ai_usage_limit_is_auxiliary(limit) &&
        (limit->presentation_kind == NULL || strcmp(limit->presentation_kind, "percent") == 0);
}

static const char *translate_label(const char *text, const ai_usage_limit_t *limit)
{
    static const text_translation_t translations[] = {
        {"primary_5h", "5小时"}, {"rolling_5h", "5小时"}, {"requests_5h", "5小时"},
        {"5h", "5小时"}, {"5 hours", "5小时"}, {"5-hour limit", "5小时"},
        {"rolling_2h", "2小时"}, {"requests_2h", "2小时"}, {"2 hours", "2小时"},
        {"daily", "24小时"}, {"requests_24h", "24小时"}, {"24 hours", "24小时"},
        {"weekly", "7天"}, {"secondary_7d", "7天"}, {"requests_weekly", "7天"},
        {"7d", "7天"}, {"7 days", "7天"}, {"Weekly limit", "7天"},
        {"Weekly quota", "7天"}, {"7-day limit", "7天"},
        {"Monthly balance", "月余额"},
        {"month_total", "共享月额度"}, {"Shared monthly quota", "共享月额度"},
        {"month_code", "编程月额度"}, {"Monthly coding quota", "编程月额度"},
        {"available_resets", "重置次数"}, {"Available resets", "重置次数"},
        {"reset_cards", "重置卡"}, {"reset_credits", "重置卡"},
        {"Reset cards", "重置卡"}, {"Reset credits", "重置卡"},
        {"extra_balance", "额外余额"}, {"prepaid_balance", "额外余额"},
        {"Extra balance", "额外余额"}, {"Extra balance (platform units)", "额外余额"},
        {"purchased_balance", "充值余额"}, {"purchased_usd", "充值余额"},
        {"Purchased balance", "充值余额"}, {"Granted balance", "赠送余额"},
        {"Total balance", "总余额"}, {"Available balance", "可用余额"}, {"Exact balance", "余额"},
        {"credits", "额外积分"}, {"extra_credits", "额外积分"}, {"Extra credits", "额外积分"},
        {"extra_spending_cap", "消费上限"}, {"additional_usage_cap", "消费上限"},
        {"Extra spending cap", "消费上限"}, {"Included benefit", "套餐权益"},
        {"Usage limit", "用量额度"},
    };
    if (text != NULL &&
        (strcasecmp(text, "monthly") == 0 || strcasecmp(text, "requests_monthly") == 0 ||
         strcasecmp(text, "Monthly limit") == 0 || strcasecmp(text, "Monthly quota") == 0)) {
        return ai_usage_limit_is_balance(limit) ? "月余额" : "月额度";
    }
    return translate_text(text, translations, ARRAY_SIZE(translations));
}

void ai_usage_format_label(char *buffer, size_t capacity, const ai_usage_limit_t *limit)
{
    const char *label = limit->label;
    if (label == NULL || label[0] == '\0') {
        snprintf(buffer, capacity, "用量额度");
        return;
    }
    if (contains_non_ascii(label)) {
        snprintf(buffer, capacity, "%s", label);
        return;
    }

    const char *id = limit->window_id;
    const char granted_suffix[] = "_granted";
    size_t id_length = id != NULL ? strlen(id) : 0;
    size_t suffix_length = sizeof(granted_suffix) - 1;
    if (id_length >= suffix_length && strcmp(id + id_length - suffix_length, granted_suffix) == 0) {
        snprintf(buffer, capacity, "赠送余额");
        return;
    }
    /* 已知标题优先于通用窗口标识，例如共享月额度也可使用 monthly。 */
    const char *translated = translate_label(label, limit);
    if (translated == NULL) translated = translate_label(id, limit);
    if (translated != NULL) {
        snprintf(buffer, capacity, "%s", translated);
        return;
    }

    static const text_translation_t periods[] = {
        {" hours", "小时"}, {"-hour limit", "小时"}, {" days", "天"}, {"-day limit", "天"},
    };
    size_t digits = strspn(label, "0123456789");
    const char *period = digits > 0 ? translate_text(label + digits, periods, ARRAY_SIZE(periods)) : NULL;
    if (period != NULL) {
        snprintf(buffer, capacity, "%.*s%s", (int)digits, label, period);
    } else {
        snprintf(buffer, capacity, "%s", label);
    }
}

const char *ai_usage_format_status(const ai_usage_limit_t *limit)
{
    static const text_translation_t statuses[] = {
        {"Available", "可用"}, {"Limited", "受限"}, {"Cached", "缓存"}, {"Stale", "缓存"},
        {"Sign in", "需登录"}, {"Sign in on phone", "需登录"}, {"Sign in via web console", "需登录"},
        {"Error", "异常"}, {"Empty", "已空"}, {"Info", "说明"},
    };
    const char *status = limit->status_text;
    if (status == NULL || status[0] == '\0') return ai_usage_status_label(limit->status);
    const char *translated = translate_text(status, statuses, ARRAY_SIZE(statuses));
    return translated != NULL ? translated : status;
}

const char *ai_usage_format_group_title(const char *group_title)
{
    static const text_translation_t titles[] = {
        {"Resets", "重置次数"}, {"Balance", "账户余额"}, {"Balances", "账户余额"},
        {"Spending limits", "消费上限"}, {"Additional information", "附加信息"},
        {"Usage quotas", "用量额度"},
    };
    const char *translated = translate_text(group_title, titles, ARRAY_SIZE(titles));
    return translated != NULL ? translated : group_title;
}

static const char *decimal_suffix(const char *text)
{
    if (*text == '-' || *text == '+') ++text;
    size_t digits = strspn(text, "0123456789");
    if (digits == 0) return NULL;
    const char *suffix = text + digits;
    if (*suffix == '.') {
        size_t decimals = strspn(suffix + 1, "0123456789");
        if (decimals > 0) suffix += 1 + decimals;
    }
    return suffix;
}

static void format_value_text(char *buffer, size_t capacity, const ai_usage_limit_t *limit, bool include_left)
{
    static const text_translation_t values[] = {
        {"Unlimited", "不限量"}, {"Limit reached", "已达上限"}, {"Within limit", "未达上限"},
        {"Included in plan", "套餐内包含"}, {"See phone", "见网页"}, {"See web", "见网页"},
        {"See phone for details", "见网页"}, {"See phone for exact value", "见网页"},
        {"Check web console", "见网页"},
    };
    static const struct {
        const char *suffix;
        const char *unit;
        bool remaining;
    } counts[] = {
        {" resets left", "次", true}, {" reset left", "次", true},
        {" cards left", "张", true}, {" card left", "张", true},
        {" credits left", "积分", true}, {" credits", "积分", false},
        {" units", "单位", false}, {" platform_units", "单位", false},
    };
    const char *value = limit->value_text;
    if (contains_non_ascii(value)) {
        snprintf(buffer, capacity, "%s", value);
        return;
    }
    const char *translated = translate_text(value, values, ARRAY_SIZE(values));
    if (translated != NULL) {
        snprintf(buffer, capacity, "%s", translated);
        return;
    }
    const size_t setting_prefix_length = sizeof("Setting: ") - 1;
    if (strncasecmp(value, "Setting: ", setting_prefix_length) == 0 && value[setting_prefix_length] != '\0') {
        snprintf(buffer, capacity, "设置: %s", value + setting_prefix_length);
        return;
    }

    /* 保留提供方给出的数字字符，避免转换或舍入。 */
    const char *number = value[0] == '<' ? value + 1 : value;
    const char *suffix = decimal_suffix(number);
    if (suffix != NULL) {
        if (strcasecmp(suffix, "% left") == 0 &&
            (ai_usage_limit_has_progress(limit) ||
             (limit->presentation_kind != NULL && strcmp(limit->presentation_kind, "percent") == 0))) {
            snprintf(buffer, capacity, "%s%.*s", include_left ? "剩 " : "", (int)(suffix - value + 1), value);
            return;
        }
        if (number == value) {
            for (size_t i = 0; i < ARRAY_SIZE(counts); ++i) {
                if (strcasecmp(suffix, counts[i].suffix) == 0) {
                    snprintf(buffer, capacity, "%s%.*s %s", counts[i].remaining ? "剩 " : "",
                             (int)(suffix - value), value, counts[i].unit);
                    return;
                }
            }
        }
    }
    snprintf(buffer, capacity, "%s", value);
}

void ai_usage_format_value(char *buffer, size_t capacity, const ai_usage_limit_t *limit, bool include_left)
{
    if (limit->value_text != NULL && limit->value_text[0] != '\0') {
        format_value_text(buffer, capacity, limit, include_left);
    } else if (limit->is_unlimited) {
        snprintf(buffer, capacity, "不限量");
    } else if (limit->exceeded) {
        snprintf(buffer, capacity, "已超额");
    } else if (ai_usage_limit_has_progress(limit)) {
        unsigned bp = limit->percent_remaining_bp;
        char value[20];
        if (bp == 0 && limit->status == AI_USAGE_STATUS_OK) snprintf(value, sizeof(value), "<0.01%%");
        else if (bp % 100 == 0) snprintf(value, sizeof(value), "%u%%", bp / 100);
        else if (bp % 10 == 0) snprintf(value, sizeof(value), "%u.%u%%", bp / 100, bp % 100 / 10);
        else snprintf(value, sizeof(value), "%u.%02u%%", bp / 100, bp % 100);
        snprintf(buffer, capacity, "%s%s", include_left ? "剩 " : "", value);
    } else if (limit->has_remaining && limit->unit != NULL && strcmp(limit->unit, "cents") == 0) {
        const char *currency = limit->currency != NULL ? limit->currency : "";
        snprintf(buffer, capacity, "%s%s%" PRIu64 ".%02" PRIu64,
                 currency, currency[0] != '\0' ? " " : "", limit->remaining / 100, limit->remaining % 100);
    } else if (limit->has_remaining) {
        static const text_translation_t units[] = {
            {"resets", "次"}, {"cards", "张"}, {"credits", "积分"},
            {"units", "单位"}, {"platform_units", "单位"},
        };
        const char *unit = limit->unit != NULL ? limit->unit : "";
        const char *translated = translate_text(unit, units, ARRAY_SIZE(units));
        snprintf(buffer, capacity, "%s%" PRIu64 "%s%s", strcasecmp(unit, "resets") == 0 ? "剩 " : "",
                 limit->remaining, unit[0] != '\0' ? " " : "", translated != NULL ? translated : unit);
    } else {
        snprintf(buffer, capacity, "见网页");
    }
}

void ai_usage_format_reset(char *buffer, size_t capacity, const ai_usage_limit_t *limit, bool time_known, uint32_t now)
{
    if (!limit->has_reset_at) {
        snprintf(buffer, capacity, "无重置计划");
    } else if (!time_known) {
        snprintf(buffer, capacity, "同步云端获取重置时间");
    } else if (limit->reset_at <= now) {
        snprintf(buffer, capacity, "已到期 · 请刷新");
    } else {
        uint64_t seconds = (uint64_t)limit->reset_at - now;
        if (seconds < 3600) snprintf(buffer, capacity, "%u分钟后重置", (unsigned)((seconds + 59) / 60));
        else if (seconds < 86400) snprintf(buffer, capacity, "%u小时后重置", (unsigned)((seconds + 3599) / 3600));
        else snprintf(buffer, capacity, "%u天后重置", (unsigned)((seconds + 86399) / 86400));
    }
}

static void format_age(char *buffer, size_t capacity, uint32_t updated,
                       bool time_known, uint32_t now, bool short_form)
{
    if (updated == 0) snprintf(buffer, capacity, "%s", short_form ? "未更新" : "尚未成功更新");
    else if (!time_known) snprintf(buffer, capacity, "%s", short_form ? "本地缓存" : "本地缓存 · 待云端校时");
    else if (updated > now) snprintf(buffer, capacity, "%s", short_form ? "时间待同步" : "时间待同步 · 待云端校时");
    else {
        const char *suffix = short_form ? "" : "更新";
        uint32_t age = now - updated;
        if (age < 60) snprintf(buffer, capacity, "%s", short_form ? "刚刚" : "刚刚更新");
        else if (age < 3600) snprintf(buffer, capacity, "%u分钟前%s", (unsigned)(age / 60), suffix);
        else if (age < 86400) snprintf(buffer, capacity, "%u小时前%s", (unsigned)(age / 3600), suffix);
        else snprintf(buffer, capacity, "%u天前%s", (unsigned)(age / 86400), suffix);
    }
}

void ai_usage_format_age(char *buffer, size_t capacity, uint32_t updated, bool time_known, uint32_t now)
{
    format_age(buffer, capacity, updated, time_known, now, false);
}

void ai_usage_format_age_short(char *buffer, size_t capacity, uint32_t updated, bool time_known, uint32_t now)
{
    format_age(buffer, capacity, updated, time_known, now, true);
}
