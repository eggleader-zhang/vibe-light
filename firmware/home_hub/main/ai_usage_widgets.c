#include "ai_usage_widgets.h"

#include <string.h>
#include "ai_usage_presentation.h"
#include "ai_usage_view_state.h"
#include "assets/cjk_fonts.h"

enum {
    CARD_WIDTH = 416,
    CARD_INNER_WIDTH = 384,
    CARD_INSET = 15,
    COLUMN_GAP = 8,
};

static lv_obj_t *text(lv_obj_t *parent, const char *value, const lv_font_t *font, uint32_t color)
{
    lv_obj_t *label = lv_label_create(parent);
    lv_label_set_text(label, value);
    lv_obj_set_style_text_font(label, font, 0);
    lv_obj_set_style_text_color(label, lv_color_hex(color), 0);
    return label;
}

static lv_obj_t *card_create(lv_obj_t *parent, int32_t height, uint32_t color)
{
    lv_obj_t *card = lv_obj_create(parent);
    lv_obj_remove_style_all(card);
    lv_obj_clear_flag(card, LV_OBJ_FLAG_SCROLLABLE);
    lv_obj_set_size(card, CARD_WIDTH, height);
    lv_obj_set_style_bg_color(card, lv_color_hex(0x17243A), 0);
    lv_obj_set_style_bg_opa(card, LV_OPA_COVER, 0);
    lv_obj_set_style_radius(card, 18, 0);
    lv_obj_set_style_border_width(card, 1, 0);
    lv_obj_set_style_border_color(card, lv_color_hex(color), 0);
    return card;
}

static void progress_bar_create(lv_obj_t *card, const ai_usage_limit_t *limit,
                                uint32_t color, int32_t x, int32_t y, int32_t width, int32_t height)
{
    lv_obj_t *bar = lv_bar_create(card);
    lv_obj_remove_style_all(bar);
    lv_obj_clear_flag(bar, LV_OBJ_FLAG_CLICKABLE);
    lv_obj_set_size(bar, width, height);
    lv_obj_set_pos(bar, x, y);
    lv_obj_set_style_radius(bar, LV_RADIUS_CIRCLE, 0);
    lv_obj_set_style_bg_color(bar, lv_color_hex(0x30415B), 0);
    lv_obj_set_style_bg_opa(bar, LV_OPA_COVER, 0);
    lv_obj_set_style_radius(bar, LV_RADIUS_CIRCLE, LV_PART_INDICATOR);
    lv_obj_set_style_bg_color(bar, lv_color_hex(color), LV_PART_INDICATOR);
    lv_obj_set_style_bg_opa(bar, LV_OPA_COVER, LV_PART_INDICATOR);
    lv_bar_set_range(bar, 0, 10000);
    lv_bar_set_value(bar, limit->percent_remaining_bp, LV_ANIM_OFF);
}

static const char *quota_status(const ai_usage_limit_t *limit)
{
    return ai_usage_format_status(limit);
}

