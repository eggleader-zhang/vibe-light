#include <assert.h>
#include <stdio.h>
#include <string.h>
#include "ai_usage_view_state.h"

#ifdef HOME_HUB_SIMULATOR
#include "ai_usage_presentation.h"
#endif

static void check_subscription_sort(void)
{
    const ai_usage_limit_t limits[] = {
        {.window_id = "purchased_usd"},
        {.window_id = "unknown"},
        {.window_id = "weekly"},
        {.window_id = "reset_cards"},
        {.window_id = "daily"},
        {.window_id = "monthly"},
        {.window_id = "requests_5h", .window_kind = "rolling"},
        {.role = "balance"},
        {.window_id = "requests_24h"},
        {.window_id = "primary_5h"},
        {.window_id = "secondary_7d"},
        {.window_id = "reset_credits"},
        {.window_id = "extra_credits"},
        {.window_id = "rolling_2h"},
        {.window_id = "requests_monthly"},
        {.window_id = "requests_weekly"},
        {.unit = "cards"},
        {.window_id = "rolling_5h"},
        {.window_id = "requests_2h"},
        {.window_kind = "prepaid"},
        {.unit = "cents"},
        {.window_id = "5h"},
        {.window_id = "7d"},
    };
    const size_t expected[] = {6, 9, 17, 21, 4, 8, 13, 18, 2, 10, 15, 22, 5, 14, 3, 11, 16, 0, 7, 12, 19, 1, 20};
    size_t sorted[sizeof(expected) / sizeof(expected[0])];
    const ai_usage_subscription_t subscription = {.limits = limits, .limit_count = sizeof(limits) / sizeof(limits[0])};
    assert(!ai_usage_subscription_is_payg(&subscription));
    assert(ai_usage_sort_limits(&subscription, sorted, subscription.limit_count) == subscription.limit_count);
    assert(memcmp(sorted, expected, sizeof(expected)) == 0);
    assert(ai_usage_sort_limits(&subscription, NULL, 0) == 0);
    sorted[0] = sorted[1] = SIZE_MAX;
    assert(ai_usage_sort_limits(&subscription, sorted, 1) == 1);
    assert(sorted[0] == 6 && sorted[1] == SIZE_MAX);
}

static void check_schema_v2_windows(void)
{
    /* 混排 Codex 与 Kimi 的窗口，验证不同额度类别之间的优先级。 */
    const ai_usage_limit_t limits[] = {
        {.window_id = "code_review", .pool_id = "code_review", .window_kind = "rolling", .unit = "basis_points",
         .presentation_kind = "percent", .has_percent_remaining = true, .percent_remaining_bp = 4850,
         .value_text = "48.5% left"},
        {.window_id = "credits", .window_kind = "prepaid", .unit = "credits", .role = "balance",
         .presentation_kind = "amount", .has_remaining = true, .remaining = 12, .value_text = "12.5005 credits"},
        {.window_id = "month_total", .window_kind = "billing", .unit = "basis_points",
         .presentation_kind = "percent", .has_percent_remaining = true, .percent_remaining_bp = 7000,
         .value_text = "70% left"},
        {.window_id = "available_resets", .window_kind = "informational", .unit = "resets", .role = "info",
         .presentation_kind = "count", .has_remaining = true, .remaining = 3, .value_text = "3 resets left"},
        {.window_id = "weekly", .window_kind = "rolling", .unit = "basis_points",
         .presentation_kind = "percent", .has_percent_remaining = true, .percent_remaining_bp = 8200,
         .value_text = "82% left"},
        {.window_id = "month_code", .window_kind = "billing", .unit = "basis_points",
         .presentation_kind = "percent", .has_percent_remaining = true, .percent_remaining_bp = 6275,
         .value_text = "62.75% left"},
        {.window_id = "rolling_5h", .window_kind = "rolling", .unit = "basis_points",
         .presentation_kind = "percent", .has_percent_remaining = true, .percent_remaining_bp = 5700,
         .value_text = "57% left"},
    };
    const size_t expected[] = {6, 4, 2, 5, 3, 1, 0};
    size_t sorted[sizeof(limits) / sizeof(limits[0])];
    const ai_usage_subscription_t subscription = {.limits = limits, .limit_count = sizeof(sorted) / sizeof(sorted[0])};
    assert(!ai_usage_subscription_is_payg(&subscription));
    assert(ai_usage_sort_limits(&subscription, sorted, subscription.limit_count) == subscription.limit_count);
    assert(memcmp(sorted, expected, sizeof(expected)) == 0);

#ifdef HOME_HUB_SIMULATOR
    const char *const overview_values[] = {"48.5%", "12.5005 积分", "70%", "剩 3 次", "82%", "62.75%", "57%"};
    const char *const remaining_values[] = {"剩 48.5%", "12.5005 积分", "剩 70%", "剩 3 次", "剩 82%", "剩 62.75%", "剩 57%"};
#endif
    for (size_t i = 0; i < subscription.limit_count; ++i) {
        bool auxiliary = i == 1 || i == 3;
        assert(ai_usage_limit_is_auxiliary(&limits[i]) == auxiliary);
        assert(ai_usage_limit_is_balance(&limits[i]) == (i == 1));
#ifdef HOME_HUB_SIMULATOR
        assert(ai_usage_limit_has_progress(&limits[i]) == !auxiliary);
        char value[AI_USAGE_VALUE_CAPACITY];
        ai_usage_format_value(value, sizeof(value), &limits[i], false);
        assert(strcmp(value, overview_values[i]) == 0);
        ai_usage_format_value(value, sizeof(value), &limits[i], true);
        assert(strcmp(value, remaining_values[i]) == 0);
#endif
    }
}

