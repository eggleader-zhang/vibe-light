#pragma once

#include "ai_usage_view_state.h"

typedef enum {
    CLOUD_SSE_FIELD_NAME,
    CLOUD_SSE_FIELD_IGNORE,
    CLOUD_SSE_FIELD_EVENT,
    CLOUD_SSE_FIELD_DATA,
} cloud_sse_field_t;

typedef struct {
    char *data;
    size_t capacity;
    size_t data_length;
    char event[32];
    size_t event_length;
    char field[5];
    size_t field_length;
    cloud_sse_field_t field_type;
    bool line_started;
    bool skip_lf;
    bool skip_space;
    bool has_data;
    bool discard;
    bool event_too_long;
} cloud_sse_parser_t;

typedef void (*cloud_sse_event_fn)(void *context, const char *event, const char *data, size_t length);

void home_hub_cloud_sse_consume(cloud_sse_parser_t *parser, const char *bytes, size_t length,
                                cloud_sse_event_fn on_event, void *context);
bool home_hub_cloud_decode_refresh(const char *json, size_t length,
                                   char request_id[AI_USAGE_REFRESH_ID_CAPACITY],
                                   ai_usage_refresh_phase_t *phase);