lv_obj_t *ai_usage_quota_card_create(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                    uint32_t color, bool time_known, uint32_t now,
                                    lv_obj_t **reset_label)
{
    lv_obj_t *card = card_create(parent, 136, color);

    char label[65];
    ai_usage_format_label(label, sizeof(label), limit);
    lv_obj_t *name = text(card, label, home_hub_font_18(), 0xF4F7FF);
    lv_obj_set_size(name, 388, 23);
    lv_label_set_long_mode(name, LV_LABEL_LONG_DOT);
    lv_obj_set_pos(name, 14, 9);

    char value[AI_USAGE_VALUE_CAPACITY];
    ai_usage_format_value(value, sizeof(value), limit, true);
    bool progress = ai_usage_limit_has_progress(limit);
    lv_obj_t *amount = text(card, value, strlen(value) > 32 ? home_hub_font_18() : home_hub_font_22(), color);
    lv_obj_set_size(amount, 388, progress ? 48 : 66);
    lv_label_set_long_mode(amount, LV_LABEL_LONG_WRAP);
    lv_obj_set_pos(amount, 14, 35);
    if (progress) {
        progress_bar_create(card, limit, color, 14, 87, 388, 9);
    }

    char reset[64];
    ai_usage_format_reset(reset, sizeof(reset), limit, time_known, now);
    *reset_label = text(card, reset, home_hub_font_14(), 0x96A9C3);
    lv_obj_set_width(*reset_label, 258);
    lv_label_set_long_mode(*reset_label, LV_LABEL_LONG_DOT);
    lv_obj_align(*reset_label, LV_ALIGN_BOTTOM_LEFT, 14, -10);
    lv_obj_t *status = text(card, quota_status(limit), home_hub_font_14(), color);
    lv_obj_set_width(status, 120);
    lv_label_set_long_mode(status, LV_LABEL_LONG_DOT);
    lv_obj_set_style_text_align(status, LV_TEXT_ALIGN_RIGHT, 0);
    lv_obj_align(status, LV_ALIGN_BOTTOM_RIGHT, -14, -10);
    return card;
}

static lv_obj_t *single_line(lv_obj_t *card, const char *value, const lv_font_t *font, uint32_t color,
                            int32_t x, int32_t y, int32_t width, lv_text_align_t align)
{
    lv_obj_t *label = text(card, value, font, color);
    lv_obj_set_size(label, width, lv_font_get_line_height(font));
    lv_label_set_long_mode(label, LV_LABEL_LONG_DOT);
    lv_obj_set_style_text_align(label, align, 0);
    lv_obj_set_pos(label, x, y);
    return label;
}

static bool value_fits(const char *value, const lv_font_t *font, int32_t width)
{
    lv_point_t size;
    lv_text_get_size(&size, value, font, 0, 0, width, LV_TEXT_FLAG_EXPAND);
    return size.x <= width && size.y <= lv_font_get_line_height(font);
}

static const lv_font_t *fit_value(const char **value, int32_t width, const lv_font_t *large,
                                  const lv_font_t *medium, const lv_font_t *small)
{
    for (const unsigned char *byte = (const unsigned char *)*value; *byte != '\0'; ++byte) {
        if (*byte >= 0x80) {
            /* 中文值使用带中文字库的字号。 */
            large = home_hub_font_20();
            medium = NULL;
            break;
        }
    }
    if (value_fits(*value, large, width)) {
        return large;
    }
    if (medium != NULL && value_fits(*value, medium, width)) {
        return medium;
    }
    if (!value_fits(*value, small, width)) {
        /* 金额或计数超出可用宽度时保留查看入口，避免显示截断数值。 */
        *value = "见网页";
    }
    return small;
}

static lv_obj_t *card_footer_create(lv_obj_t *card, const char *detail, const char *status,
                                    uint32_t color, int32_t y, int32_t status_width)
{
    int32_t left_width = CARD_INNER_WIDTH - status_width - COLUMN_GAP;
    lv_obj_t *label = single_line(card, detail, home_hub_font_14(), 0x96A9C3,
                                  CARD_INSET, y, left_width, LV_TEXT_ALIGN_LEFT);
    single_line(card, status, home_hub_font_14(), color,
                CARD_INSET + left_width + COLUMN_GAP, y, status_width, LV_TEXT_ALIGN_RIGHT);
    return label;
}

static const char *row_caption(const ai_usage_limit_t *limit)
{
    const char *group_title = limit->group_title;
    if (group_title != NULL && group_title[0] != '\0' &&
        (limit->label == NULL || strcmp(group_title, limit->label) != 0)) {
        return ai_usage_format_group_title(group_title);
    }
    if (ai_usage_limit_is_balance(limit)) {
        return "预付余额";
    }
    return ai_usage_limit_is_auxiliary(limit) ? "附加额度" : "用量信息";
}

