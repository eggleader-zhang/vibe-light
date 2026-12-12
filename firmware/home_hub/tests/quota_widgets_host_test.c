#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include "ai_usage_widgets.h"
#include "assets/cjk_fonts.h"

static void check_card_geometry(lv_obj_t *card, int32_t height, uint32_t children)
{
    lv_obj_update_layout(card);
    assert(lv_obj_get_width(card) == 416 && lv_obj_get_height(card) == height);
    assert(lv_obj_get_child_count(card) == children);
    lv_area_t inner;
    lv_obj_get_content_coords(card, &inner);
    for (uint32_t i = 0; i < children; ++i) {
        lv_obj_t *child = lv_obj_get_child(card, (int32_t)i);
        lv_area_t area;
        lv_obj_get_coords(child, &area);
        assert(area.x1 >= inner.x1 && area.x2 <= inner.x2);
        assert(area.y1 >= inner.y1 && area.y2 <= inner.y2);
        if (lv_obj_check_type(child, &lv_label_class)) {
            const lv_font_t *font = lv_obj_get_style_text_font(child, LV_PART_MAIN);
            assert(lv_obj_get_height(child) >= lv_font_get_line_height(font));
        }
        for (uint32_t j = 0; j < i; ++j) {
            lv_area_t previous;
            lv_obj_get_coords(lv_obj_get_child(card, (int32_t)j), &previous);
            assert(area.x2 < previous.x1 || previous.x2 < area.x1 ||
                   area.y2 < previous.y1 || previous.y2 < area.y1);
        }
    }
}

static void check_line(lv_obj_t *label, const char *expected, const lv_font_t *font)
{
    assert(strcmp(lv_label_get_text(label), expected) == 0);
    assert(lv_obj_get_style_text_font(label, LV_PART_MAIN) == font);
    int32_t width = lv_obj_get_content_width(label);
    lv_point_t size;
    lv_text_get_size(&size, expected, font, 0, 0, width, LV_TEXT_FLAG_EXPAND);
    assert(size.x <= width && size.y <= lv_obj_get_content_height(label));
}

static void check_row_captions(lv_obj_t *screen)
{
    const struct {
        ai_usage_limit_t limit;
        const char *title;
        const char *value;
        const char *caption;
    } cases[] = {
        {{.label = "Available resets", .window_id = "available_resets", .value_text = "3 resets left"},
         "重置次数", "剩 3 次", "附加额度"},
        {{.label = "Exact balance", .group_title = "", .unit = "cents"}, "余额", "见网页", "预付余额"},
        {{.group_title = "Additional information", .value_text = "Included in plan"}, "用量额度", "套餐内包含", "附加信息"},
        {{.label = "Reasoning", .group_title = "Reasoning", .value_text = "Unlimited"}, "Reasoning", "不限量", "用量信息"},
    };
    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); ++i) {
        lv_obj_t *row = ai_usage_quota_card_create_variant(screen, &cases[i].limit, AI_CARD_COMPACT_ROW,
                                                          0x4DD7A2, true, 5000, NULL);
        check_card_geometry(row, 68, 4);
        check_line(lv_obj_get_child(row, 0), cases[i].title, home_hub_font_16());
        check_line(lv_obj_get_child(row, 1), cases[i].value, home_hub_font_20());
        check_line(lv_obj_get_child(row, 2), cases[i].caption, home_hub_font_14());
        check_line(lv_obj_get_child(row, 3), "可用", home_hub_font_14());
        lv_obj_delete(row);
    }
}

