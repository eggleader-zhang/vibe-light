#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "cJSON.h"
#include "ai_usage_snapshot.h"
#include "ai_usage_presentation.h"
#include "home_hub_cloud_stream.h"
#include "ai_usage_view_state.h"

static uint8_t *read_payload(const char *path, size_t *length)
{
    FILE *file = fopen(path, "rb"); assert(file != NULL);
    assert(fseek(file, 0, SEEK_END) == 0);
    long size = ftell(file); assert(size > 0); rewind(file);
    uint8_t *data = malloc((size_t)size + 1); assert(data != NULL);
    assert(fread(data, 1, (size_t)size, file) == (size_t)size); fclose(file);
    data[size] = 0; *length = (size_t)size; return data;
}

static void expect_json(const cJSON *json, bool expected)
{
    char *text = cJSON_PrintUnformatted(json); assert(text != NULL);
    assert(ai_usage_snapshot_validate((const uint8_t *)text, strlen(text), UINT32_MAX, NULL, 0) == expected);
    free(text);
}

static void test_extensions_and_validation(const uint8_t *v1, const uint8_t *v2)
{
    cJSON *root = cJSON_Parse((const char *)v2); assert(root != NULL);
    cJSON_AddStringToObject(root, "futureExtension", "ignored safely");
    cJSON *window = cJSON_GetArrayItem(cJSON_GetObjectItem(cJSON_GetArrayItem(cJSON_GetObjectItem(root, "subscriptions"), 0), "limits"), 1);
    cJSON *display = cJSON_GetObjectItem(window, "display");
    cJSON_ReplaceItemInObject(display, "kind", cJSON_CreateString("future_amount_kind"));
    cJSON_AddObjectToObject(display, "futureDecoration");
    expect_json(root, true);
    cJSON_AddStringToObject(window, "isBlocking", "bad duplicate"); expect_json(root, false);
    cJSON_DeleteItemFromObject(window, "isBlocking");
    cJSON_DeleteItemFromObject(window, "isBlocking");
    cJSON_AddStringToObject(window, "isBlocking", "false"); expect_json(root, false);
    cJSON_ReplaceItemInObject(window, "isBlocking", cJSON_CreateBool(false));
    cJSON_ReplaceItemInObject(display, "amount", cJSON_CreateString("NaN")); expect_json(root, false);
    cJSON_ReplaceItemInObject(display, "amount", cJSON_CreateString("0.0001"));
    cJSON_ReplaceItemInObject(display, "currency", cJSON_CreateString("USDD")); expect_json(root, false);
    cJSON_ReplaceItemInObject(display, "currency", cJSON_CreateString("CNY"));
    cJSON_ReplaceItemInObject(display, "valueText", cJSON_CreateNumber(5)); expect_json(root, false);
    cJSON_ReplaceItemInObject(display, "valueText", cJSON_CreateString("0.0001 CNY")); expect_json(root, true);
    cJSON_Delete(root);
    root = cJSON_Parse((const char *)v1); assert(root != NULL);
    cJSON_AddStringToObject(root, "futureExtension", "v1 remains strict"); expect_json(root, false);
    cJSON_Delete(root);
}

typedef struct {
    unsigned snapshots;
    unsigned phases;
    size_t expected_length;
} received_events_t;

static void receive_event(void *context, const char *event, const char *data, size_t length)
{
    received_events_t *received = context;
    if (strcmp(event, "usage_snapshot") == 0) {
        assert(length == received->expected_length && data[length] == '\0');
        ai_usage_document_t *document;
        assert(ai_usage_document_parse((const uint8_t *)data, length, 2, &document) == AI_USAGE_SNAPSHOT_OK);
        const ai_usage_snapshot_t *view = ai_usage_document_view(document);
        assert(view->snapshot_id == 4242 && view->schema_version == 2);
        ai_usage_document_destroy(document);
        ++received->snapshots;
    } else {
        assert(strcmp(event, "refresh_phase") == 0);
        char id[AI_USAGE_REFRESH_ID_CAPACITY];
        ai_usage_refresh_phase_t phase;
        assert(home_hub_cloud_decode_refresh(data, length, id, &phase));
        assert(phase == AI_REFRESH_PARTIAL && strcmp(id, "cloud-42") == 0);
        ++received->phases;
    }
}

