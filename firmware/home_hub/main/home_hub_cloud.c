#include "home_hub_cloud.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>

#include "ai_usage_snapshot.h"
#include "ai_usage_store.h"
#include "cJSON.h"
#include "esp_crt_bundle.h"
#include "esp_heap_caps.h"
#include "esp_http_client.h"
#include "esp_log.h"
#include "esp_timer.h"
#include "esp_transport.h"
#include "esp_transport_ssl.h"
#include "esp_transport_tcp.h"
#include "freertos/FreeRTOS.h"
#include "freertos/event_groups.h"
#include "freertos/semphr.h"
#include "freertos/task.h"
#include "home_hub_cloud_stream.h"
#include "lwip/sockets.h"
#include "wireless_manager.h"

#if defined(__has_include)
#if __has_include("home_hub_cloud_local.h")
#include "home_hub_cloud_local.h"
#elif __has_include("vibe_relay_local.h")
#include "vibe_relay_local.h"
#endif
#endif

#ifndef HOME_HUB_CLOUD_BASE_URL
#ifdef VIBE_RELAY_BASE_URL
#define HOME_HUB_CLOUD_BASE_URL VIBE_RELAY_BASE_URL
#else
#define HOME_HUB_CLOUD_BASE_URL ""
#endif
#endif
#ifndef HOME_HUB_CLOUD_TOKEN
#ifdef VIBE_RELAY_TOKEN
#define HOME_HUB_CLOUD_TOKEN VIBE_RELAY_TOKEN
#else
#define HOME_HUB_CLOUD_TOKEN ""
#endif
#endif

#define CLOUD_PSRAM (MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT)
#define CLOUD_READ_TIMEOUT_MS 1200
#define CLOUD_HTTP_TIMEOUT_MS 3500
#define CLOUD_POST_BODY_TIMEOUT_US INT64_C(8000000)
#define CLOUD_SILENCE_US INT64_C(65000000)
#define CLOUD_MAX_RETRY_SECONDS 15u
#define CLOUD_HTTP_IDLE BIT0
#define CLOUD_VIBE_FRAME_BYTES (32 * 1024 - 1)
#define CLOUD_REFRESH_RESPONSE_BYTES 1024
#define CLOUD_DEVICES_PATH "/api/v1/stream/devices"
#define CLOUD_USAGE_PATH "/api/v1/stream/usage"
#define CLOUD_REFRESH_PATH "/api/v1/usage/refresh"
#define CLOUD_URL_CAPACITY (sizeof(HOME_HUB_CLOUD_BASE_URL) + sizeof(CLOUD_DEVICES_PATH) + 3 * VIBE_DEVICE_ID_CAPACITY)

static const char *TAG = "home_hub_cloud";

typedef struct {
    home_hub_cloud_mode_t mode;
    uint32_t revision;
    char device_id[VIBE_DEVICE_ID_CAPACITY];
} watch_request_t;

typedef union {
    vibe_device_list_t devices;
    vibe_device_detail_t detail;
} vibe_event_t;

typedef struct {
    const watch_request_t *watch;
    vibe_event_t *vibe;
} stream_context_t;

typedef struct {
    esp_transport_handle_t transport;
    esp_http_client_handle_t http;
    bool sse_content_type;
} cloud_http_t;

typedef enum {
    CLOUD_OP_NONE,
    CLOUD_OP_STREAM,
    CLOUD_OP_REFRESH,
} cloud_operation_t;

static home_hub_cloud_snapshot_t *s_snapshot;
static ai_usage_refresh_state_t s_refresh;
static bool s_refresh_pending;
static uint32_t s_revision;
static int s_socket = -1;
static StaticSemaphore_t s_mutex_storage;
static SemaphoreHandle_t s_mutex;
static StaticEventGroup_t s_http_events_storage;
static EventGroupHandle_t s_http_events;
static TaskHandle_t s_worker;