static void check_schema_v2_auxiliary_aliases(void)
{
    const ai_usage_limit_t limits[] = {
        {.window_id = "unknown"},
        {.window_id = "credits"},
        {.window_id = "extra_balance"},
        {.window_id = "available_resets"},
        {.window_id = "purchased_balance"},
        {.unit = "resets"},
        {.window_id = "prepaid_balance"},
    };
    const size_t expected[] = {3, 5, 1, 2, 4, 6, 0};
    size_t sorted[sizeof(limits) / sizeof(limits[0])];
    const ai_usage_subscription_t subscription = {.limits = limits, .limit_count = sizeof(sorted) / sizeof(sorted[0])};
    assert(ai_usage_sort_limits(&subscription, sorted, subscription.limit_count) == subscription.limit_count);
    assert(memcmp(sorted, expected, sizeof(expected)) == 0);
    assert(!ai_usage_limit_is_auxiliary(&limits[0]));
    for (size_t i = 1; i < subscription.limit_count; ++i) {
        assert(ai_usage_limit_is_auxiliary(&limits[i]));
    }
}

static void check_payg_sort(void)
{
    ai_usage_limit_t limits[] = {
        {.window_id = "usage", .window_kind = "informational"},
        {.window_id = "usd", .window_kind = "prepaid"},
        {.window_id = "exchange_rate"},
        {.window_id = "cny", .unit = "cents", .has_percent_remaining = true},
        {.window_id = "eur", .role = "balance"},
    };
    const size_t expected[] = {1, 3, 4, 0, 2};
    size_t sorted[5];
    ai_usage_subscription_t subscription = {.provider_id = "generic.api", .limits = limits, .limit_count = 5};
    assert(ai_usage_subscription_is_payg(&subscription));
    assert(ai_usage_sort_limits(&subscription, sorted, 5) == 5);
    assert(memcmp(sorted, expected, sizeof(expected)) == 0);
    assert(ai_usage_overview_indices(&subscription, sorted) == 2 && sorted[0] == 1 && sorted[1] == 3);

    const ai_usage_limit_t periodic[] = {
        {.window_kind = "rolling"},
        {.window_kind = "calendar"},
        {.presentation_kind = "percent"},
        {.unit = "percent"},
        {.has_percent_remaining = true},
    };
    for (size_t i = 0; i < sizeof(periodic) / sizeof(periodic[0]); ++i) {
        limits[0] = periodic[i];
        assert(!ai_usage_subscription_is_payg(&subscription));
    }
    subscription.provider_id = "deepseek.apix";
    assert(!ai_usage_subscription_is_payg(&subscription));
    subscription.provider_id = "deepseek.api";
    assert(ai_usage_subscription_is_payg(&subscription));
    subscription.provider_id = "deepseek.api.work";
    assert(ai_usage_subscription_is_payg(&subscription));
    assert(ai_usage_sort_limits(&subscription, sorted, 5) == 5);
    assert(memcmp(sorted, expected, sizeof(expected)) == 0);
    subscription.provider_id = NULL;
    subscription.limit_count = 0;
    assert(!ai_usage_subscription_is_payg(&subscription));
    assert(ai_usage_sort_limits(&subscription, sorted, 5) == 0);
    assert(ai_usage_overview_indices(&subscription, sorted) == 0);
}

