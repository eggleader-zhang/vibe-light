#pragma once

#include "ai_usage_model.h"

typedef struct {
    uint32_t epoch_seconds;
    uint64_t monotonic_ms;
    bool valid;
} ai_usage_clock_t;

/* 快照的值文本最多 64 字节，单位翻译可能再增加一个字节。 */
enum { AI_USAGE_VALUE_CAPACITY = 66 };

void ai_usage_clock_anchor(ai_usage_clock_t *clock, uint32_t epoch, uint64_t monotonic_ms);
bool ai_usage_clock_now(const ai_usage_clock_t *clock, uint64_t monotonic_ms, uint32_t *epoch);
bool ai_usage_limit_has_progress(const ai_usage_limit_t *limit);
void ai_usage_format_label(char *buffer, size_t capacity, const ai_usage_limit_t *limit);
const char *ai_usage_format_status(const ai_usage_limit_t *limit);
const char *ai_usage_format_group_title(const char *group_title);
void ai_usage_format_value(char *buffer, size_t capacity, const ai_usage_limit_t *limit, bool include_left);
void ai_usage_format_reset(char *buffer, size_t capacity, const ai_usage_limit_t *limit, bool time_known, uint32_t now);
void ai_usage_format_age(char *buffer, size_t capacity, uint32_t updated, bool time_known, uint32_t now);
void ai_usage_format_age_short(char *buffer, size_t capacity, uint32_t updated, bool time_known, uint32_t now);