static uint64_t now_ms(void)
{
    return (uint64_t)esp_timer_get_time() / 1000;
}

static void *cloud_alloc(size_t size)
{
    void *buffer = heap_caps_malloc(size, CLOUD_PSRAM);
    return buffer != NULL ? buffer : malloc(size);
}

static bool wifi_connected(void)
{
    wm_wifi_status_t wifi = {0};
    wireless_wifi_get_status(&wifi);
    return wifi.connected;
}

static bool configured(home_hub_cloud_mode_t mode)
{
    return HOME_HUB_CLOUD_BASE_URL[0] != '\0' &&
        (mode != CLOUD_MODE_USAGE || HOME_HUB_CLOUD_TOKEN[0] != '\0');
}

static void interrupt_http_locked(void)
{
    /* 唤醒阻塞读取。HTTP 和 TLS 对象只由网络任务销毁。 */
    if (s_socket >= 0) shutdown(s_socket, SHUT_RDWR);
}

static void set_mode(home_hub_cloud_mode_t mode, const char *device_id)
{
    if (s_snapshot == NULL) return;
    char id[VIBE_DEVICE_ID_CAPACITY];
    vibe_light_copy_utf8(id, sizeof(id), device_id);
    if (mode == CLOUD_MODE_VIBE_DEVICE && id[0] == '\0') return;

    home_hub_cloud_conn_state_t connection = wifi_connected() ? CLOUD_CONN_CONNECTING : CLOUD_CONN_NO_WIFI;
    const char *error = "";
    if (!configured(mode)) {
        connection = CLOUD_CONN_UNCONFIGURED;
    } else if (s_worker == NULL) {
        connection = CLOUD_CONN_ERROR;
        error = "Cloud task unavailable";
    }

    xSemaphoreTake(s_mutex, portMAX_DELAY);
    bool changed = s_snapshot->mode != mode || strcmp(s_snapshot->device_id, id) != 0;
    if (changed) {
        if (s_snapshot->mode == CLOUD_MODE_USAGE && ai_usage_refresh_active(&s_refresh) &&
            s_refresh.request_id[0] == '\0') {
            s_refresh_pending = false;
            ai_usage_refresh_finish(&s_refresh, AI_REFRESH_FAILED, now_ms());
        }
        s_snapshot->mode = mode;
        vibe_light_copy_utf8(s_snapshot->device_id, sizeof(s_snapshot->device_id), id);
        if (mode == CLOUD_MODE_VIBE_DEVICE && strcmp(s_snapshot->detail.device.device_id, id) != 0) {
            s_snapshot->has_detail = false;
        }
        s_snapshot->connection = connection;
        vibe_light_copy_utf8(s_snapshot->error, sizeof(s_snapshot->error), error);
        ++s_snapshot->generation;
        ++s_revision;
        interrupt_http_locked();
    }
    xSemaphoreGive(s_mutex);
    if (changed && s_worker != NULL) xTaskNotifyGive(s_worker);
}

void home_hub_cloud_set_mode_idle(void)
{
    set_mode(CLOUD_MODE_IDLE, NULL);
}

void home_hub_cloud_wait_idle(void)
{
    if (s_http_events != NULL) {
        xEventGroupWaitBits(s_http_events, CLOUD_HTTP_IDLE, pdFALSE, pdTRUE, portMAX_DELAY);
    }
}

void home_hub_cloud_watch_usage(void)
{
    set_mode(CLOUD_MODE_USAGE, NULL);
}

void home_hub_cloud_watch_devices(void)
{
    set_mode(CLOUD_MODE_VIBE_DEVICES, NULL);
}

void home_hub_cloud_watch_device(const char *device_id)
{
    set_mode(CLOUD_MODE_VIBE_DEVICE, device_id);
}

static home_hub_cloud_conn_state_t unavailable_connection(void)
{
    return configured(CLOUD_MODE_USAGE) ? CLOUD_CONN_ERROR : CLOUD_CONN_UNCONFIGURED;
}