static void consume_fragmented(cloud_sse_parser_t *parser, const char *input, size_t length,
                               size_t chunk_size, received_events_t *received)
{
    for (size_t offset = 0; offset < length;) {
        size_t size = length - offset < chunk_size ? length - offset : chunk_size;
        home_hub_cloud_sse_consume(parser, input + offset, size, receive_event, received);
        offset += size;
    }
}

static void test_snapshot_stream(const uint8_t *payload, size_t length)
{
    const char prefix[] = ": heartbeat\r\n\r\nevent: usage_snapshot\r\ndata: ";
    const char suffix[] = "\r\n\r\n";
    const char phase[] = "event: refresh_phase\rdata: {\"requestId\":\"cloud-42\",\r"
                         "data: \"phase\":\"partial\"}\r\r";
    char *buffer = malloc(AI_USAGE_MAX_SNAPSHOT_BYTES + 1);
    char *padded = malloc(AI_USAGE_MAX_SNAPSHOT_BYTES + 1);
    assert(buffer != NULL && padded != NULL && length < AI_USAGE_MAX_SNAPSHOT_BYTES);
    memcpy(padded, payload, length);
    memset(padded + length, ' ', AI_USAGE_MAX_SNAPSHOT_BYTES + 1 - length);

    cloud_sse_parser_t parser = {.data = buffer, .capacity = AI_USAGE_MAX_SNAPSHOT_BYTES + 1};
    received_events_t received = {.expected_length = AI_USAGE_MAX_SNAPSHOT_BYTES};
    for (size_t extra = 0; extra <= 1; ++extra) {
        consume_fragmented(&parser, prefix, sizeof(prefix) - 1, 1, &received);
        consume_fragmented(&parser, padded, AI_USAGE_MAX_SNAPSHOT_BYTES + extra, 379, &received);
        consume_fragmented(&parser, suffix, sizeof(suffix) - 1, 1, &received);
        assert(received.snapshots == 1);
    }

    /* 超长帧丢弃后，同一连接仍可接收进度和下一个完整快照。 */
    consume_fragmented(&parser, phase, sizeof(phase) - 1, 1, &received);
    assert(received.phases == 1);
    received.expected_length = length;
    consume_fragmented(&parser, prefix, sizeof(prefix) - 1, 3, &received);
    consume_fragmented(&parser, (const char *)payload, length, 13, &received);
    consume_fragmented(&parser, suffix, sizeof(suffix) - 1, 1, &received);
    assert(received.snapshots == 2);
    free(buffer);
    free(padded);

    const char *const invalid[] = {
        "{\"schemaVersion\":1,\"snapshotId\":1,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"snapshotId\":01,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"snapshotId\":4294967296,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"snapshotId\":1.5,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"snapshotId\":1,\"snapshotId\":2,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"generatedAt\":1,\"subscriptions\":[]}",
        "{\"schemaVersion\":2,\"snapshotId\":1,\"generatedAt\":1,\"subscriptions\":[]}{}",
    };
    for (size_t i = 0; i < sizeof(invalid) / sizeof(invalid[0]); ++i) {
        assert(!ai_usage_snapshot_validate((const uint8_t *)invalid[i], strlen(invalid[i]), UINT32_MAX, NULL, 2));
    }
}