static void check_overview_order(void)
{
    ai_usage_limit_t limits[] = {
        {.window_id = "monthly", .window_kind = "calendar"},
        {.window_id = "weekly", .window_kind = "calendar"},
        {.window_id = "rolling_5h", .window_kind = "rolling"},
        {.window_id = "extra_credits", .window_kind = "prepaid"},
    };
    ai_usage_subscription_t subscription = {.limits = limits, .limit_count = 4};
    size_t indices[2];
    assert(ai_usage_overview_indices(&subscription, indices) == 2 && indices[0] == 2 && indices[1] == 1);
    limits[1].has_overview = true;
    assert(ai_usage_overview_indices(&subscription, indices) == 2 && indices[0] == 2 && indices[1] == 1);
    limits[0].has_overview = limits[0].show_in_overview = true;
    assert(ai_usage_overview_indices(&subscription, indices) == 2 && indices[0] == 0 && indices[1] == 2);
    limits[1].show_in_overview = true;
    assert(ai_usage_overview_indices(&subscription, indices) == 2 && indices[0] == 1 && indices[1] == 0);
    limits[2].has_overview = limits[2].show_in_overview = true;
    assert(ai_usage_overview_indices(&subscription, indices) == 2 && indices[0] == 2 && indices[1] == 1);
    subscription.limit_count = 1;
    assert(ai_usage_overview_indices(&subscription, indices) == 1 && indices[0] == 0);
}

static void check_window_order(void)
{
    check_subscription_sort();
    check_schema_v2_windows();
    check_schema_v2_auxiliary_aliases();
    check_payg_sort();
    check_overview_order();
}

#ifdef HOME_HUB_SIMULATOR
#include "ai_usage_snapshot.h"
#include "ai_usage_store.h"
#include "assets/cjk_fonts.h"
#include "home_hub_cloud.h"
#include "screen_manager.h"
#include "sim_platform.h"
#include "ui_shell.h"
#include "wireless_manager.h"

/* Match the board's two 12-row RGB565 partial draw buffers. */
static uint16_t s_buffers[2][480 * 12];
static uint16_t s_frame[480 * 480];
static lv_display_t *s_display;
static unsigned s_content_flushes;

static void round_area(lv_event_t *event)
{
    lv_area_t *area = lv_event_get_param(event);
    area->x1 &= ~1;
    area->y1 &= ~1;
    area->x2 |= 1;
    area->y2 |= 1;
}

static void flush(lv_display_t *display, const lv_area_t *area, uint8_t *pixels)
{
    if (area->y2 >= 84) ++s_content_flushes;
    size_t stride = lv_display_get_buf_active(display)->header.stride;
    for (int32_t y = area->y1; y <= area->y2; ++y) {
        memcpy(&s_frame[y * 480 + area->x1], pixels,
               (size_t)lv_area_get_width(area) * sizeof(uint16_t));
        pixels += stride;
    }
    lv_display_flush_ready(display);
}

static void advance(uint32_t ms)
{
    for (uint32_t t = 0; t < ms; t += 10) {
        lv_tick_inc(10);
        lv_timer_handler();
    }
    lv_refr_now(s_display);
}