home_hub_cloud_conn_state_t home_hub_cloud_connection(void)
{
    if (s_snapshot == NULL) return unavailable_connection();
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    home_hub_cloud_conn_state_t connection = s_snapshot->connection;
    xSemaphoreGive(s_mutex);
    return connection;
}

void home_hub_cloud_get_state(home_hub_cloud_snapshot_t *out)
{
    if (out == NULL) return;
    if (s_snapshot == NULL) {
        memset(out, 0, sizeof(*out));
        out->connection = configured(CLOUD_MODE_VIBE_DEVICES) ? CLOUD_CONN_ERROR : CLOUD_CONN_UNCONFIGURED;
        vibe_light_copy_utf8(out->error, sizeof(out->error), "Cloud snapshot unavailable");
        return;
    }
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    memcpy(out, s_snapshot, sizeof(*out));
    xSemaphoreGive(s_mutex);
}

void home_hub_cloud_request_usage_refresh(const char *provider_id, const char *account_id)
{
    if (s_mutex == NULL) return;
    bool connected = wifi_connected();
    bool queued = false;
    uint64_t now = now_ms();
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    ai_usage_refresh_tick(&s_refresh, now);
    if (!ai_usage_refresh_active(&s_refresh)) {
        ai_usage_refresh_begin(&s_refresh, provider_id, account_id, now);
        if (!configured(CLOUD_MODE_USAGE)) {
            ai_usage_refresh_finish(&s_refresh, AI_REFRESH_UNCONFIGURED, now);
        } else if (!connected) {
            ai_usage_refresh_finish(&s_refresh, AI_REFRESH_OFFLINE, now);
        } else if (s_worker == NULL || s_snapshot->mode != CLOUD_MODE_USAGE ||
                   ((provider_id != NULL || account_id != NULL) &&
                    (provider_id == NULL || account_id == NULL ||
                     provider_id[0] == '\0' || account_id[0] == '\0' ||
                     strlen(provider_id) >= sizeof(s_refresh.target.provider_id) ||
                     strlen(account_id) >= sizeof(s_refresh.target.account_id)))) {
            ai_usage_refresh_finish(&s_refresh, AI_REFRESH_FAILED, now);
        } else {
            s_refresh_pending = true;
            queued = true;
            interrupt_http_locked();
        }
    }
    xSemaphoreGive(s_mutex);
    if (queued) xTaskNotifyGive(s_worker);
}

void home_hub_cloud_get_refresh_state(ai_usage_refresh_state_t *out)
{
    if (s_mutex == NULL) {
        *out = (ai_usage_refresh_state_t){0};
        return;
    }
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    ai_usage_refresh_tick(&s_refresh, now_ms());
    *out = s_refresh;
    xSemaphoreGive(s_mutex);
}

static watch_request_t current_request(void)
{
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    watch_request_t request = {.mode = s_snapshot->mode, .revision = s_revision};
    memcpy(request.device_id, s_snapshot->device_id, sizeof(request.device_id));
    xSemaphoreGive(s_mutex);
    return request;
}

static bool operation_current_locked(const watch_request_t *request, bool stream)
{
    return request->revision == s_revision && (!stream || !s_refresh_pending);
}

static bool operation_current(const watch_request_t *request, bool stream)
{
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    bool current = operation_current_locked(request, stream);
    xSemaphoreGive(s_mutex);
    return current;
}

static void publish_connection(const watch_request_t *request, home_hub_cloud_conn_state_t connection,
                               const char *error)
{
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    if (operation_current_locked(request, true) &&
        (s_snapshot->connection != connection || strcmp(s_snapshot->error, error) != 0)) {
        s_snapshot->connection = connection;
        vibe_light_copy_utf8(s_snapshot->error, sizeof(s_snapshot->error), error);
        ++s_snapshot->generation;
    }
    xSemaphoreGive(s_mutex);
}

