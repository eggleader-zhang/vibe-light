#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#define VIBE_MAX_DEVICES 16
#define VIBE_MAX_AGENTS 12
#define VIBE_DEVICE_ID_CAPACITY 129

typedef enum {
    VIBE_STATE_OFFLINE,
    VIBE_STATE_IDLE,
    VIBE_STATE_RUNNING,
    VIBE_STATE_WAITING_INPUT,
} vibe_state_t;

typedef struct {
    char device_id[VIBE_DEVICE_ID_CAPACITY];
    char device_name[97];
    bool online;
    vibe_state_t state;
    uint32_t waiting_count;
    uint32_t running_count;
    uint32_t idle_count;
    int64_t updated_at;
} vibe_device_t;

typedef struct {
    char session_id[129];
    char harness[33];
    char project[97];
    char title[145];
    vibe_state_t state;
    char detail[193];
    int64_t updated_at;
} vibe_agent_item_t;

typedef struct {
    int64_t server_time;
    size_t device_count;
    vibe_device_t devices[VIBE_MAX_DEVICES];
} vibe_device_list_t;

typedef struct {
    int64_t server_time;
    vibe_device_t device;
    size_t agent_count;
    vibe_agent_item_t agents[VIBE_MAX_AGENTS];
} vibe_device_detail_t;

void vibe_light_copy_utf8(char *out, size_t capacity, const char *text);
int64_t vibe_light_timestamp_seconds(int64_t timestamp);
vibe_state_t vibe_light_device_state(const vibe_device_t *device);
bool vibe_light_parse_device_list(const char *json, vibe_device_list_t *out);
bool vibe_light_parse_device_detail(const char *json, vibe_device_detail_t *out);