static lv_obj_t *find_list(lv_obj_t *screen, int32_t y, int32_t height)
{
    for (uint32_t i = 0; i < lv_obj_get_child_count(screen); ++i) {
        lv_obj_t *child = lv_obj_get_child(screen, (int32_t)i);
        if (lv_obj_get_x(child) == 32 && lv_obj_get_y(child) == y &&
            lv_obj_get_width(child) == 416 && lv_obj_get_height(child) == height &&
            lv_obj_has_flag(child, LV_OBJ_FLAG_SCROLLABLE)) {
            return child;
        }
    }
    return NULL;
}

static lv_obj_t *find_label(lv_obj_t *parent, const char *prefix)
{
    if (lv_obj_check_type(parent, &lv_label_class) &&
        strncmp(lv_label_get_text(parent), prefix, strlen(prefix)) == 0) {
        return parent;
    }
    for (uint32_t i = 0; i < lv_obj_get_child_count(parent); ++i) {
        lv_obj_t *found = find_label(lv_obj_get_child(parent, (int32_t)i), prefix);
        if (found != NULL) return found;
    }
    return NULL;
}

static void check_label_fits(lv_obj_t *parent, const char *expected)
{
    lv_obj_t *label = find_label(parent, expected);
    assert(label != NULL && strcmp(lv_label_get_text(label), expected) == 0);
    lv_obj_update_layout(label);
    int32_t width = lv_obj_get_content_width(label);
    lv_point_t size;
    lv_text_get_size(&size, expected, lv_obj_get_style_text_font(label, LV_PART_MAIN),
                     lv_obj_get_style_text_letter_space(label, LV_PART_MAIN),
                     lv_obj_get_style_text_line_space(label, LV_PART_MAIN), width, LV_TEXT_FLAG_EXPAND);
    assert(size.x <= width && size.y <= lv_obj_get_content_height(label));
}

static void check_card_children(lv_obj_t *card)
{
    lv_area_t inner;
    lv_obj_get_content_coords(card, &inner);
    uint32_t count = lv_obj_get_child_count(card);
    for (uint32_t i = 0; i < count; ++i) {
        lv_area_t area;
        lv_obj_get_coords(lv_obj_get_child(card, (int32_t)i), &area);
        assert(area.x1 >= inner.x1 && area.x2 <= inner.x2 && area.y1 >= inner.y1 && area.y2 <= inner.y2);
        for (uint32_t j = 0; j < i; ++j) {
            lv_area_t previous;
            lv_obj_get_coords(lv_obj_get_child(card, (int32_t)j), &previous);
            assert(area.x2 < previous.x1 || previous.x2 < area.x1 ||
                   area.y2 < previous.y1 || previous.y2 < area.y1);
        }
    }
}

static void check_partial_redraw(void)
{
    static uint16_t incremental[480 * 480];
    lv_refr_now(s_display);
    memcpy(incremental, s_frame, sizeof(s_frame));
    lv_obj_invalidate(lv_screen_active());
    lv_refr_now(s_display);
    assert(memcmp(incremental, s_frame, sizeof(s_frame)) == 0);
}

static lv_obj_t *find_image(lv_obj_t *parent)
{
    if (lv_obj_check_type(parent, &lv_image_class)) return parent;
    for (uint32_t i = 0; i < lv_obj_get_child_count(parent); ++i) {
        lv_obj_t *image = find_image(lv_obj_get_child(parent, (int32_t)i));
        if (image != NULL) return image;
    }
    return NULL;
}

static void check_status_bar(lv_obj_t *screen)
{
    lv_obj_t *awake = find_label(screen, "ALWAYS ON");
    lv_obj_t *wifi = find_label(screen, "Wi-Fi");
    assert(awake != NULL && wifi != NULL);
    lv_area_t area;
    lv_obj_get_coords(awake, &area);
    assert(area.x1 + area.x2 >= 478 && area.x1 + area.x2 <= 480 && area.y2 < 36);
    lv_area_t side;
    lv_obj_get_coords(wifi, &side);
    assert(side.x1 == 32 && side.x2 < area.x1);
    lv_obj_get_coords(lv_obj_get_child(screen, 2), &side);
    assert(side.x1 > area.x2 && side.x2 == 447);
}