static void publish_usage(const watch_request_t *request, const char *event, const char *data, size_t length)
{
    if (strcmp(event, "usage_snapshot") == 0 && length != 0 && operation_current(request, true)) {
        uint32_t crc = ai_usage_snapshot_crc32((const uint8_t *)data, length);
        ai_usage_store_status_t status = ai_usage_store_commit((const uint8_t *)data, length,
                                                               crc, AI_USAGE_SCHEMA_VERSION);
        if (status == AI_USAGE_STORE_COMMITTED || status == AI_USAGE_STORE_ALREADY_COMMITTED) {
            publish_connection(request, CLOUD_CONN_LIVE, "");
        } else {
            ESP_LOGW(TAG, "Usage snapshot rejected: %u", (unsigned)status);
            publish_connection(request, CLOUD_CONN_ERROR, "Usage snapshot unavailable");
        }
    } else if (strcmp(event, "refresh_phase") == 0 && length <= CLOUD_REFRESH_RESPONSE_BYTES) {
        char id[AI_USAGE_REFRESH_ID_CAPACITY];
        ai_usage_refresh_phase_t phase;
        if (home_hub_cloud_decode_refresh(data, length, id, &phase)) {
            xSemaphoreTake(s_mutex, portMAX_DELAY);
            if (operation_current_locked(request, true)) {
                ai_usage_refresh_receive(&s_refresh, id, phase, now_ms());
            }
            xSemaphoreGive(s_mutex);
        }
    }
}

static void publish_vibe(const watch_request_t *request, vibe_event_t *vibe, const char *data)
{
    bool list = request->mode == CLOUD_MODE_VIBE_DEVICES;
    bool valid = list ? vibe_light_parse_device_list(data, &vibe->devices)
        : vibe_light_parse_device_detail(data, &vibe->detail) &&
          strcmp(request->device_id, vibe->detail.device.device_id) == 0;
    if (!valid) return;

    xSemaphoreTake(s_mutex, portMAX_DELAY);
    if (operation_current_locked(request, true)) {
        if (list) {
            if (!s_snapshot->has_devices || memcmp(&s_snapshot->devices, &vibe->devices, sizeof(vibe->devices)) != 0) {
                s_snapshot->devices = vibe->devices;
                s_snapshot->has_devices = true;
                ++s_snapshot->generation;
            }
        } else if (!s_snapshot->has_detail || memcmp(&s_snapshot->detail, &vibe->detail, sizeof(vibe->detail)) != 0) {
            s_snapshot->detail = vibe->detail;
            s_snapshot->has_detail = true;
            ++s_snapshot->generation;
        }
    }
    xSemaphoreGive(s_mutex);
}

static void publish_event(void *context, const char *event, const char *data, size_t length)
{
    const stream_context_t *stream = context;
    if (stream->watch->mode == CLOUD_MODE_USAGE) {
        publish_usage(stream->watch, event, data, length);
    } else if (*event == '\0' || strcmp(event, "snapshot") == 0 || strcmp(event, "message") == 0) {
        publish_vibe(stream->watch, stream->vibe, data);
    }
}