static void test_refresh_responses(void)
{
    const char response[] = "{\"ok\":true,\"requestId\":\"refresh-d9a8\"}";
    char request_id[AI_USAGE_REFRESH_ID_CAPACITY];
    assert(home_hub_cloud_decode_refresh(response, sizeof(response) - 1, request_id, NULL));
    assert(strcmp(request_id, "refresh-d9a8") == 0);

    const char *const names[] = {"waiting", "querying", "transferring", "done", "auth_required", "partial", "failed"};
    for (size_t i = 0; i < sizeof(names) / sizeof(names[0]); ++i) {
        char json[128];
        snprintf(json, sizeof(json), "{\"requestId\":\"abc-1\",\"phase\":\"%s\"}", names[i]);
        ai_usage_refresh_phase_t phase;
        assert(home_hub_cloud_decode_refresh(json, strlen(json), request_id, &phase));
        assert(strcmp(request_id, "abc-1") == 0 && phase == (ai_usage_refresh_phase_t)(AI_REFRESH_WAITING + i));
    }
    const char *const invalid[] = {
        "{\"requestId\":\"\",\"phase\":\"done\"}",
        "{\"requestId\":42,\"phase\":\"done\"}",
        "{\"requestId\":\"valid\\u0000extra\",\"phase\":\"done\"}",
        "{\"requestId\":\"a\",\"requestId\":\"b\",\"phase\":\"done\"}",
        "{\"requestId\":\"a\",\"phase\":\"done\",\"phase\":\"waiting\"}",
        "{\"requestId\":\"a\",\"phase\":\"other\"}",
        "{\"requestId\":\"a\",\"phase\":\"done\"} []",
        "{\"requestId\":\"a\",\"phase\":\"done\",\"deep\":[[[[[[[[[[]]]]]]]]]]}",
    };
    for (size_t i = 0; i < sizeof(invalid) / sizeof(invalid[0]); ++i) {
        ai_usage_refresh_phase_t phase;
        assert(!home_hub_cloud_decode_refresh(invalid[i], strlen(invalid[i]), request_id, &phase));
    }
}

static void test_clock_and_time_formats(void)
{
    ai_usage_clock_t clock = {0};
    uint32_t now = 0;
    assert(!ai_usage_clock_now(&clock, 1000, &now));
    ai_usage_clock_anchor(&clock, 1000, 500);
    assert(ai_usage_clock_now(&clock, 500, &now) && now == 1000);
    assert(ai_usage_clock_now(&clock, 3600500, &now) && now == 4600);
    assert(ai_usage_clock_now(&clock, 8 * 3600000ULL + 500, &now) && now == 29800);
    assert(!ai_usage_clock_now(&clock, 499, &now));
    ai_usage_clock_anchor(&clock, UINT32_MAX - 1, 0);
    assert(!ai_usage_clock_now(&clock, 2000, &now));

    char text[64];
    ai_usage_limit_t limit = {0};
    ai_usage_format_reset(text, sizeof(text), &limit, false, 0);
    assert(strcmp(text, "无重置计划") == 0);
    limit.has_reset_at = true;
    ai_usage_format_reset(text, sizeof(text), &limit, false, 0);
    assert(strcmp(text, "同步云端获取重置时间") == 0);
    const struct {
        int32_t seconds;
        const char *expected;
    } resets[] = {
        {-1, "已到期 · 请刷新"}, {0, "已到期 · 请刷新"}, {1, "1分钟后重置"},
        {61, "2分钟后重置"}, {3599, "60分钟后重置"}, {3600, "1小时后重置"},
        {3601, "2小时后重置"}, {86399, "24小时后重置"},
        {86400, "1天后重置"}, {86401, "2天后重置"},
    };
    for (size_t i = 0; i < sizeof(resets) / sizeof(resets[0]); ++i) {
        limit.reset_at = (uint32_t)(1000 + resets[i].seconds);
        ai_usage_format_reset(text, sizeof(text), &limit, true, 1000);
        assert(strcmp(text, resets[i].expected) == 0);
    }

    const struct {
        uint32_t updated;
        uint32_t now;
        bool time_known;
        const char *short_text;
        const char *long_text;
    } ages[] = {
        {0, 0, false, "未更新", "尚未成功更新"},
        {1000, 0, false, "本地缓存", "本地缓存 · 待云端校时"},
        {1001, 1000, true, "时间待同步", "时间待同步 · 待云端校时"},
        {1000, 1000, true, "刚刚", "刚刚更新"},
        {1000, 1059, true, "刚刚", "刚刚更新"},
        {1000, 1060, true, "1分钟前", "1分钟前更新"},
        {1000, 4599, true, "59分钟前", "59分钟前更新"},
        {1000, 4600, true, "1小时前", "1小时前更新"},
        {1000, 87399, true, "23小时前", "23小时前更新"},
        {1000, 87400, true, "1天前", "1天前更新"},
    };
    for (size_t i = 0; i < sizeof(ages) / sizeof(ages[0]); ++i) {
        ai_usage_format_age_short(text, sizeof(text), ages[i].updated, ages[i].time_known, ages[i].now);
        assert(strcmp(text, ages[i].short_text) == 0);
        ai_usage_format_age(text, sizeof(text), ages[i].updated, ages[i].time_known, ages[i].now);
        assert(strcmp(text, ages[i].long_text) == 0);
    }
}

