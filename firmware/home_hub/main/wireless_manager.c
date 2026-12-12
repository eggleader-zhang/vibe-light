#include "wireless_manager.h"

#include <stdio.h>
#include <string.h>

#include "esp_event.h"
#include "esp_log.h"
#include "esp_netif.h"
#include "esp_wifi.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"
static const char *TAG = "wireless";

static SemaphoreHandle_t s_lock;

static wm_wifi_network_t s_wifi_networks[WM_MAX_WIFI_NETWORKS];
/* 扫描结果数组留在静态区，节省 Wi-Fi 事件任务的栈空间。 */
static wifi_ap_record_t s_wifi_scan_records[WM_MAX_WIFI_NETWORKS];
static size_t s_wifi_network_count;
static wm_wifi_status_t s_wifi_status;
static bool s_wifi_started;
static bool s_suspended;
static bool s_connect_requested;

static void state_lock(void)
{
    xSemaphoreTake(s_lock, portMAX_DELAY);
}

static void state_unlock(void)
{
    xSemaphoreGive(s_lock);
}

static void copy_text(char *destination, size_t capacity, const char *source)
{
    if (capacity == 0) {
        return;
    }
    snprintf(destination, capacity, "%s", source != NULL ? source : "");
}

static void wifi_event_handler(void *arg, esp_event_base_t event_base,
                               int32_t event_id, void *event_data)
{
    (void)arg;

    if (event_base == WIFI_EVENT && event_id == WIFI_EVENT_SCAN_DONE) {
        uint16_t count = WM_MAX_WIFI_NETWORKS;
        esp_err_t result = esp_wifi_scan_get_ap_records(&count,
                                                        s_wifi_scan_records);

        state_lock();
        s_wifi_status.scanning = false;
        s_wifi_network_count = 0;
        if (result == ESP_OK) {
            for (uint16_t i = 0; i < count; ++i) {
                const char *ssid = (const char *)s_wifi_scan_records[i].ssid;
                if (ssid[0] == '\0') {
                    continue;
                }

                bool duplicate = false;
                for (size_t j = 0; j < s_wifi_network_count; ++j) {
                    if (strcmp(s_wifi_networks[j].ssid, ssid) == 0) {
                        duplicate = true;
                        break;
                    }
                }
                if (duplicate) {
                    continue;
                }

                wm_wifi_network_t *network = &s_wifi_networks[s_wifi_network_count++];
                copy_text(network->ssid, sizeof(network->ssid), ssid);
                network->rssi = s_wifi_scan_records[i].rssi;
                network->channel = s_wifi_scan_records[i].primary;
                network->secured =
                    s_wifi_scan_records[i].authmode != WIFI_AUTH_OPEN;
            }
        }
        size_t network_count = s_wifi_network_count;
        ++s_wifi_status.generation;
        state_unlock();

        ESP_LOGI(TAG, "Wi-Fi scan complete: %u network(s)",
                 (unsigned)network_count);
        return;
    }

    if (event_base == WIFI_EVENT && event_id == WIFI_EVENT_STA_CONNECTED) {
        const wifi_event_sta_connected_t *connected = event_data;
        state_lock();
        if (s_suspended || !s_wifi_status.enabled || !s_connect_requested) {
            state_unlock();
            return;
        }
        size_t length = connected->ssid_len;
        if (length >= sizeof(s_wifi_status.ssid)) {
            length = sizeof(s_wifi_status.ssid) - 1;
        }
        memcpy(s_wifi_status.ssid, connected->ssid, length);
        s_wifi_status.ssid[length] = '\0';
        ++s_wifi_status.generation;
        state_unlock();
        return;
    }

    if (event_base == WIFI_EVENT && event_id == WIFI_EVENT_STA_DISCONNECTED) {
        const wifi_event_sta_disconnected_t *disconnected = event_data;
        state_lock();
        s_wifi_status.connecting = false;
        s_wifi_status.connected = false;
        s_wifi_status.ip[0] = '\0';
        s_wifi_status.disconnect_reason = disconnected->reason;
        ++s_wifi_status.generation;
        state_unlock();
        ESP_LOGW(TAG, "Wi-Fi disconnected, reason=%u", disconnected->reason);
        return;
    }

    if (event_base == IP_EVENT && event_id == IP_EVENT_STA_GOT_IP) {
        const ip_event_got_ip_t *got_ip = event_data;
        state_lock();
        if (s_suspended || !s_wifi_status.enabled || !s_connect_requested) {
            state_unlock();
            return;
        }
        s_wifi_status.connecting = false;
        s_wifi_status.connected = true;
        snprintf(s_wifi_status.ip, sizeof(s_wifi_status.ip), IPSTR,
                 IP2STR(&got_ip->ip_info.ip));
        s_wifi_status.disconnect_reason = 0;
        ++s_wifi_status.generation;
        state_unlock();
        ESP_LOGI(TAG, "Wi-Fi connected, address=" IPSTR, IP2STR(&got_ip->ip_info.ip));
    }
}