static bool request_url(const watch_request_t *request, bool stream, char url[CLOUD_URL_CAPACITY])
{
    const char *base = HOME_HUB_CLOUD_BASE_URL;
    size_t scheme_length = strncmp(base, "https://", 8) == 0 ? 8 : 7;
    size_t length = strcspn(base, "?# \r\n\t");
    if ((scheme_length == 7 && strncmp(base, "http://", 7) != 0) || base[length] != '\0') {
        return false;
    }
    while (length > scheme_length && base[length - 1] == '/') --length;
    if (length <= scheme_length || base[scheme_length] == '/') return false;

    const char *path = !stream ? CLOUD_REFRESH_PATH
        : request->mode == CLOUD_MODE_USAGE ? CLOUD_USAGE_PATH : CLOUD_DEVICES_PATH;
    size_t path_length = strlen(path);
    memcpy(url, base, length);
    memcpy(url + length, path, path_length);
    char *end = url + length + path_length;
    if (stream && request->mode == CLOUD_MODE_VIBE_DEVICE) {
        *end++ = '/';
        const char hex[] = "0123456789ABCDEF";
        const unsigned char *id = (const unsigned char *)request->device_id;
        bool dot_segment = strcmp(request->device_id, ".") == 0 || strcmp(request->device_id, "..") == 0;
        for (; *id != '\0'; ++id) {
            if ((*id >= 'a' && *id <= 'z') || (*id >= 'A' && *id <= 'Z') ||
                (*id >= '0' && *id <= '9') || *id == '_' || *id == '-' || *id == '~' ||
                (*id == '.' && !dot_segment)) {
                *end++ = (char)*id;
            } else {
                *end++ = '%';
                *end++ = hex[*id >> 4];
                *end++ = hex[*id & 0x0F];
            }
        }
    }
    *end = '\0';
    return true;
}

static esp_err_t http_event(esp_http_client_event_t *event)
{
    if (event->event_id == HTTP_EVENT_ON_HEADER && event->header_key != NULL && event->header_value != NULL &&
        strcasecmp(event->header_key, "Content-Type") == 0) {
        static const char type[] = "text/event-stream";
        cloud_http_t *client = event->user_data;
        const char *value = event->header_value;
        client->sse_content_type = strncasecmp(value, type, sizeof(type) - 1) == 0 &&
            (value[sizeof(type) - 1] == '\0' || value[sizeof(type) - 1] == ';' || value[sizeof(type) - 1] == ' ');
    }
    return ESP_OK;
}

static bool expose_socket(const watch_request_t *request, bool stream, int socket_fd)
{
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    bool current = operation_current_locked(request, stream);
    if (current) s_socket = socket_fd;
    xSemaphoreGive(s_mutex);
    return current;
}

static int64_t http_open(cloud_http_t *client, const watch_request_t *request, const char *body,
                         char error[CLOUD_ERROR_CAPACITY])
{
    bool stream = body == NULL;
    char url[CLOUD_URL_CAPACITY];
    if (!request_url(request, stream, url)) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Invalid HOME_HUB_CLOUD_BASE_URL");
        return -1;
    }
    if (!operation_current(request, stream) || !wifi_connected()) return -1;

    bool tls = strncmp(url, "https://", 8) == 0;
    client->transport = tls ? esp_transport_ssl_init() : esp_transport_tcp_init();
    if (client->transport == NULL) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud memory unavailable");
        return -1;
    }
    esp_transport_set_default_port(client->transport, tls ? 443 : 80);
    if (tls) esp_transport_ssl_crt_bundle_attach(client->transport, esp_crt_bundle_attach);

    /* 自定义传输用于取得 socket，分块解码和证书验证由 ESP-IDF 负责。 */
    const esp_http_client_config_t config = {
        .url = url,
        .method = stream ? HTTP_METHOD_GET : HTTP_METHOD_POST,
        .disable_auto_redirect = true,
        .timeout_ms = CLOUD_HTTP_TIMEOUT_MS,
        .buffer_size = 5120,
        .buffer_size_tx = 5120,
        .event_handler = http_event,
        .user_data = client,
        .transport = client->transport,
    };
    client->http = esp_http_client_init(&config);
    if (client->http == NULL ||
        esp_http_client_set_header(client->http, "Accept", stream ? "text/event-stream" : "application/json") != ESP_OK ||
        (stream && esp_http_client_set_header(client->http, "Cache-Control", "no-cache") != ESP_OK) ||
        (!stream && esp_http_client_set_header(client->http, "Content-Type", "application/json") != ESP_OK) ||
        (HOME_HUB_CLOUD_TOKEN[0] != '\0' &&
         esp_http_client_set_header(client->http, "Authorization", "Bearer " HOME_HUB_CLOUD_TOKEN) != ESP_OK)) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud request unavailable");
        return -1;
    }

    if (!operation_current(request, stream)) return -1;
    int body_length = stream ? 0 : (int)strlen(body);
    esp_err_t result = esp_http_client_open(client->http, body_length);
    if (result != ESP_OK) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud connect: %s", esp_err_to_name(result));
        return -1;
    }
    if (!expose_socket(request, stream, esp_transport_get_socket(client->transport))) return -1;
    if (!stream && esp_http_client_write(client->http, body, body_length) != body_length) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud request write failed");
        return -1;
    }

    int64_t headers = esp_http_client_fetch_headers(client->http);
    if (headers < 0) snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud response unavailable");
    return headers;
}

