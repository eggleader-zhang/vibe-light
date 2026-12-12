#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#include "esp_err.h"

#ifdef __cplusplus
extern "C" {
#endif

#define WM_MAX_WIFI_NETWORKS 16

typedef struct {
    char ssid[33];
    int8_t rssi;
    uint8_t channel;
    bool secured;
} wm_wifi_network_t;

typedef struct {
    bool enabled;
    bool scanning;
    bool connecting;
    bool connected;
    char ssid[33];
    char ip[16];
    uint8_t disconnect_reason;
    uint32_t generation;
} wm_wifi_status_t;

esp_err_t wireless_manager_init(void);

void wireless_wifi_get_status(wm_wifi_status_t *status);
size_t wireless_wifi_get_networks(wm_wifi_network_t *networks, size_t capacity);
esp_err_t wireless_wifi_set_enabled(bool enabled);
esp_err_t wireless_wifi_scan(void);
esp_err_t wireless_wifi_connect(const char *ssid, const char *password);
esp_err_t wireless_wifi_disconnect(void);

esp_err_t wireless_manager_suspend(void);
esp_err_t wireless_manager_resume(void);

#ifdef __cplusplus
}
#endif
