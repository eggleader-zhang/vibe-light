#pragma once

#include "lvgl.h"
#include "ai_usage_model.h"

/* Shared with the LVGL host renderer so layout checks exercise device widgets. */
lv_obj_t *ai_usage_quota_card_create(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                    uint32_t color, bool time_known, uint32_t now,
                                    lv_obj_t **reset_label);

typedef enum {
    AI_CARD_PERCENT_COMFORT,
    AI_CARD_PERCENT_COMPACT,
    AI_CARD_COMPACT_ROW,
    AI_CARD_HERO_BALANCE,
} ai_usage_card_variant_t;

/* 有计划重置时可取回倒计时标签，以便更新剩余时间。 */
lv_obj_t *ai_usage_quota_card_create_variant(lv_obj_t *parent, const ai_usage_limit_t *limit,
                                            ai_usage_card_variant_t variant, uint32_t color,
                                            bool time_known, uint32_t now, lv_obj_t **reset_label);
