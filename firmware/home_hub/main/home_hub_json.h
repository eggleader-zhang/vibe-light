#pragma once

#include <stddef.h>

#include "cJSON.h"

/* 解析完整 JSON，限制嵌套深度，拒绝会截断 cJSON 字符串的空字符。 */
cJSON *home_hub_json_parse(const char *text, size_t length);