lv_obj_t *ai_usage_quota_card_create_variant(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                            ai_usage_card_variant_t variant, uint32_t color,
                                            bool time_known, uint32_t now, lv_obj_t **reset_label)
{
    char label[65];
    ai_usage_format_label(label, sizeof(label), limit);
    char formatted_value[AI_USAGE_VALUE_CAPACITY];
    ai_usage_format_value(formatted_value, sizeof(formatted_value), limit, false);
    const char *value = formatted_value;
    const char *status = quota_status(limit);
    char reset[64];
    ai_usage_format_reset(reset, sizeof(reset), limit, time_known, now);
    lv_obj_t *card;
    lv_obj_t *detail;

    if (variant == AI_CARD_HERO_BALANCE) {
        card = card_create(parent, 146, color);
        single_line(card, label, home_hub_font_16(), 0x96A9C3,
                    CARD_INSET, 16, 230, LV_TEXT_ALIGN_LEFT);
        single_line(card, status, home_hub_font_14(), color,
                    CARD_INSET + 238, 17, 146, LV_TEXT_ALIGN_RIGHT);
        const lv_font_t *font = fit_value(&value, CARD_INNER_WIDTH, &lv_font_montserrat_32,
                                          &lv_font_montserrat_24, home_hub_font_18());
        lv_obj_t *amount = single_line(card, value, font, 0xF4F7FF,
                                       CARD_INSET, 0, CARD_INNER_WIDTH, LV_TEXT_ALIGN_LEFT);
        lv_obj_align(amount, LV_ALIGN_LEFT_MID, CARD_INSET, 0);
        detail = single_line(card, limit->has_reset_at ? reset : "预付余额", home_hub_font_14(),
                             0x96A9C3, CARD_INSET, 111, CARD_INNER_WIDTH, LV_TEXT_ALIGN_LEFT);
    } else if (variant == AI_CARD_COMPACT_ROW) {
        card = card_create(parent, 68, color);
        const int32_t amount_width = 178;
        const int32_t title_width = CARD_INNER_WIDTH - amount_width - COLUMN_GAP;
        const lv_font_t *font = fit_value(&value, amount_width, home_hub_font_20(),
                                          NULL, home_hub_font_16());
        single_line(card, label, home_hub_font_16(), 0xF4F7FF,
                    CARD_INSET, 12, title_width, LV_TEXT_ALIGN_LEFT);
        single_line(card, value, font, color,
                    CARD_INSET + title_width + COLUMN_GAP, 11, amount_width, LV_TEXT_ALIGN_RIGHT);
        detail = card_footer_create(card, limit->has_reset_at ? reset : row_caption(limit), status,
                                    color, 38, amount_width);
    } else {
        bool comfort = variant == AI_CARD_PERCENT_COMFORT;
        card = card_create(parent, comfort ? 132 : 106, color);
        const int32_t amount_width = 144;
        const int32_t title_width = CARD_INNER_WIDTH - amount_width - COLUMN_GAP;
        const lv_font_t *font = fit_value(&value, amount_width,
                                          comfort ? &lv_font_montserrat_28 : &lv_font_montserrat_26,
                                          NULL, home_hub_font_18());
        single_line(card, label, comfort ? home_hub_font_18() : home_hub_font_16(),
                    0xF4F7FF, CARD_INSET, comfort ? 21 : 15, title_width, LV_TEXT_ALIGN_LEFT);
        single_line(card, value, font, color, CARD_INSET + title_width + COLUMN_GAP,
                    comfort ? 16 : 10, amount_width, LV_TEXT_ALIGN_RIGHT);
        if (ai_usage_limit_has_progress(limit)) {
            progress_bar_create(card, limit, color, CARD_INSET, comfort ? 62 : 49,
                                CARD_INNER_WIDTH, comfort ? 11 : 9);
        }
        detail = card_footer_create(card, reset, status, color, comfort ? 94 : 73, 146);
    }
    if (reset_label != NULL) {
        *reset_label = limit->has_reset_at ? detail : NULL;
    }
    return card;
}