static void test_localized_labels(void)
{
    const struct {
        const char *expected;
        const char *inputs[9];
    } known[] = {
        {"5小时", {"primary_5h", "rolling_5h", "requests_5h", "5h", "5 hours", "5-hour limit"}},
        {"2小时", {"rolling_2h", "requests_2h", "2 hours"}},
        {"24小时", {"daily", "requests_24h", "24 hours"}},
        {"7天", {"weekly", "secondary_7d", "requests_weekly", "7d", "7 days", "Weekly", "WEEKLY LIMIT",
                 "Weekly quota", "7-day limit"}},
        {"月余额", {"Monthly balance"}},
        {"月额度", {"monthly", "requests_monthly", "Monthly", "Monthly limit", "Monthly quota"}},
        {"共享月额度", {"month_total", "Shared monthly quota"}},
        {"编程月额度", {"month_code", "Monthly coding quota"}},
        {"重置次数", {"available_resets", "Available resets"}},
        {"重置卡", {"reset_cards", "reset_credits", "Reset cards", "Reset credits"}},
        {"额外余额", {"extra_balance", "prepaid_balance", "Extra balance", "Extra balance (platform units)"}},
        {"充值余额", {"purchased_balance", "purchased_usd", "Purchased balance"}},
        {"赠送余额", {"Granted balance"}}, {"总余额", {"Total balance"}},
        {"可用余额", {"Available balance"}}, {"余额", {"Exact balance"}},
        {"额外积分", {"credits", "extra_credits", "Extra credits", "Credits"}},
        {"消费上限", {"extra_spending_cap", "additional_usage_cap", "Extra spending cap"}},
        {"套餐权益", {"Included benefit"}}, {"用量额度", {"Usage limit"}},
    };
    char text[65];
    for (size_t i = 0; i < sizeof(known) / sizeof(known[0]); ++i) {
        for (size_t j = 0; j < sizeof(known[i].inputs) / sizeof(known[i].inputs[0]) &&
                           known[i].inputs[j] != NULL; ++j) {
            ai_usage_limit_t limit = {.label = known[i].inputs[j]};
            ai_usage_format_label(text, sizeof(text), &limit);
            assert(strcmp(text, known[i].expected) == 0);
        }
    }

    const struct {
        const char *label;
        const char *id;
        const char *unit;
        const char *expected;
    } cases[] = {
        {NULL, "weekly", NULL, "用量额度"}, {"", "weekly", NULL, "用量额度"},
        {"7 天", "weekly", NULL, "7 天"},
        {"Older client name", "requests_5h", NULL, "5小时"},
        {"Older client name", "requests_2h", NULL, "2小时"},
        {"Older client name", "requests_24h", NULL, "24小时"},
        {"Older client name", "secondary_7d", NULL, "7天"},
        {"Older client name", "available_resets", NULL, "重置次数"},
        {"Older client name", "requests_monthly", "cents", "月余额"},
        {"Monthly quota", NULL, "cents", "月余额"},
        {"Shared monthly quota", "monthly", NULL, "共享月额度"},
        {"Available balance", "api_granted", "cents", "赠送余额"},
        {"GPT-5", "api_granted_monthly", NULL, "GPT-5"},
        {"GPT-5-Codex", NULL, NULL, "GPT-5-Codex"},
        {"Model 1 / very long shared quota window name", NULL, NULL, "Model 1 / very long shared quota window name"},
        {"Weekly quota for GPT-5", NULL, NULL, "Weekly quota for GPT-5"},
        {"5-hour limit / shared pool", NULL, NULL, "5-hour limit / shared pool"},
        {"8 HOURS", NULL, NULL, "8小时"}, {"12-hour limit", NULL, NULL, "12小时"},
        {"45 days", NULL, NULL, "45天"}, {"30-day limit", NULL, NULL, "30天"},
        {"5.5 hours", NULL, NULL, "5.5 hours"},
    };
    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); ++i) {
        ai_usage_limit_t limit = {.label = cases[i].label, .window_id = cases[i].id, .unit = cases[i].unit};
        ai_usage_format_label(text, sizeof(text), &limit);
        assert(strcmp(text, cases[i].expected) == 0);
    }
}