static void http_cleanup(cloud_http_t *client)
{
    /* 关闭前清除 socket，避免 UI 操作已被其他任务复用的描述符。 */
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    s_socket = -1;
    xSemaphoreGive(s_mutex);
    if (client->http != NULL) esp_http_client_cleanup(client->http);
    if (client->transport != NULL) esp_transport_destroy(client->transport);
}

static const char *read_stream(const watch_request_t *request, esp_http_client_handle_t http,
                               cloud_sse_parser_t *parser, stream_context_t *context)
{
    char bytes[1024];
    int64_t last_data = esp_timer_get_time();
    esp_http_client_set_timeout_ms(http, CLOUD_READ_TIMEOUT_MS);
    publish_connection(request, CLOUD_CONN_LIVE, "");
    while (operation_current(request, true) && wifi_connected()) {
        int count = esp_http_client_read(http, bytes, sizeof(bytes));
        int64_t now = esp_timer_get_time();
        if (count > 0) {
            /* 心跳续期，完整事件才可发布。 */
            last_data = now;
            home_hub_cloud_sse_consume(parser, bytes, (size_t)count, publish_event, context);
        } else if (count != -ESP_ERR_HTTP_EAGAIN) {
            return "Cloud disconnected";
        }
        if (now - last_data >= CLOUD_SILENCE_US) return "Cloud stream timed out";
    }
    return "";
}

static home_hub_cloud_conn_state_t run_stream(const watch_request_t *request,
                                              char error[CLOUD_ERROR_CAPACITY], int64_t *live_since)
{
    bool usage = request->mode == CLOUD_MODE_USAGE;
    size_t capacity = (usage ? AI_USAGE_MAX_SNAPSHOT_BYTES : CLOUD_VIBE_FRAME_BYTES) + 1;
    cloud_sse_parser_t parser = {.data = cloud_alloc(capacity), .capacity = capacity};
    stream_context_t context = {.watch = request, .vibe = usage ? NULL : cloud_alloc(sizeof(vibe_event_t))};
    cloud_http_t client = {0};
    home_hub_cloud_conn_state_t next = CLOUD_CONN_RECONNECTING;
    if (parser.data == NULL || (!usage && context.vibe == NULL)) {
        snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud memory unavailable");
        next = CLOUD_CONN_ERROR;
    } else if (http_open(&client, request, NULL, error) >= 0) {
        int status = esp_http_client_get_status_code(client.http);
        if (status != 200) {
            snprintf(error, CLOUD_ERROR_CAPACITY, "Cloud HTTP %d", status);
            next = CLOUD_CONN_ERROR;
        } else if (!client.sse_content_type) {
            snprintf(error, CLOUD_ERROR_CAPACITY, "Expected an SSE response");
            next = CLOUD_CONN_ERROR;
        } else {
            *live_since = esp_timer_get_time();
            snprintf(error, CLOUD_ERROR_CAPACITY, "%s", read_stream(request, client.http, &parser, &context));
        }
    }
    http_cleanup(&client);
    free(context.vibe);
    free(parser.data);
    return next;
}