void wireless_wifi_get_status(wm_wifi_status_t *status)
{
    if (status == NULL) {
        return;
    }
    state_lock();
    *status = s_wifi_status;
    state_unlock();
}

size_t wireless_wifi_get_networks(wm_wifi_network_t *networks, size_t capacity)
{
    state_lock();
    size_t count = s_wifi_network_count < capacity ? s_wifi_network_count : capacity;
    if (networks != NULL && count > 0) {
        memcpy(networks, s_wifi_networks, count * sizeof(*networks));
    }
    state_unlock();
    return count;
}

static esp_err_t wifi_start_connection(const char *ssid)
{
    state_lock();
    s_connect_requested = true;
    s_wifi_status.scanning = false;
    s_wifi_status.connecting = true;
    s_wifi_status.connected = false;
    copy_text(s_wifi_status.ssid, sizeof(s_wifi_status.ssid), ssid);
    s_wifi_status.ip[0] = '\0';
    s_wifi_status.disconnect_reason = 0;
    ++s_wifi_status.generation;
    state_unlock();

    esp_err_t result = esp_wifi_connect();
    if (result != ESP_OK) {
        state_lock();
        s_wifi_status.connecting = false;
        ++s_wifi_status.generation;
        state_unlock();
    }
    return result;
}

static esp_err_t wifi_connect_saved(void)
{
    wifi_config_t config;
    esp_err_t result = esp_wifi_get_config(WIFI_IF_STA, &config);
    if (result != ESP_OK) return result;
    if (config.sta.ssid[0] == '\0') return ESP_ERR_NOT_FOUND;
    char ssid[sizeof(config.sta.ssid) + 1] = {0};
    memcpy(ssid, config.sta.ssid, sizeof(config.sta.ssid));
    return wifi_start_connection(ssid);
}

esp_err_t wireless_wifi_set_enabled(bool enabled)
{
    if (enabled) {
        if (!s_wifi_started) {
            esp_err_t result = esp_wifi_start();
            if (result != ESP_OK) {
                return result;
            }
            s_wifi_started = true;
        }
        state_lock();
        s_wifi_status.enabled = true;
        ++s_wifi_status.generation;
        state_unlock();
        return wifi_connect_saved() == ESP_OK ? ESP_OK : wireless_wifi_scan();
    }

    esp_wifi_disconnect();
    esp_err_t result = s_wifi_started ? esp_wifi_stop() : ESP_OK;
    if (result == ESP_OK) {
        s_wifi_started = false;
        state_lock();
        s_wifi_status.enabled = false;
        s_wifi_status.scanning = false;
        s_wifi_status.connecting = false;
        s_wifi_status.connected = false;
        s_connect_requested = false;
        s_wifi_status.ip[0] = '\0';
        s_wifi_network_count = 0;
        ++s_wifi_status.generation;
        state_unlock();
    }
    return result;
}

esp_err_t wireless_wifi_scan(void)
{
    state_lock();
    bool can_scan = !s_suspended && s_wifi_status.enabled &&
                    !s_wifi_status.scanning && !s_wifi_status.connecting;
    state_unlock();
    if (!can_scan) {
        return ESP_ERR_INVALID_STATE;
    }

    wifi_scan_config_t config = {
        .show_hidden = false,
        .scan_type = WIFI_SCAN_TYPE_ACTIVE,
    };
    esp_err_t result = esp_wifi_scan_start(&config, false);
    if (result == ESP_OK) {
        state_lock();
        s_wifi_status.scanning = true;
        s_wifi_network_count = 0;
        ++s_wifi_status.generation;
        state_unlock();
    }
    return result;
}