static void check_long_values(lv_obj_t *screen)
{
    ai_usage_limit_t credits = {.label = "Extra credits", .window_id = "extra_credits", .unit = "credits",
                                .has_remaining = true, .remaining = 123456789012ULL};
    lv_obj_t *row = ai_usage_quota_card_create_variant(screen, &credits, AI_CARD_COMPACT_ROW,
                                                      0x4DD7A2, true, 5000, NULL);
    check_card_geometry(row, 68, 4);
    check_line(lv_obj_get_child(row, 1), "123456789012 积分", home_hub_font_16());
    lv_obj_delete(row);

    const char *amounts[] = {
        "1234567890123456789012 USD",
        "123456789012345678901234567890 USD",
        "1234567890123456789012345678901234567890123456789012 USD",
    };
    const lv_font_t *fonts[] = {&lv_font_montserrat_24, home_hub_font_18(), home_hub_font_18()};
    ai_usage_limit_t balance = {.label = "Available balance", .window_kind = "prepaid", .unit = "cents"};
    for (size_t i = 0; i < sizeof(amounts) / sizeof(amounts[0]); ++i) {
        balance.value_text = amounts[i];
        lv_obj_t *reset = NULL;
        lv_obj_t *hero = ai_usage_quota_card_create_variant(screen, &balance, AI_CARD_HERO_BALANCE,
                                                           0x4DD7A2, true, 5000, &reset);
        check_card_geometry(hero, 146, 4);
        check_line(lv_obj_get_child(hero, 2), i == 2 ? "见网页" : amounts[i], fonts[i]);
        assert(reset == NULL);
        lv_obj_delete(hero);
    }
}

static void check_variants(lv_obj_t *screen)
{
    ai_usage_limit_t limits[] = {
        {.label = "5-hour limit",
         .window_kind = "rolling", .has_percent_remaining = true, .percent_remaining_bp = 7800,
         .status_text = "Available", .has_reset_at = true, .reset_at = 6000},
        {.label = "Weekly quota", .presentation_kind = "percent", .has_percent_remaining = true,
         .percent_remaining_bp = 20, .value_text = "0.2% left", .status_text = "Cached",
         .has_reset_at = true, .reset_at = 14600},
        {.label = "Reset cards", .window_id = "reset_cards", .unit = "cards", .remaining = 2,
         .has_remaining = true, .has_percent_remaining = true, .percent_remaining_bp = 4000,
         .status_text = "Empty", .has_reset_at = true, .reset_at = 6000},
        {.label = "Available balance", .unit = "cents", .value_text = "0.0001 CNY",
         .presentation_kind = "amount", .status_text = "Available"},
    };
    const struct {
        ai_usage_card_variant_t variant;
        int32_t height;
        int32_t bar_height;
        const char *title;
        const char *value;
        const char *footer;
        const char *status;
        const lv_font_t *font;
    } cases[] = {
        {AI_CARD_PERCENT_COMFORT, 132, 11, "5小时", "78%", "17分钟后重置", "可用", &lv_font_montserrat_28},
        {AI_CARD_PERCENT_COMPACT, 106, 9, "7天", "0.2%", "3小时后重置", "缓存", &lv_font_montserrat_26},
        {AI_CARD_COMPACT_ROW, 68, 0, "重置卡", "2 张", "17分钟后重置", "已空", home_hub_font_20()},
        {AI_CARD_HERO_BALANCE, 146, 0, "可用余额", "0.0001 CNY", "预付余额", "可用", &lv_font_montserrat_32},
    };
    int32_t y = 5;
    for (size_t i = 0; i < sizeof(cases) / sizeof(cases[0]); ++i) {
        lv_obj_t *reset = NULL;
        lv_obj_t *card = ai_usage_quota_card_create_variant(screen, &limits[i], cases[i].variant,
                                                           0x4DD7A2, true, 5000, &reset);
        lv_obj_set_pos(card, 32, y);
        y += cases[i].height + 6;
        bool progress = cases[i].bar_height > 0;
        check_card_geometry(card, cases[i].height, progress ? 5 : 4);
        lv_area_t coords;
        lv_obj_get_coords(card, &coords);
        assert(coords.x1 == 32 && coords.x2 == 447 && coords.y2 < 480);
        bool hero = cases[i].variant == AI_CARD_HERO_BALANCE;
        const lv_font_t *title_font = cases[i].variant == AI_CARD_PERCENT_COMFORT ? home_hub_font_18() : home_hub_font_16();
        check_line(lv_obj_get_child(card, 0), cases[i].title, title_font);
        check_line(lv_obj_get_child(card, hero ? 2 : 1), cases[i].value, cases[i].font);
        lv_obj_t *footer = lv_obj_get_child(card, hero || progress ? 3 : 2);
        check_line(footer, cases[i].footer, home_hub_font_14());
        check_line(lv_obj_get_child(card, hero ? 1 : -1), cases[i].status, home_hub_font_14());
        assert((reset != NULL) == limits[i].has_reset_at);
        if (reset != NULL) assert(reset == footer);
        uint32_t bar_count = 0;
        for (uint32_t j = 0; j < lv_obj_get_child_count(card); ++j) {
            lv_obj_t *child = lv_obj_get_child(card, (int32_t)j);
            if (lv_obj_check_type(child, &lv_bar_class)) {
                assert(lv_obj_get_width(child) == 384 && lv_obj_get_height(child) == cases[i].bar_height);
                assert(lv_bar_get_value(child) == limits[i].percent_remaining_bp);
                ++bar_count;
            }
        }
        assert(bar_count == (progress ? 1u : 0u));
    }
}