static void check_brand_size(lv_obj_t *image)
{
    assert(image != NULL && lv_obj_get_width(image) == 38 && lv_obj_get_height(image) == 38);
    assert(lv_image_get_scale(image) == LV_SCALE_NONE);
}

static void check_overview_layout(lv_obj_t *screen)
{
    check_status_bar(screen);
    check_label_fits(screen, "AI 订阅");
    check_label_fits(screen, "刷新");
    check_label_fits(screen, "1 个受限");
    lv_obj_t *list = find_list(screen, 90, 370);
    assert(list != NULL);
    lv_obj_t *first = lv_obj_get_child(list, 0);
    assert(lv_obj_get_width(first) == 416 && lv_obj_get_height(first) == 94);
    check_brand_size(find_image(first));
    for (uint32_t i = 0; i < lv_obj_get_child_count(list); ++i) {
        check_card_children(lv_obj_get_child(list, (int32_t)i));
    }
    check_label_fits(first, "可用  +18");
    check_label_fits(first, "1分钟前");
    check_label_fits(first, "0.05%");
    lv_obj_t *kimi = lv_obj_get_child(list, 1);
    check_label_fits(kimi, "共享月额度");
    check_label_fits(kimi, "编程月额度");
    unsigned bars = 0;
    lv_area_t left = {0};
    for (uint32_t i = 0; i < lv_obj_get_child_count(first); ++i) {
        lv_obj_t *child = lv_obj_get_child(first, (int32_t)i);
        if (!lv_obj_check_type(child, &lv_bar_class)) continue;
        assert(lv_obj_get_width(child) == 188 && lv_obj_get_height(child) == 6);
        lv_area_t area;
        lv_obj_get_coords(child, &area);
        if (bars == 0) left = area;
        else assert(area.y1 == left.y1 && area.x1 - left.x2 == 13);
        ++bars;
    }
    assert(bars == 2);
}

static void open_account(const char *name)
{
    lv_obj_t *label = find_label(lv_screen_active(), name);
    assert(label != NULL);
    lv_obj_t *card = lv_obj_get_parent(label);
    lv_obj_scroll_to_view(card, LV_ANIM_OFF);
    lv_obj_send_event(card, LV_EVENT_CLICKED, NULL);
    advance(300);
    assert(strcmp(ui_shell_simulator_page(), "detail") == 0);
}

static void check_detail_cards(lv_obj_t *list, const int32_t *heights, size_t count, int32_t gap)
{
    assert(list != NULL && lv_obj_get_child_count(list) >= count);
    assert(lv_obj_get_scroll_snap_y(list) == LV_SCROLL_SNAP_NONE);
    assert(!lv_obj_has_flag(list, LV_OBJ_FLAG_SCROLL_ONE));
    int32_t y = 108;
    for (size_t i = 0; i < count; ++i) {
        lv_obj_t *card = lv_obj_get_child(list, (int32_t)i);
        lv_area_t area;
        lv_obj_get_coords(card, &area);
        assert(area.x1 == 32 && area.x2 == 447 && area.y1 == y && area.y2 < 460);
        assert(lv_obj_get_height(card) == heights[i]);
        check_card_children(card);
        y += heights[i] + gap;
    }
}