static void test_localized_status_and_groups(void)
{
    const char *const status_labels[] = {"可用", "缓存", "需登录", "受限", "异常"};
    for (size_t i = 0; i < sizeof(status_labels) / sizeof(status_labels[0]); ++i) {
        ai_usage_limit_t limit = {.status = (ai_usage_status_t)i};
        assert(strcmp(ai_usage_status_label(limit.status), status_labels[i]) == 0);
        assert(strcmp(ai_usage_format_status(&limit), status_labels[i]) == 0);
        limit.status_text = "";
        assert(strcmp(ai_usage_format_status(&limit), status_labels[i]) == 0);
    }
    assert(strcmp(ai_usage_status_label((ai_usage_status_t)99), "未知") == 0);
    const struct { const char *input; const char *expected; } statuses[] = {
        {"Available", "可用"}, {"Limited", "受限"}, {"Cached", "缓存"}, {"Stale", "缓存"},
        {"Sign in", "需登录"}, {"Sign in on phone", "需登录"}, {"Sign in via web console", "需登录"},
        {"Error", "异常"}, {"Empty", "已空"}, {"Info", "说明"},
        {"正在处理", "正在处理"}, {"Partially available", "Partially available"},
    }, groups[] = {
        {"Resets", "重置次数"}, {"Balance", "账户余额"}, {"Balances", "账户余额"},
        {"Spending limits", "消费上限"}, {"Additional information", "附加信息"},
        {"Usage quotas", "用量额度"}, {"模型额度", "模型额度"}, {"Codex", "Codex"}, {"", ""},
    };
    for (size_t i = 0; i < sizeof(statuses) / sizeof(statuses[0]); ++i) {
        ai_usage_limit_t limit = {.status_text = statuses[i].input, .status = AI_USAGE_STATUS_ERROR};
        assert(strcmp(ai_usage_format_status(&limit), statuses[i].expected) == 0);
    }
    for (size_t i = 0; i < sizeof(groups) / sizeof(groups[0]); ++i) {
        assert(strcmp(ai_usage_format_group_title(groups[i].input), groups[i].expected) == 0);
    }
    assert(ai_usage_format_group_title(NULL) == NULL);
}