int main(int argc, char **argv)
{
    assert(argc == 2);
    lv_init();
    uint8_t *buffer = calloc(480 * 480, 4); assert(buffer != NULL);
    lv_display_t *display = lv_display_create(480, 480);
    lv_display_set_color_format(display, LV_COLOR_FORMAT_ARGB8888);
    lv_display_set_buffers(display, buffer, NULL, 480 * 480 * 4, LV_DISPLAY_RENDER_MODE_DIRECT);
    lv_obj_t *screen = lv_display_get_screen_active(display);
    lv_obj_set_style_bg_color(screen, lv_color_hex(0x091322), 0);
    ai_usage_limit_t cases[] = {
        {.label = "5-hour limit", .has_percent_remaining = true,
         .percent_remaining_bp = 20, .presentation_kind = "percent", .value_text = "0.2% left",
         .status_text = "Available", .has_reset_at = true, .reset_at = 6000},
        {.label = "Exact balance", .value_text = "0.000000000000123456789 CNY", .presentation_kind = "amount", .status_text = "Available"},
        {.label = "Future benefit", .value_text = "Included in the subscription plan. See web console for details.", .presentation_kind = "text", .status_text = "Info"},
    };
    const char *const titles[] = {"5小时", "余额", "Future benefit"};
    const char *const statuses[] = {"可用", "可用", "说明"};
    for (unsigned i = 0; i < 3; ++i) {
        lv_obj_t *reset = NULL;
        lv_obj_t *card = ai_usage_quota_card_create(screen, &cases[i], 0x4DD7A2, true, 5000, &reset);
        lv_obj_set_pos(card, 32, 12 + (int)i * 150);
        check_card_geometry(card, 136, i == 0 ? 5 : 4);
        check_line(lv_obj_get_child(card, 0), titles[i], home_hub_font_18());
        check_line(lv_obj_get_child(card, -1), statuses[i], home_hub_font_14());
        check_line(reset, i == 0 ? "17分钟后重置" : "无重置计划", home_hub_font_14());
        if (i < 2) {
            check_line(lv_obj_get_child(card, 1), i == 0 ? "剩 0.2%" : cases[i].value_text, home_hub_font_22());
        } else {
            assert(strcmp(lv_label_get_text(lv_obj_get_child(card, 1)), cases[i].value_text) == 0);
        }
    }
    lv_obj_clean(screen);
    check_row_captions(screen);
    check_long_values(screen);
    check_variants(screen);
    lv_timer_handler(); lv_refr_now(display);
    FILE *output = fopen(argv[1], "wb"); assert(output != NULL);
    fprintf(output, "P6\n480 480\n255\n");
    for (unsigned i = 0; i < 480 * 480; ++i) {
        uint8_t rgb[] = {buffer[i * 4 + 2], buffer[i * 4 + 1], buffer[i * 4]};
        assert(fwrite(rgb, 1, 3, output) == 3);
    }
    fclose(output); lv_display_delete(display); free(buffer); lv_deinit();
    puts("PASS: legacy widgets and four dense variants fit, with exact values and non-overlapping rows");
    return 0;
}