static void check_mixed_detail_layouts(void)
{
    const struct {
        const char *name;
        int32_t heights[3];
        size_t count;
        int32_t gap;
    } cases[] = {
        {"OpenCode", {106, 106, 106}, 3, 8},
        {"DeepSeek", {146}, 1, 10},
        {"ChatGPT Pro", {132, 132}, 2, 10},
    };
    assert(sim_load_scenario("mixed"));
    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); ++i) {
        ui_shell_simulator_open("usage");
        advance(300);
        if (strcmp(cases[i].name, "ChatGPT Pro") == 0) {
            lv_obj_t *title = find_label(lv_screen_active(), "ChatGPT Pro");
            assert(title != NULL);
            assert(lv_obj_get_style_text_font(title, LV_PART_MAIN) == home_hub_font_16());
        }
        open_account(cases[i].name);
        lv_obj_t *screen = lv_screen_active();
        check_detail_cards(find_list(screen, 108, 352), cases[i].heights, cases[i].count, cases[i].gap);
        lv_obj_t *hint = lv_obj_get_child(screen, -1);
        assert(lv_obj_has_flag(hint, LV_OBJ_FLAG_HIDDEN));
    }
    lv_obj_t *title = find_label(lv_screen_active(), "ChatGPT Pro / 工作账号");
    assert(title != NULL);
    const lv_font_t *font = lv_obj_get_style_text_font(title, LV_PART_MAIN);
    lv_font_glyph_dsc_t glyph;
    assert(font == home_hub_font_20() && lv_font_get_glyph_dsc(font, &glyph, 0x5de5, 0));
    assert(!glyph.is_placeholder);
}

static void check_cloud_navigation(void)
{
    home_hub_cloud_snapshot_t snapshot;
    home_hub_cloud_get_state(&snapshot);
    assert(snapshot.mode == CLOUD_MODE_USAGE);
    ui_shell_simulator_open("lock");
    home_hub_cloud_get_state(&snapshot);
    assert(snapshot.mode == CLOUD_MODE_IDLE && strcmp(ui_shell_simulator_page(), "lock") == 0);
    assert(screen_manager_wake() == ESP_OK);
    lv_obj_send_event(lv_screen_active(), LV_EVENT_CLICKED, NULL);
    advance(300);
    home_hub_cloud_get_state(&snapshot);
    assert(snapshot.mode == CLOUD_MODE_USAGE && strcmp(ui_shell_simulator_page(), "detail") == 0);

    ui_shell_simulator_open("vibe_devices");
    advance(300);
    home_hub_cloud_get_state(&snapshot);
    assert(snapshot.mode == CLOUD_MODE_VIBE_DEVICES && snapshot.has_devices);
    check_status_bar(lv_screen_active());
    ui_shell_simulator_open("settings");
    advance(300);
    home_hub_cloud_get_state(&snapshot);
    assert(snapshot.mode == CLOUD_MODE_IDLE);
}