static void test_localized_values(void)
{
    const struct { const char *input; const char *expected; } values[] = {
        {"Unlimited", "不限量"}, {"Limit reached", "已达上限"}, {"Within limit", "未达上限"},
        {"Included in plan", "套餐内包含"}, {"Setting: 25.76869", "设置: 25.76869"},
        {"See phone", "见网页"}, {"See web", "见网页"}, {"See phone for details", "见网页"},
        {"See phone for exact value", "见网页"}, {"Check web console", "见网页"},
        {"3 resets left", "剩 3 次"}, {"1 reset left", "剩 1 次"},
        {"0 cards left", "剩 0 张"}, {"1 card left", "剩 1 张"},
        {"1.025 credits left", "剩 1.025 积分"}, {"12.5005 credits", "12.5005 积分"},
        {"4 units", "4 单位"}, {"0.0001 platform_units", "0.0001 单位"},
        {"0 USD", "0 USD"}, {"25.76869 USD", "25.76869 USD"},
        {"63.16 CNY", "63.16 CNY"}, {"0.0001 CNY", "0.0001 CNY"},
        {"剩 0.025%", "剩 0.025%"}, {"Setting: 已启用", "Setting: 已启用"},
        {"This service shows some details in the web console.", "This service shows some details in the web console."},
        {"4 units per request", "4 units per request"}, {"About three cards left", "About three cards left"},
    };
    char text[AI_USAGE_VALUE_CAPACITY];
    for (size_t i = 0; i < sizeof(values) / sizeof(values[0]); ++i) {
        ai_usage_limit_t limit = {.value_text = values[i].input};
        ai_usage_format_value(text, sizeof(text), &limit, false);
        assert(strcmp(text, values[i].expected) == 0);
        ai_usage_format_value(text, sizeof(text), &limit, true);
        assert(strcmp(text, values[i].expected) == 0);
    }

    char max_value[65];
    memset(max_value, '9', 58);
    memcpy(max_value + 58, " units", sizeof(" units"));
    ai_usage_limit_t limit = {.value_text = max_value};
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strncmp(text, max_value, 58) == 0 && strcmp(text + 58, " 单位") == 0);

    limit = (ai_usage_limit_t){.value_text = "<0.0100% left", .presentation_kind = "percent"};
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "<0.0100%") == 0);
    ai_usage_format_value(text, sizeof(text), &limit, true);
    assert(strcmp(text, "剩 <0.0100%") == 0);
    limit.presentation_kind = "text";
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "<0.0100% left") == 0);

    limit = (ai_usage_limit_t){.value_text = "", .is_unlimited = true, .exceeded = true};
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "不限量") == 0);
    limit.is_unlimited = false;
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "已超额") == 0);

    limit = (ai_usage_limit_t){.has_percent_remaining = true, .percent_remaining_bp = 20};
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "0.2%") == 0);
    ai_usage_format_value(text, sizeof(text), &limit, true);
    assert(strcmp(text, "剩 0.2%") == 0);
    limit.percent_remaining_bp = 0;
    ai_usage_format_value(text, sizeof(text), &limit, true);
    assert(strcmp(text, "剩 <0.01%") == 0);
    limit.status = AI_USAGE_STATUS_RATE_LIMITED;
    ai_usage_format_value(text, sizeof(text), &limit, true);
    assert(strcmp(text, "剩 0%") == 0);
    limit.percent_remaining_bp = 6275;
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "62.75%") == 0);
    limit.percent_remaining_bp = 10000;
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "100%") == 0);

    const struct { const char *unit; const char *expected; } remaining[] = {
        {NULL, "3"}, {"cents", "0.03"}, {"resets", "剩 3 次"}, {"cards", "3 张"},
        {"credits", "3 积分"}, {"units", "3 单位"}, {"platform_units", "3 单位"}, {"tokens", "3 tokens"},
    };
    limit = (ai_usage_limit_t){.has_remaining = true, .remaining = 3};
    for (size_t i = 0; i < sizeof(remaining) / sizeof(remaining[0]); ++i) {
        limit.unit = remaining[i].unit;
        ai_usage_format_value(text, sizeof(text), &limit, false);
        assert(strcmp(text, remaining[i].expected) == 0);
    }
    limit.unit = "cents";
    limit.currency = "USD";
    limit.remaining = 1234;
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "USD 12.34") == 0 && !ai_usage_limit_has_progress(&limit));
    limit.has_remaining = false;
    ai_usage_format_value(text, sizeof(text), &limit, false);
    assert(strcmp(text, "见网页") == 0);
}