esp_err_t wireless_wifi_connect(const char *ssid, const char *password)
{
    if (ssid == NULL || ssid[0] == '\0') {
        return ESP_ERR_INVALID_ARG;
    }

    wifi_config_t config = {0};
    size_t ssid_length = strnlen(ssid, sizeof(config.sta.ssid) + 1U);
    size_t password_length = password != NULL
                                 ? strnlen(password, sizeof(config.sta.password) + 1U)
                                 : 0;
    if (ssid_length > sizeof(config.sta.ssid) ||
        password_length > sizeof(config.sta.password)) {
        return ESP_ERR_INVALID_ARG;
    }
    memcpy(config.sta.ssid, ssid, ssid_length);
    if (password_length > 0) {
        memcpy(config.sta.password, password, password_length);
    }
    config.sta.threshold.authmode = password_length > 0 ? WIFI_AUTH_WPA2_PSK
                                                        : WIFI_AUTH_OPEN;
    config.sta.pmf_cfg.capable = true;
    config.sta.pmf_cfg.required = false;

    esp_wifi_scan_stop();
    esp_wifi_disconnect();
    esp_err_t result = esp_wifi_set_config(WIFI_IF_STA, &config);
    return result == ESP_OK ? wifi_start_connection(ssid) : result;
}

esp_err_t wireless_wifi_disconnect(void)
{
    state_lock();
    s_connect_requested = false;
    state_unlock();
    return esp_wifi_disconnect();
}

esp_err_t wireless_manager_suspend(void)
{
    state_lock();
    if (s_suspended) {
        state_unlock();
        return ESP_OK;
    }
    s_suspended = true;
    bool wifi_started = s_wifi_started;
    s_wifi_status.scanning = false;
    s_wifi_status.connecting = false;
    s_wifi_status.connected = false;
    s_wifi_status.ip[0] = '\0';
    ++s_wifi_status.generation;
    state_unlock();

    esp_err_t result = ESP_OK;
    if (wifi_started) {
        esp_wifi_scan_stop();
        esp_wifi_disconnect();
        result = esp_wifi_stop();
        if (result == ESP_OK) {
            s_wifi_started = false;
        }
    }

    ESP_LOGI(TAG, "Wireless suspended for screen-off sleep");
    return result;
}

esp_err_t wireless_manager_resume(void)
{
    state_lock();
    if (!s_suspended) {
        state_unlock();
        return ESP_OK;
    }
    s_suspended = false;
    bool wifi_enabled = s_wifi_status.enabled;
    bool reconnect_wifi = s_connect_requested;
    state_unlock();

    esp_err_t result = ESP_OK;
    if (wifi_enabled) {
        if (!s_wifi_started) {
            result = esp_wifi_start();
            if (result != ESP_OK) return result;
            s_wifi_started = true;
        }
        if (reconnect_wifi) result = wifi_connect_saved();
    }
    ESP_LOGI(TAG, "Wireless resumed after screen wake");
    return result;
}

esp_err_t wireless_manager_init(void)
{
    s_lock = xSemaphoreCreateMutex();
    if (s_lock == NULL) {
        return ESP_ERR_NO_MEM;
    }

    ESP_ERROR_CHECK(esp_netif_init());
    esp_err_t event_result = esp_event_loop_create_default();
    if (event_result != ESP_OK && event_result != ESP_ERR_INVALID_STATE) {
        return event_result;
    }
    esp_netif_create_default_wifi_sta();

    wifi_init_config_t wifi_config = WIFI_INIT_CONFIG_DEFAULT();
    ESP_ERROR_CHECK(esp_wifi_init(&wifi_config));
    ESP_ERROR_CHECK(esp_wifi_set_storage(WIFI_STORAGE_FLASH));
    ESP_ERROR_CHECK(esp_wifi_set_mode(WIFI_MODE_STA));
    ESP_ERROR_CHECK(esp_event_handler_register(WIFI_EVENT, ESP_EVENT_ANY_ID,
                                               wifi_event_handler, NULL));
    ESP_ERROR_CHECK(esp_event_handler_register(IP_EVENT, IP_EVENT_STA_GOT_IP,
                                               wifi_event_handler, NULL));

    state_lock();
    s_suspended = false;
    s_connect_requested = false;
    s_wifi_status.enabled = true;
    s_wifi_status.generation = 1;
    state_unlock();

    ESP_ERROR_CHECK(esp_wifi_start());
    s_wifi_started = true;
    if (wifi_connect_saved() != ESP_OK) wireless_wifi_scan();

    ESP_LOGI(TAG, "Wi-Fi manager initialized");
    return ESP_OK;
}
