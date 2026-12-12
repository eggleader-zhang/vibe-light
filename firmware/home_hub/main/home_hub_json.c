#include "home_hub_json.h"

#include <stdbool.h>
#include <string.h>

static bool json_space(char byte)
{
    return byte == ' ' || byte == '\t' || byte == '\r' || byte == '\n';
}

static bool json_digit(char byte)
{
    return byte >= '0' && byte <= '9';
}

static const char *number_end(const char *cursor, const char *end)
{
    if (*cursor == '-') ++cursor;
    if (cursor == end || !json_digit(*cursor)) return NULL;
    if (*cursor++ != '0') {
        while (cursor < end && json_digit(*cursor)) ++cursor;
    }
    if (cursor < end && *cursor == '.') {
        ++cursor;
        if (cursor == end || !json_digit(*cursor)) return NULL;
        while (cursor < end && json_digit(*cursor)) ++cursor;
    }
    if (cursor < end && (*cursor == 'e' || *cursor == 'E')) {
        ++cursor;
        if (cursor < end && (*cursor == '+' || *cursor == '-')) ++cursor;
        if (cursor == end || !json_digit(*cursor)) return NULL;
        while (cursor < end && json_digit(*cursor)) ++cursor;
    }
    if (cursor == end || json_space(*cursor) || *cursor == ',' || *cursor == ']' || *cursor == '}') {
        return cursor;
    }
    return NULL;
}

static bool json_input_is_bounded(const char *text, const char *end)
{
    bool quoted = false;
    unsigned depth = 0;
    for (const char *cursor = text; cursor < end; ++cursor) {
        char byte = *cursor;
        if ((unsigned char)byte < 0x20 && (quoted || !json_space(byte))) return false;
        if (byte == '"') {
            quoted = !quoted;
        } else if (quoted && byte == '\\') {
            ++cursor;
            if (cursor == end || (unsigned char)*cursor < 0x20 ||
                (end - cursor >= 5 && memcmp(cursor, "u0000", 5) == 0)) return false;
        } else if (!quoted) {
            if ((byte == '{' || byte == '[') && ++depth > 9) return false;
            if (byte == '}' || byte == ']') {
                if (depth == 0) return false;
                --depth;
            } else if (byte == '-' || json_digit(byte)) {
                const char *next = number_end(cursor, end);
                if (next == NULL) return false;
                cursor = next - 1;
            }
        }
    }
    return !quoted && depth == 0;
}

cJSON *home_hub_json_parse(const char *text, size_t length)
{
    if (text == NULL || length == 0 || !json_input_is_bounded(text, text + length)) return NULL;

    const char *parsed_end = NULL;
    cJSON *root = cJSON_ParseWithLengthOpts(text, length, &parsed_end, false);
    if (root == NULL) return NULL;

    const char *end = text + length;
    while (parsed_end < end && json_space(*parsed_end)) ++parsed_end;
    if (parsed_end == end) return root;

    cJSON_Delete(root);
    return NULL;
}
