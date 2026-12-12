#include "home_hub_cloud_stream.h"

#include <string.h>

#include "home_hub_json.h"

static void append_data(cloud_sse_parser_t *parser, char byte)
{
    if (parser->data_length + 1 >= parser->capacity) {
        parser->discard = true;
        return;
    }
    parser->data[parser->data_length++] = byte;
}

static void start_value(cloud_sse_parser_t *parser)
{
    parser->skip_space = true;
    if (parser->field_length == 4 && memcmp(parser->field, "data", 4) == 0) {
        parser->field_type = CLOUD_SSE_FIELD_DATA;
        if (parser->has_data) append_data(parser, '\n');
        parser->has_data = true;
    } else if (parser->field_length == 5 && memcmp(parser->field, "event", 5) == 0) {
        parser->field_type = CLOUD_SSE_FIELD_EVENT;
        parser->event_length = 0;
        parser->event_too_long = false;
    } else {
        parser->field_type = CLOUD_SSE_FIELD_IGNORE;
    }
}

static void finish_line(cloud_sse_parser_t *parser, cloud_sse_event_fn on_event, void *context)
{
    if (!parser->line_started) {
        if (parser->has_data && !parser->discard && !parser->event_too_long) {
            parser->event[parser->event_length] = '\0';
            parser->data[parser->data_length] = '\0';
            on_event(context, parser->event, parser->data, parser->data_length);
        }
        parser->event_length = 0;
        parser->data_length = 0;
        parser->has_data = false;
        parser->discard = false;
        parser->event_too_long = false;
    } else if (parser->field_type == CLOUD_SSE_FIELD_NAME && !parser->discard) {
        /* 没有冒号的字段等价于空值。 */
        start_value(parser);
    }
    parser->line_started = false;
    parser->field_type = CLOUD_SSE_FIELD_NAME;
    parser->field_length = 0;
    parser->skip_space = false;
}

void home_hub_cloud_sse_consume(cloud_sse_parser_t *parser, const char *bytes, size_t length,
                                cloud_sse_event_fn on_event, void *context)
{
    for (size_t i = 0; i < length; ++i) {
        char byte = bytes[i];
        if (byte == '\n' && parser->skip_lf) {
            parser->skip_lf = false;
            continue;
        }
        parser->skip_lf = byte == '\r';
        if (byte == '\r' || byte == '\n') {
            finish_line(parser, on_event, context);
            continue;
        }
        parser->line_started = true;
        if (byte == '\0') parser->discard = true;
        if (parser->discard) continue;

        switch (parser->field_type) {
        case CLOUD_SSE_FIELD_NAME:
            if (byte == ':') {
                start_value(parser);
            } else if (parser->field_length < sizeof(parser->field)) {
                parser->field[parser->field_length++] = byte;
            } else {
                parser->field_type = CLOUD_SSE_FIELD_IGNORE;
            }
            break;
        case CLOUD_SSE_FIELD_DATA:
            if (!parser->skip_space || byte != ' ') append_data(parser, byte);
            parser->skip_space = false;
            break;
        case CLOUD_SSE_FIELD_EVENT:
            if (!parser->skip_space || byte != ' ') {
                if (parser->event_length < sizeof(parser->event) - 1) {
                    parser->event[parser->event_length++] = byte;
                } else {
                    parser->event_too_long = true;
                }
            }
            parser->skip_space = false;
            break;
        case CLOUD_SSE_FIELD_IGNORE:
            break;
        }
    }
}

static const char *unique_string(const cJSON *root, const char *key)
{
    const char *value = NULL;
    for (const cJSON *item = root->child; item != NULL; item = item->next) {
        if (strcmp(key, item->string) == 0) {
            if (!cJSON_IsString(item) || value != NULL) return NULL;
            value = item->valuestring;
        }
    }
    return value;
}

bool home_hub_cloud_decode_refresh(const char *json, size_t length,
                                   char request_id[AI_USAGE_REFRESH_ID_CAPACITY],
                                   ai_usage_refresh_phase_t *phase)
{
    static const char *const names[] = {
        [AI_REFRESH_WAITING] = "waiting",
        [AI_REFRESH_QUERYING] = "querying",
        [AI_REFRESH_TRANSFERRING] = "transferring",
        [AI_REFRESH_DONE] = "done",
        [AI_REFRESH_AUTH_REQUIRED] = "auth_required",
        [AI_REFRESH_PARTIAL] = "partial",
        [AI_REFRESH_FAILED] = "failed",
    };
    cJSON *root = home_hub_json_parse(json, length);
    bool object = cJSON_IsObject(root);
    const char *id = object ? unique_string(root, "requestId") : NULL;
    size_t id_length = id != NULL ? strlen(id) : 0;
    bool valid = id_length > 0 && id_length < AI_USAGE_REFRESH_ID_CAPACITY;
    if (valid && phase != NULL) {
        const char *name = unique_string(root, "phase");
        valid = false;
        if (name != NULL) {
            for (int i = AI_REFRESH_WAITING; i <= AI_REFRESH_FAILED; ++i) {
                if (strcmp(name, names[i]) == 0) {
                    *phase = (ai_usage_refresh_phase_t)i;
                    valid = true;
                    break;
                }
            }
        }
    }
    if (valid) memcpy(request_id, id, id_length + 1);
    cJSON_Delete(root);
    return valid;
}