static bool refresh_body(const ai_usage_selection_t *target, char *body, size_t capacity)
{
    if (target->provider_id[0] == '\0') {
        memcpy(body, "{}", sizeof("{}"));
        return true;
    }
    cJSON *json = cJSON_CreateObject();
    bool encoded = json != NULL &&
        cJSON_AddStringToObject(json, "providerId", target->provider_id) != NULL &&
        cJSON_AddStringToObject(json, "accountId", target->account_id) != NULL &&
        cJSON_PrintPreallocated(json, body, (int)capacity, false);
    cJSON_Delete(json);
    return encoded;
}

static bool read_refresh_id(const watch_request_t *request, esp_http_client_handle_t http,
                            char request_id[AI_USAGE_REFRESH_ID_CAPACITY])
{
    char json[CLOUD_REFRESH_RESPONSE_BYTES + 1];
    size_t length = 0;
    int64_t deadline = esp_timer_get_time() + CLOUD_POST_BODY_TIMEOUT_US;
    esp_http_client_set_timeout_ms(http, CLOUD_READ_TIMEOUT_MS);
    while (length < sizeof(json) && esp_timer_get_time() < deadline &&
           operation_current(request, false) && wifi_connected()) {
        int count = esp_http_client_read(http, json + length, (int)(sizeof(json) - length));
        if (count > 0) {
            length += (size_t)count;
        } else if (count != -ESP_ERR_HTTP_EAGAIN) {
            return count == 0 && esp_http_client_is_complete_data_received(http) &&
                home_hub_cloud_decode_refresh(json, length, request_id, NULL);
        }
    }
    return false;
}

static void run_refresh(const watch_request_t *request, const ai_usage_selection_t *target)
{
    char body[512];
    char id[AI_USAGE_REFRESH_ID_CAPACITY] = "";
    char error[CLOUD_ERROR_CAPACITY] = "";
    cloud_http_t client = {0};
    ai_usage_refresh_phase_t phase = AI_REFRESH_FAILED;
    if (refresh_body(target, body, sizeof(body))) {
        int64_t headers = http_open(&client, request, body, error);
        if (headers >= 0) {
            int status = esp_http_client_get_status_code(client.http);
            if (status >= 200 && status < 300 && headers <= CLOUD_REFRESH_RESPONSE_BYTES &&
                read_refresh_id(request, client.http, id)) {
                phase = AI_REFRESH_WAITING;
            } else if (status == 401 || status == 403) {
                phase = AI_REFRESH_AUTH_REQUIRED;
            } else {
                snprintf(error, sizeof(error), "Refresh HTTP %d or invalid response", status);
            }
        }
    }
    http_cleanup(&client);

    bool connected = wifi_connected();
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    if (operation_current_locked(request, false)) {
        uint64_t now = now_ms();
        if (phase == AI_REFRESH_WAITING && !ai_usage_refresh_bind(&s_refresh, id, now)) {
            phase = AI_REFRESH_FAILED;
        }
        if (phase != AI_REFRESH_WAITING) {
            ai_usage_refresh_finish(&s_refresh, connected ? phase : AI_REFRESH_OFFLINE, now);
        }
    }
    xSemaphoreGive(s_mutex);
    if (error[0] != '\0') ESP_LOGW(TAG, "%s", error);
}

static cloud_operation_t begin_operation(const watch_request_t *request, bool connected,
                                         ai_usage_selection_t *target)
{
    cloud_operation_t operation = CLOUD_OP_NONE;
    xSemaphoreTake(s_mutex, portMAX_DELAY);
    if (operation_current_locked(request, false)) {
        if (s_refresh_pending) {
            s_refresh_pending = false;
            if (connected) {
                *target = s_refresh.target;
                operation = CLOUD_OP_REFRESH;
            } else {
                ai_usage_refresh_finish(&s_refresh, AI_REFRESH_OFFLINE, now_ms());
            }
        } else if (connected) {
            operation = CLOUD_OP_STREAM;
        }
        if (operation != CLOUD_OP_NONE) xEventGroupClearBits(s_http_events, CLOUD_HTTP_IDLE);
    }
    xSemaphoreGive(s_mutex);
    return operation;
}