static void test_view_state(void)
{
    ai_usage_subscription_t accounts[] = {
        {.provider_id = "vendor.personal", .account_id = "alice"},
        {.provider_id = "vendor.work", .account_id = "bob"},
    };
    ai_usage_snapshot_t snapshot = {.subscriptions = accounts, .subscription_count = 2};
    ai_usage_selection_t selection;
    ai_usage_selection_set(&selection, &accounts[1]);
    assert(ai_usage_selection_find(&selection, &snapshot) == 1);
    ai_usage_subscription_t temp = accounts[0]; accounts[0] = accounts[1]; accounts[1] = temp;
    accounts[0].name = "Renamed plan";
    assert(ai_usage_selection_find(&selection, &snapshot) == 0);
    snapshot.subscription_count = 1; accounts[0] = accounts[1];
    assert(ai_usage_selection_find(&selection, &snapshot) == SIZE_MAX);
    accounts[0].provider_id = "vendor.work"; /* Same config with another account is not Bob. */
    assert(ai_usage_selection_find(&selection, &snapshot) == SIZE_MAX);

    ai_usage_limit_t limits[4] = {0}; size_t rows[2];
    ai_usage_subscription_t sub = {.limits = limits, .limit_count = 4};
    assert(ai_usage_overview_indices(&sub, rows) == 2 && rows[0] == 0 && rows[1] == 1);
    for (unsigned i = 0; i < 4; ++i) limits[i].has_overview = true;
    limits[1].show_in_overview = limits[3].show_in_overview = true;
    assert(ai_usage_overview_indices(&sub, rows) == 2 && rows[0] == 1 && rows[1] == 3);
    limits[0].show_in_overview = true;
    assert(ai_usage_overview_indices(&sub, rows) == 2); /* Bounded even for a future app. */

    ai_usage_refresh_state_t state = {0};
    ai_usage_refresh_begin(&state, "vendor.work", "bob", 100);
    assert(!ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_QUERYING, 150));
    assert(ai_usage_refresh_bind(&state, "cloud-1", 200));
    assert(strcmp(state.target.provider_id, "vendor.work") == 0 && strcmp(state.target.account_id, "bob") == 0);
    assert(ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_QUERYING, 300));
    assert(!ai_usage_refresh_receive(&state, "other", AI_REFRESH_DONE, 400));
    assert(!ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_WAITING, 400));
    assert(ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_TRANSFERRING, 45199));
    assert(!ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_DONE, 45200));
    assert(state.phase == AI_REFRESH_TIMEOUT && state.updated_ms == 45200);
    ai_usage_refresh_tick(&state, 55199);
    assert(state.phase == AI_REFRESH_TIMEOUT);
    ai_usage_refresh_tick(&state, 55200);
    assert(state.phase == AI_REFRESH_IDLE && state.request_id[0] == '\0');

    for (int phase = AI_REFRESH_DONE; phase <= AI_REFRESH_FAILED; ++phase) {
        ai_usage_refresh_begin(&state, NULL, NULL, 60000);
        assert(ai_usage_refresh_bind(&state, "cloud-2", 60100));
        assert(!ai_usage_refresh_receive(&state, "cloud-1", AI_REFRESH_DONE, 60200));
        assert(ai_usage_refresh_receive(&state, "cloud-2", (ai_usage_refresh_phase_t)phase, 60300));
        assert(!ai_usage_refresh_receive(&state, "cloud-2", AI_REFRESH_QUERYING, 60301));
        ai_usage_refresh_tick(&state, 60299);
        ai_usage_refresh_tick(&state, 70299);
        assert(state.phase == (ai_usage_refresh_phase_t)phase);
        ai_usage_refresh_tick(&state, 70300);
        assert(state.phase == AI_REFRESH_IDLE && state.target.provider_id[0] == '\0');
    }
    const char *const feedback[] = {
        [AI_REFRESH_IDLE] = "",
        [AI_REFRESH_WAITING] = "等待云端响应...",
        [AI_REFRESH_QUERYING] = "正在查询额度...",
        [AI_REFRESH_TRANSFERRING] = "正在接收更新...",
        [AI_REFRESH_DONE] = "刷新完成",
        [AI_REFRESH_AUTH_REQUIRED] = "请在网页控制台登录",
        [AI_REFRESH_PARTIAL] = "部分更新 · 请看网页",
        [AI_REFRESH_FAILED] = "刷新失败 · 点击重试",
        [AI_REFRESH_OFFLINE] = "云端离线",
        [AI_REFRESH_UNCONFIGURED] = "请先配置云端访问",
        [AI_REFRESH_TIMEOUT] = "刷新超时 · 点击重试",
    };
    for (size_t i = 0; i < sizeof(feedback) / sizeof(feedback[0]); ++i) {
        assert(strcmp(ai_usage_refresh_text((ai_usage_refresh_phase_t)i), feedback[i]) == 0);
    }
}

static void test_layout_extensions(const uint8_t *payload)
{
    cJSON *root = cJSON_Parse((const char *)payload);
    cJSON *sub = cJSON_GetArrayItem(cJSON_GetObjectItem(root, "subscriptions"), 0);
    cJSON *display = cJSON_GetObjectItem(cJSON_GetArrayItem(cJSON_GetObjectItem(sub, "limits"), 0), "display");
    cJSON_AddBoolToObject(display, "overview", true);
    cJSON_AddStringToObject(display, "groupTitle", "Future quota group");
    cJSON_AddNumberToObject(sub, "omittedWindows", 12);
    expect_json(root, true);
    char *text = cJSON_PrintUnformatted(root);
    ai_usage_document_t *document = ai_usage_document_decode((const uint8_t *)text, strlen(text)); assert(document != NULL);
    const ai_usage_subscription_t *decoded = &ai_usage_document_view(document)->subscriptions[0];
    assert(decoded->omitted_windows == 12 && decoded->limits[0].show_in_overview);
    assert(strcmp(decoded->limits[0].group_title, "Future quota group") == 0);
    ai_usage_document_destroy(document); free(text);
    cJSON_ReplaceItemInObject(display, "overview", cJSON_CreateString("true")); expect_json(root, false);
    cJSON_ReplaceItemInObject(display, "overview", cJSON_CreateBool(true));
    cJSON_ReplaceItemInObject(sub, "omittedWindows", cJSON_CreateNumber(-1)); expect_json(root, false);
    cJSON_Delete(root);
}