static void check_localized_overview(void)
{
    assert(sim_load_scenario("auth"));
    ui_shell_simulator_open("usage");
    advance(300);
    check_label_fits(lv_screen_active(), "7 个需关注");

    static const char snapshot[] =
        "{\"schemaVersion\":2,\"snapshotId\":1,\"generatedAt\":1800000000,\"subscriptions\":["
        "{\"providerId\":\"test.quotas\",\"accountId\":\"test\",\"name\":\"Quotas\",\"status\":\"ok\","
        "\"source\":\"test\",\"lastUpdatedAt\":1800000000,\"limits\":["
        "{\"windowId\":\"available_resets\",\"label\":\"Available resets\",\"windowKind\":\"informational\","
        "\"unit\":\"resets\",\"status\":\"ok\",\"display\":{\"kind\":\"count\",\"valueText\":\"3 resets left\"}},"
        "{\"windowId\":\"extra_balance\",\"label\":\"Extra balance\",\"windowKind\":\"prepaid\",\"unit\":\"cents\","
        "\"status\":\"ok\",\"display\":{\"kind\":\"amount\",\"valueText\":\"123456789012345678901234567890 USD\"}}]},"
        "{\"providerId\":\"test.empty\",\"accountId\":\"test\",\"name\":\"No quotas\",\"status\":\"ok\","
        "\"source\":\"test\",\"lastUpdatedAt\":0,\"limits\":[]}]}";
    const uint8_t *payload = (const uint8_t *)snapshot;
    size_t length = sizeof(snapshot) - 1;
    assert(ai_usage_store_commit(payload, length, ai_usage_snapshot_crc32(payload, length),
                                 AI_USAGE_SCHEMA_VERSION) == AI_USAGE_STORE_COMMITTED);
    ui_shell_simulator_sync();
    lv_obj_t *screen = lv_screen_active();
    check_label_fits(screen, "2 个订阅 · 正常");
    lv_obj_t *list = find_list(screen, 90, 370);
    assert(list != NULL);
    lv_obj_t *quotas = lv_obj_get_child(list, 0);
    check_card_children(quotas);
    check_label_fits(quotas, "重置次数");
    check_label_fits(quotas, "剩 3 次");
    check_label_fits(quotas, "见网页");
    lv_obj_t *empty = lv_obj_get_child(list, 1);
    check_card_children(empty);
    check_label_fits(empty, "暂无额度数据");
    check_label_fits(empty, "未更新");

    cJSON *command = cJSON_Parse("{\"type\":\"cloud\",\"online\":false}");
    assert(command != NULL);
    sim_platform_command(command);
    check_label_fits(screen, "正在重连云端...");
    cJSON_ReplaceItemInObject(command, "online", cJSON_CreateTrue());
    sim_platform_command(command);
    cJSON_Delete(command);
    assert(wireless_wifi_set_enabled(false) == ESP_OK);
    ui_shell_simulator_sync();
    check_label_fits(screen, "云端离线");
    assert(wireless_wifi_set_enabled(true) == ESP_OK);
    ui_shell_simulator_sync();

    open_account("Quotas");
    check_label_fits(lv_screen_active(), "重置次数");
    check_label_fits(lv_screen_active(), "剩 3 次");
    ui_shell_simulator_open("usage");
    advance(300);
    open_account("No quotas");
    check_label_fits(lv_screen_active(), "暂无额度数据");
    check_label_fits(lv_screen_active(), "设备将保留上次有效快照");
}

