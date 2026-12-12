#pragma once

#include "ai_usage_view_state.h"
#include "vibe_light_model.h"

#define CLOUD_ERROR_CAPACITY 96

typedef enum {
    CLOUD_CONN_UNCONFIGURED,
    CLOUD_CONN_NO_WIFI,
    CLOUD_CONN_CONNECTING,
    CLOUD_CONN_LIVE,
    CLOUD_CONN_RECONNECTING,
    CLOUD_CONN_ERROR,
} home_hub_cloud_conn_state_t;

typedef enum {
    CLOUD_MODE_IDLE,
    CLOUD_MODE_USAGE,
    CLOUD_MODE_VIBE_DEVICES,
    CLOUD_MODE_VIBE_DEVICE,
} home_hub_cloud_mode_t;

typedef struct {
    home_hub_cloud_conn_state_t connection;
    home_hub_cloud_mode_t mode;
    char device_id[VIBE_DEVICE_ID_CAPACITY];
    char error[CLOUD_ERROR_CAPACITY];
    uint32_t generation;
    bool has_devices;
    bool has_detail;
    vibe_device_list_t devices;
    vibe_device_detail_t detail;
} home_hub_cloud_snapshot_t;

void home_hub_cloud_init(void);
void home_hub_cloud_set_mode_idle(void);
/* 设为空闲后调用，等待网络任务释放所有 HTTP 和 TLS 资源。 */
void home_hub_cloud_wait_idle(void);
void home_hub_cloud_watch_usage(void);
void home_hub_cloud_watch_devices(void);
void home_hub_cloud_watch_device(const char *device_id);
home_hub_cloud_conn_state_t home_hub_cloud_connection(void);
void home_hub_cloud_get_state(home_hub_cloud_snapshot_t *out);

/* 两个标识都为 NULL 时刷新全部账号。 */
void home_hub_cloud_request_usage_refresh(const char *provider_id, const char *account_id);
void home_hub_cloud_get_refresh_state(ai_usage_refresh_state_t *out);