int main(int argc, char **argv)
{
    assert(argc == 3); size_t n1, n2;
    uint8_t *v1 = read_payload(argv[1], &n1), *v2 = read_payload(argv[2], &n2);
    assert(ai_usage_snapshot_validate(v1, n1, 42, NULL, 1));
    ai_usage_document_t *legacy = ai_usage_document_decode(v1, n1); assert(legacy != NULL);
    const ai_usage_snapshot_t *legacy_view = ai_usage_document_view(legacy);
    assert(legacy_view->schema_version == 1 && legacy_view->subscription_count == 3);
    assert(legacy_view->subscriptions[0].limits[0].is_blocking);
    assert(legacy_view->subscriptions[0].limits[0].value_text == NULL);
    char text[AI_USAGE_VALUE_CAPACITY];
    ai_usage_format_value(text, sizeof(text), &legacy_view->subscriptions[0].limits[0], true);
    assert(strcmp(text, "剩 57%") == 0);
    ai_usage_document_destroy(legacy);
    assert(ai_usage_snapshot_validate(v2, n2, 4242, NULL, 2));
    assert(!ai_usage_snapshot_validate(v2, n2, 4242, NULL, 1));
    ai_usage_document_t *document = ai_usage_document_decode(v2, n2); assert(document != NULL);
    const ai_usage_snapshot_t *view = ai_usage_document_view(document); assert(view->schema_version == 2);
    assert(view->subscriptions[0].status == AI_USAGE_STATUS_OK);
    assert(view->subscriptions[0].limits[0].status == AI_USAGE_STATUS_RATE_LIMITED);
    const ai_usage_limit_t *wallet = &view->subscriptions[0].limits[1];
    assert(strcmp(wallet->amount, "0.0001") == 0 && strcmp(wallet->currency, "CNY") == 0);
    assert(strcmp(wallet->status_text, "Available") == 0 && strcmp(wallet->tone, "success") == 0);
    assert(!wallet->is_blocking && wallet->remaining == 0 && wallet->has_remaining);
    ai_usage_format_value(text, sizeof(text), wallet, true);
    assert(strcmp(text, "0.0001 CNY") == 0);
    assert(strcmp(ai_usage_format_status(wallet), "可用") == 0);
    assert(!ai_usage_limit_has_progress(wallet));
    assert(strcmp(view->subscriptions[1].limits[0].pool_id, view->subscriptions[1].limits[1].pool_id) != 0);
    const ai_usage_limit_t *unlimited = &view->subscriptions[1].limits[2];
    assert(unlimited->is_unlimited);
    ai_usage_format_value(text, sizeof(text), unlimited, true);
    assert(strcmp(text, "不限量") == 0);
    ai_usage_format_value(text, sizeof(text), &view->subscriptions[2].limits[0], true);
    assert(strcmp(text, "套餐内包含") == 0);
    ai_usage_document_destroy(document);
    test_extensions_and_validation(v1, v2);
    assert(ai_usage_snapshot_crc32(v1, n1) == 0x0be7d64b);
    assert(ai_usage_snapshot_crc32((const uint8_t *)"123456789", 9) == 0xcbf43926);
    test_snapshot_stream(v2, n2);
    test_refresh_responses();
    test_clock_and_time_formats();
    test_localized_labels();
    test_localized_status_and_groups();
    test_localized_values();
    test_view_state(); test_layout_extensions(v2); free(v1); free(v2);
    puts("PASS: snapshot and refresh contracts, Chinese formatting, exact values, monotonic clock and timing boundaries");
    return 0;
}