static void worker_task(void *argument)
{
    (void)argument;
    uint32_t previous_revision = 0;
    unsigned retry_seconds = 1;
    for (;;) {
        ulTaskNotifyTake(pdTRUE, 0);
        watch_request_t request = current_request();
        if (request.revision != previous_revision) {
            previous_revision = request.revision;
            retry_seconds = 1;
        }
        if (request.mode == CLOUD_MODE_IDLE || !configured(request.mode)) {
            ulTaskNotifyTake(pdTRUE, portMAX_DELAY);
            continue;
        }

        bool connected = wifi_connected();
        ai_usage_selection_t target;
        cloud_operation_t operation = begin_operation(&request, connected, &target);
        if (operation == CLOUD_OP_NONE) {
            if (operation_current(&request, true)) {
                publish_connection(&request, CLOUD_CONN_NO_WIFI, "");
                retry_seconds = 1;
                ulTaskNotifyTake(pdTRUE, pdMS_TO_TICKS(1000));
            }
            continue;
        }
        if (operation == CLOUD_OP_REFRESH) {
            /* 上一轮的 SSE 已清理，POST 完整释放后下一轮才会重连。 */
            run_refresh(&request, &target);
            xEventGroupSetBits(s_http_events, CLOUD_HTTP_IDLE);
            retry_seconds = 1;
            continue;
        }

        if (retry_seconds == 1) publish_connection(&request, CLOUD_CONN_CONNECTING, "");
        char error[CLOUD_ERROR_CAPACITY] = "";
        int64_t live_since = 0;
        home_hub_cloud_conn_state_t next = run_stream(&request, error, &live_since);
        xEventGroupSetBits(s_http_events, CLOUD_HTTP_IDLE);
        if (!operation_current(&request, true) || !wifi_connected()) continue;

        if (live_since != 0 && esp_timer_get_time() - live_since >= CLOUD_MAX_RETRY_SECONDS * INT64_C(1000000)) {
            retry_seconds = 1;
        }
        publish_connection(&request, next, error);
        for (unsigned waited = 0; waited < retry_seconds && wifi_connected(); ++waited) {
            if (ulTaskNotifyTake(pdTRUE, pdMS_TO_TICKS(1000)) != 0) break;
        }
        retry_seconds = retry_seconds < 8 ? 2 * retry_seconds : CLOUD_MAX_RETRY_SECONDS;
    }
}

void home_hub_cloud_init(void)
{
    if (s_mutex != NULL) return;
    s_mutex = xSemaphoreCreateMutexStatic(&s_mutex_storage);
    s_http_events = xEventGroupCreateStatic(&s_http_events_storage);
    xEventGroupSetBits(s_http_events, CLOUD_HTTP_IDLE);
    s_snapshot = cloud_alloc(sizeof(*s_snapshot));
    if (s_snapshot == NULL) return;
    memset(s_snapshot, 0, sizeof(*s_snapshot));
    if (!configured(CLOUD_MODE_VIBE_DEVICES)) return;

    /* 网络任务写入 SPIFFS 和 NVS，栈留在内部 RAM，SSE 帧和 TLS 分配走 PSRAM。 */
    if (xTaskCreatePinnedToCore(worker_task, "home_hub_cloud", 8192, NULL, 4, &s_worker, 0) != pdPASS) {
        s_snapshot->connection = CLOUD_CONN_ERROR;
        snprintf(s_snapshot->error, sizeof(s_snapshot->error), "Cloud task unavailable");
    }
}