int main(int argc, char **argv)
{
    check_window_order();
    lv_init();
    s_display = lv_display_create(480, 480);
    lv_display_set_color_format(s_display, LV_COLOR_FORMAT_RGB565);
    lv_display_set_buffers(s_display, s_buffers[0], s_buffers[1],
                           sizeof(s_buffers[0]), LV_DISPLAY_RENDER_MODE_PARTIAL);
    lv_display_set_flush_cb(s_display, flush);
    lv_display_add_event_cb(s_display, round_area, LV_EVENT_INVALIDATE_AREA, NULL);
    lv_indev_t *pointer = lv_indev_create();
    lv_indev_set_type(pointer, LV_INDEV_TYPE_POINTER);
    lv_indev_set_display(pointer, s_display);
    sim_platform_init(pointer);
    assert(sim_load_scenario("stress"));
    ui_shell_start();
    ui_shell_simulator_open("usage");
    advance(300);
    check_overview_layout(lv_screen_active());
    open_account("ChatGPT");
    lv_obj_t *screen = lv_screen_active();
    lv_obj_t *list = find_list(screen, 108, 352);
    check_status_bar(screen);
    lv_obj_t *image = find_image(screen);
    check_brand_size(image);
    lv_obj_t *refresh = lv_obj_get_parent(lv_obj_get_parent(image));
    assert(lv_obj_get_width(refresh) == 44 && lv_obj_get_height(refresh) == 44);
    const int32_t stress_heights[] = {106, 106, 106};
    check_detail_cards(list, stress_heights, 3, 8);
    assert(find_label(screen, "v +17") != NULL);
    check_partial_redraw();

    if (argc == 2 && strcmp(argv[1], "navigation") == 0) {
        ui_shell_simulator_open("usage");
        lv_obj_t *loading = lv_display_get_screen_loading(s_display);
        assert(loading != NULL);
        assert(sim_load_scenario("stress"));
        ui_shell_simulator_sync();
        assert(lv_display_get_screen_loading(s_display) == loading);
        advance(300);
        ui_shell_simulator_sync();
        assert(lv_display_get_screen_loading(s_display) == NULL);
        assert(strcmp(ui_shell_simulator_page(), "usage") == 0);
        check_partial_redraw();
        puts("PASS: data does not interrupt navigation, and applies after it finishes");
        return 0;
    }

    if (argc == 2 && strcmp(argv[1], "idle") == 0) {
        s_content_flushes = 0;
        ui_shell_simulator_sync();
        lv_refr_now(s_display);
        assert(s_content_flushes == 0);
        puts("PASS: unchanged feedback does not repaint the detail content");
        return 0;
    }

    if (argc == 2 && strcmp(argv[1], "cloud") == 0) {
        check_cloud_navigation();
        puts("PASS: lock resumes the Usage detail stream and navigation switches cloud modes");
        return 0;
    }

    check_label_fits(screen, "1分钟前更新");
    lv_obj_send_event(refresh, LV_EVENT_CLICKED, NULL);
    ai_usage_refresh_state_t state;
    home_hub_cloud_get_refresh_state(&state);
    assert(state.phase == AI_REFRESH_WAITING && state.request_id[0] != '\0');
    assert(strcmp(state.target.provider_id, "openai.codex.personal") == 0 &&
           strcmp(state.target.account_id, "personal") == 0);
    check_label_fits(screen, "等待云端响应...");
    assert(find_label(screen, "1分钟前更新") == NULL);

    /* 惯性滚动期间收到快照时，等滚动结束再重建列表。 */
    const int32_t scroll_y = 281;
    lv_obj_scroll_to_y(list, scroll_y, LV_ANIM_ON);
    advance(20);
    assert(lv_obj_is_scrolling(list));
    assert(sim_load_scenario("stress"));
    ui_shell_simulator_sync();
    assert(lv_screen_active() == screen);
    assert(lv_display_get_screen_loading(s_display) == NULL);
    advance(600);
    assert(lv_obj_get_scroll_y(list) == scroll_y);
    ui_shell_simulator_sync();
    assert(lv_display_get_screen_loading(s_display) == NULL);
    list = find_list(lv_screen_active(), 108, 352);
    assert(list != NULL && lv_obj_get_scroll_y(list) == scroll_y);
    check_partial_redraw();

    /* 内容减少时，按新列表的滚动范围限制旧位置。 */
    lv_obj_scroll_to_y(list, 1000, LV_ANIM_OFF);
    lv_refr_now(s_display);
    assert(lv_obj_get_scroll_y(list) > scroll_y && lv_obj_get_scroll_bottom(list) == 0);
    assert(lv_obj_has_flag(lv_obj_get_child(lv_screen_active(), -1), LV_OBJ_FLAG_HIDDEN));
    check_label_fits(list, "12 项更多额度 · 见网页");
    assert(sim_load_scenario("mixed"));
    ui_shell_simulator_sync();
    assert(lv_display_get_screen_loading(s_display) == NULL);
    list = find_list(lv_screen_active(), 108, 352);
    const int32_t mixed_heights[] = {106, 106, 68};
    check_detail_cards(list, mixed_heights, 3, 8);
    assert(lv_obj_get_scroll_y(list) == 0);
    check_partial_redraw();
    assert(sim_load_scenario("empty"));
    ui_shell_simulator_sync();
    assert(lv_display_get_screen_loading(s_display) == NULL);
    assert(find_list(lv_screen_active(), 108, 352) == NULL);
    check_label_fits(lv_screen_active(), "账号已移除或停用\n返回 AI 订阅页重新选择");
    check_partial_redraw();
    ui_shell_simulator_open("usage");
    advance(300);
    lv_obj_t *empty_list = find_list(lv_screen_active(), 90, 370);
    assert(empty_list != NULL);
    check_label_fits(empty_list, "暂无订阅数据");
    check_label_fits(empty_list, "请在网页控制台配置账号，\n然后点击刷新同步。");
    check_mixed_detail_layouts();
    check_localized_overview();
    puts("PASS: localized overview and detail layouts, provider refresh, scroll restoration and partial redraw");
    return 0;
}
#else
int main(void)
{
    check_window_order();
    puts("PASS: subscription priorities, pay-as-you-go, and overview selection");
    return 0;
}
#endif
