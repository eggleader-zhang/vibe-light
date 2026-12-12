#include "sim_platform.h"

#include "ai_usage_presentation.h"
#include "ai_usage_snapshot.h"
#include "ai_usage_store.h"
#include "power_manager.h"
#include "screen_manager.h"
#include "home_hub_cloud.h"
#include "wireless_manager.h"
#include <inttypes.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>
#include <time.h>

static lv_indev_t *s_pointer;
static ai_usage_document_t *s_document;
static ai_usage_store_metadata_t s_metadata;
static ai_usage_refresh_state_t s_refresh;
static ai_usage_clock_t s_clock;
static char s_scenario[24] = "mixed";
static char s_outcome[24] = "success";
static const char *const s_scenarios[] = {"mixed", "limited", "auth", "stale", "stress", "empty"};
static uint32_t s_sequence = 200, s_request_id;
static unsigned s_refresh_stage;
static screen_manager_state_t s_screen_state = SCREEN_MANAGER_ACTIVE;
static uint8_t s_brightness = 80;
static uint32_t s_timeout = 300;
static bool s_auto_rotate;
static uint64_t s_key_until[3];
static const int s_pins[] = { 0, 16, 18 };
static wm_wifi_status_t s_wifi = {
    .enabled = true, .connected = true, .ssid = "Home Wi-Fi", .ip = "192.0.2.20", .generation = 1
};
static bool s_cloud_online = true;
static bool s_wifi_was_connected;

/* 合成快照共用设备摘要与基准时间，便于核对列表与详情状态。 */
#define SIM_VIBE_TIME "\"server_time\":1700000000"
#define SIM_VIBE_STUDIO "{\"device_id\":\"studio\",\"device_name\":\"MacBook Pro · 工作室\",\"online\":true," \
    "\"state\":\"waiting_input\",\"waiting_count\":1,\"running_count\":2,\"idle_count\":1,\"updated_at\":1699999997}"
#define SIM_VIBE_BUILD "{\"device_id\":\"build\",\"device_name\":\"Mac mini · 构建机\",\"online\":true," \
    "\"state\":\"running\",\"running_count\":1,\"updated_at\":1699999983}"
#define SIM_VIBE_DESK "{\"device_id\":\"desk\",\"device_name\":\"书房开发机\",\"online\":true," \
    "\"state\":\"idle\",\"updated_at\":1699999880}"
#define SIM_VIBE_LAPTOP "{\"device_id\":\"laptop\",\"device_name\":\"旅行笔记本\",\"online\":false," \
    "\"state\":\"offline\",\"updated_at\":1699992800}"

static const char s_vibe_list_json[] = "{" SIM_VIBE_TIME ",\"devices\":[" SIM_VIBE_LAPTOP "," SIM_VIBE_BUILD
                                      "," SIM_VIBE_DESK "," SIM_VIBE_STUDIO "]}";

static const struct {
    const char *device_id;
    const char *json;
} s_vibe_details[] = {
    {"studio", "{" SIM_VIBE_TIME ",\"device\":" SIM_VIBE_STUDIO ",\"agents\":["
        "{\"session_id\":\"studio-layout\",\"harness\":\"antigravity\",\"project\":\"智能家居控制面板\","
        "\"title\":\"设备列表布局与色彩检查\",\"detail\":\"正在绘制桌面预览\",\"state\":\"running\",\"updated_at\":1699999980},"
        "{\"session_id\":\"studio-fonts\",\"harness\":\"codex\",\"project\":\"智能家居控制面板\","
        "\"title\":\"红绿灯调研与中文字体适配\",\"detail\":\"等待确认：生成 20px 字库？\",\"state\":\"waiting_input\",\"updated_at\":1699999997},"
        "{\"session_id\":\"studio-power\",\"harness\":\"codex\",\"project\":\"固件工具箱\","
        "\"title\":\"电源管理回归测试\",\"detail\":\"检查锁屏与唤醒\",\"state\":\"running\",\"updated_at\":1699999990},"
        "{\"session_id\":\"studio-notes\",\"harness\":\"antigravity\",\"project\":\"设计记录\","
        "\"title\":\"整理测试结果\",\"detail\":\"等待新任务\",\"state\":\"idle\",\"updated_at\":1699999770}]}"},
    {"build", "{" SIM_VIBE_TIME ",\"device\":" SIM_VIBE_BUILD ",\"agents\":["
        "{\"session_id\":\"build-tests\",\"harness\":\"antigravity\",\"project\":\"固件构建\","
        "\"title\":\"编译与自动化测试\",\"detail\":\"正在运行测试\",\"state\":\"running\",\"updated_at\":1699999983}]}"},
    {"desk", "{" SIM_VIBE_TIME ",\"device\":" SIM_VIBE_DESK ",\"agents\":[]}"},
    {"laptop", "{" SIM_VIBE_TIME ",\"device\":" SIM_VIBE_LAPTOP ",\"agents\":null}"},
};

static home_hub_cloud_snapshot_t s_cloud;

void home_hub_cloud_init(void)
{
    s_cloud = (home_hub_cloud_snapshot_t){.connection = CLOUD_CONN_CONNECTING};
}

static void sim_cloud_sync(void)
{
    if (s_cloud.mode == CLOUD_MODE_IDLE) {
        return;
    }
    home_hub_cloud_conn_state_t connection = CLOUD_CONN_NO_WIFI;
    if (s_wifi.connected && !s_cloud_online) {
        connection = CLOUD_CONN_RECONNECTING;
    } else if (s_wifi.connected) {
        if (s_cloud.connection == CLOUD_CONN_LIVE || s_cloud.connection == CLOUD_CONN_ERROR) {
            return;
        }
        bool found = s_cloud.mode == CLOUD_MODE_USAGE;
        if (s_cloud.mode == CLOUD_MODE_VIBE_DEVICES) {
            found = vibe_light_parse_device_list(s_vibe_list_json, &s_cloud.devices);
            s_cloud.has_devices = found;
        } else if (s_cloud.mode == CLOUD_MODE_VIBE_DEVICE) {
            for (size_t i = 0; i < sizeof(s_vibe_details) / sizeof(s_vibe_details[0]); ++i) {
                if (strcmp(s_cloud.device_id, s_vibe_details[i].device_id) == 0) {
                    found = vibe_light_parse_device_detail(s_vibe_details[i].json, &s_cloud.detail);
                    break;
                }
            }
            s_cloud.has_detail = found;
        }
        connection = found ? CLOUD_CONN_LIVE : CLOUD_CONN_ERROR;
    }
    if (s_cloud.connection != connection) {
        s_cloud.connection = connection;
        snprintf(s_cloud.error, sizeof(s_cloud.error), "%s", connection == CLOUD_CONN_ERROR ? "Cloud snapshot unavailable" : "");
        ++s_cloud.generation;
    }
}

static void sim_cloud_watch(home_hub_cloud_mode_t mode, const char *device_id)
{
    char id[VIBE_DEVICE_ID_CAPACITY];
    vibe_light_copy_utf8(id, sizeof(id), device_id);
    if (mode == CLOUD_MODE_VIBE_DEVICE && id[0] == '\0') {
        return;
    }
    if (s_cloud.mode != mode || strcmp(s_cloud.device_id, id) != 0) {
        s_cloud.mode = mode;
        vibe_light_copy_utf8(s_cloud.device_id, sizeof(s_cloud.device_id), id);
        if (mode == CLOUD_MODE_VIBE_DEVICE && strcmp(s_cloud.detail.device.device_id, id) != 0) {
            s_cloud.has_detail = false;
        }
        s_cloud.connection = CLOUD_CONN_CONNECTING;
        s_cloud.error[0] = '\0';
        ++s_cloud.generation;
    }
    sim_cloud_sync();
}

void home_hub_cloud_set_mode_idle(void)
{
    sim_cloud_watch(CLOUD_MODE_IDLE, NULL);
}

void home_hub_cloud_wait_idle(void)
{
}

void home_hub_cloud_watch_usage(void)
{
    sim_cloud_watch(CLOUD_MODE_USAGE, NULL);
}

void home_hub_cloud_watch_devices(void)
{
    sim_cloud_watch(CLOUD_MODE_VIBE_DEVICES, NULL);
}

void home_hub_cloud_watch_device(const char *device_id)
{
    sim_cloud_watch(CLOUD_MODE_VIBE_DEVICE, device_id);
}

home_hub_cloud_conn_state_t home_hub_cloud_connection(void)
{
    sim_cloud_sync();
    return s_cloud.connection;
}

void home_hub_cloud_get_state(home_hub_cloud_snapshot_t *out)
{
    if (out != NULL) {
        sim_cloud_sync();
        *out = s_cloud;
    }
}

int64_t esp_timer_get_time(void)
{
    struct timespec t;
    clock_gettime(CLOCK_MONOTONIC, &t);
    return (int64_t)t.tv_sec * 1000000 + t.tv_nsec / 1000;
}
static uint64_t milliseconds(void)
{
    return (uint64_t)esp_timer_get_time() / 1000;
}
void sim_log(const char *tag, const char *format, ...)
{
    va_list args;
    va_start(args, format);
    fprintf(stderr, "[%s] ", tag);
    vfprintf(stderr, format, args);
    fputc('\n', stderr);
    va_end(args);
}
const char *esp_err_to_name(esp_err_t error)
{
    return error == ESP_OK ? "OK" : "Preview error";
}
int gpio_get_level(gpio_num_t pin)
{
    for (unsigned i = 0; i < 3; i++)
        if (pin == s_pins[i])
            return (milliseconds() < s_key_until[i]) == (i == 1);
    return 0;
}
esp_err_t gpio_config(const gpio_config_t *config)
{
    return ESP_OK;
}
esp_err_t gpio_pullup_en(gpio_num_t gpio)
{
    return ESP_OK;
}
size_t heap_caps_get_total_size(unsigned caps)
{
    return 8 * 1024 * 1024;
}
void esp_chip_info(esp_chip_info_t *info)
{
    *info = (esp_chip_info_t) { .revision = 2, .cores = 2 };
}
esp_err_t esp_flash_get_size(void *chip, uint32_t *size)
{
    *size = 16 * 1024 * 1024;
    return ESP_OK;
}
const esp_app_desc_t *esp_app_get_description(void)
{
    static const esp_app_desc_t app = { .project_name = "Home Hub UI Preview" };
    return &app;
}
const char *esp_get_idf_version(void)
{
    return "5.5.2 / desktop preview";
}
esp_err_t esp_read_mac(uint8_t address[6], int type)
{
    memset(address, 0, 6);
    address[0] = 2;
    address[5] = (uint8_t)(type + 1);
    return ESP_OK;
}
lv_indev_t *bsp_display_get_input_dev(void)
{
    return s_pointer;
}
void sim_platform_init(lv_indev_t *pointer)
{
    s_pointer = pointer;
    home_hub_cloud_init();
}

esp_err_t power_manager_init(void)
{
    return ESP_OK;
}
esp_err_t power_manager_refresh(void)
{
    return ESP_OK;
}
void power_manager_get_status(power_status_t *status)
{
    *status = (power_status_t) { .available = true,
        .battery_present = true,
        .usb_present = true,
        .charging = true,
        .percent = 78,
        .voltage_mv = 4010,
        .generation = 1 };
}
esp_err_t screen_manager_init(void)
{
    return ESP_OK;
}
uint8_t screen_manager_get_brightness(void)
{
    return s_brightness;
}
esp_err_t screen_manager_preview_brightness(uint8_t brightness)
{
    s_brightness = brightness;
    return ESP_OK;
}
esp_err_t screen_manager_set_brightness(uint8_t brightness)
{
    return screen_manager_preview_brightness(brightness);
}
uint32_t screen_manager_get_timeout_seconds(void)
{
    return s_timeout;
}
esp_err_t screen_manager_set_timeout_seconds(uint32_t seconds)
{
    s_timeout = seconds;
    return ESP_OK;
}
bool screen_manager_get_auto_rotate(void)
{
    return s_auto_rotate;
}
bool screen_manager_rotation_available(void)
{
    return true;
}
esp_err_t screen_manager_set_auto_rotate(bool enabled)
{
    s_auto_rotate = enabled;
    return ESP_OK;
}
screen_manager_state_t screen_manager_get_state(void)
{
    return s_screen_state;
}
void screen_manager_note_activity(void)
{
}
/* 模拟器保持亮屏，便于持续检查界面。 */
bool screen_manager_active_timeout_due(void)
{
    return false;
}
bool screen_manager_locked_timeout_due(void)
{
    return false;
}
esp_err_t screen_manager_lock(void)
{
    home_hub_cloud_set_mode_idle();
    home_hub_cloud_wait_idle();
    if (s_screen_state == SCREEN_MANAGER_ACTIVE) wireless_manager_suspend();
    s_screen_state = SCREEN_MANAGER_OFF;
    return ESP_OK;
}
esp_err_t screen_manager_wake(void)
{
    wireless_manager_resume();
    s_screen_state = SCREEN_MANAGER_LOCKED;
    return ESP_OK;
}
void screen_manager_unlock(void)
{
    wireless_manager_resume();
    s_screen_state = SCREEN_MANAGER_ACTIVE;
}

esp_err_t wireless_manager_init(void)
{
    return ESP_OK;
}
void wireless_wifi_get_status(wm_wifi_status_t *status)
{
    *status = s_wifi;
}
size_t wireless_wifi_get_networks(wm_wifi_network_t *networks, size_t capacity)
{
    static const wm_wifi_network_t rows[]
        = { { .ssid = "Home Wi-Fi", .rssi = -42, .channel = 6, .secured = true },
              { .ssid = "Guest Wi-Fi", .rssi = -63, .channel = 11, .secured = false } };
    size_t count = capacity < 2 ? capacity : 2;
    memcpy(networks, rows, count * sizeof(*rows));
    return count;
}
esp_err_t wireless_wifi_set_enabled(bool enabled)
{
    s_wifi.enabled = enabled;
    s_wifi.connected = enabled;
    s_wifi.generation++;
    return ESP_OK;
}
esp_err_t wireless_wifi_scan(void)
{
    s_wifi.generation++;
    return ESP_OK;
}
esp_err_t wireless_wifi_connect(const char *ssid, const char *password)
{
    snprintf(s_wifi.ssid, sizeof(s_wifi.ssid), "%s", ssid);
    s_wifi.connected = s_wifi.enabled = true;
    s_wifi.generation++;
    return ESP_OK;
}
esp_err_t wireless_wifi_disconnect(void)
{
    s_wifi.connected = false;
    s_wifi.generation++;
    return ESP_OK;
}
esp_err_t wireless_manager_suspend(void)
{
    s_wifi_was_connected = s_wifi.connected;
    s_wifi.connected = false;
    ++s_wifi.generation;
    return ESP_OK;
}
esp_err_t wireless_manager_resume(void)
{
    if (s_wifi_was_connected && s_wifi.enabled) {
        s_wifi.connected = true;
        ++s_wifi.generation;
    }
    s_wifi_was_connected = false;
    return ESP_OK;
}

static bool install_json(cJSON *root)
{
    uint32_t base = (uint32_t)cJSON_GetNumberValue(cJSON_GetObjectItem(root, "generatedAt"));
    uint32_t now = (uint32_t)time(NULL);
    cJSON_SetNumberValue(cJSON_GetObjectItem(root, "generatedAt"), now);
    cJSON_SetNumberValue(cJSON_GetObjectItem(root, "snapshotId"), ++s_sequence);
    cJSON *sub;
    cJSON_ArrayForEach(sub, cJSON_GetObjectItem(root, "subscriptions"))
    {
        cJSON *updated = cJSON_GetObjectItem(sub, "lastUpdatedAt");
        if (cJSON_IsNumber(updated) && updated->valuedouble > 0)
            cJSON_SetNumberValue(updated, (double)now + updated->valuedouble - base);
        cJSON *window;
        cJSON_ArrayForEach(window, cJSON_GetObjectItem(sub, "limits"))
        {
            cJSON *reset = cJSON_GetObjectItem(window, "resetAt");
            if (cJSON_IsNumber(reset))
                cJSON_SetNumberValue(reset, (double)now + reset->valuedouble - base);
        }
    }
    char *wire = cJSON_PrintUnformatted(root);
    if (!wire)
        return false;
    size_t length = strlen(wire);
    uint32_t crc = ai_usage_snapshot_crc32((const uint8_t *)wire, length);
    ai_usage_store_status_t status = ai_usage_store_commit((const uint8_t *)wire, length,
                                                           crc, AI_USAGE_SCHEMA_VERSION);
    free(wire);
    if (status != AI_USAGE_STORE_COMMITTED && status != AI_USAGE_STORE_ALREADY_COMMITTED)
    {
        sim_log("mock", "Rejected scenario by production schema validator");
        return false;
    }
    return true;
}
bool sim_load_scenario(const char *name)
{
    char selected[24];
    snprintf(selected, sizeof(selected), "%s", name);
    name = selected;
    bool allowed = false;
    for (size_t i = 0; i < sizeof(s_scenarios) / sizeof(s_scenarios[0]); ++i)
        if (strcmp(name, s_scenarios[i]) == 0)
            allowed = true;
    if (!allowed)
        return false;
    char path[1024];
    snprintf(path, sizeof(path), "%s/%s.json", SIM_FIXTURES_DIR, name);
    FILE *file = fopen(path, "rb");
    if (!file)
        return false;
    if (fseek(file, 0, SEEK_END) != 0)
    {
        fclose(file);
        return false;
    }
    long length = ftell(file);
    rewind(file);
    if (length <= 0 || length > 128 * 1024)
    {
        fclose(file);
        return false;
    }
    char *text = calloc((size_t)length + 1, 1);
    if (!text)
    {
        fclose(file);
        return false;
    }
    size_t n = fread(text, 1, (size_t)length, file);
    fclose(file);
    cJSON *root = n == (size_t)length ? cJSON_Parse(text) : NULL;
    free(text);
    if (!root)
        return false;
    bool success = install_json(root);
    cJSON_Delete(root);
    if (success)
    {
        snprintf(s_scenario, sizeof(s_scenario), "%s", name);
        s_refresh = (ai_usage_refresh_state_t) { 0 };
        sim_log("mock", "Scenario: %s", name);
    }
    return success;
}
bool sim_validate_fixtures(void)
{
    for (size_t i = 0; i < sizeof(s_scenarios) / sizeof(s_scenarios[0]); ++i) {
        if (!sim_load_scenario(s_scenarios[i])) return false;
    }
    home_hub_cloud_watch_devices();
    if (!s_cloud.has_devices || s_cloud.devices.device_count == 0) return false;
    for (size_t i = 0; i < sizeof(s_vibe_details) / sizeof(s_vibe_details[0]); ++i) {
        home_hub_cloud_watch_device(s_vibe_details[i].device_id);
        if (!s_cloud.has_detail) return false;
    }
    home_hub_cloud_set_mode_idle();
    return s_cloud.mode == CLOUD_MODE_IDLE;
}

esp_err_t ai_usage_store_init(void)
{
    return ESP_OK;
}
void ai_usage_store_get_metadata(ai_usage_store_metadata_t *metadata)
{
    *metadata = s_metadata;
}
const ai_usage_snapshot_t *ai_usage_store_snapshot_acquire(void)
{
    return s_document ? ai_usage_document_view(s_document) : NULL;
}
void ai_usage_store_snapshot_release(void)
{
}
bool ai_usage_store_current_time(uint32_t *epoch)
{
    return ai_usage_clock_now(&s_clock, milliseconds(), epoch);
}

ai_usage_store_status_t ai_usage_store_commit(const uint8_t *payload, size_t length,
                                             uint32_t crc, uint16_t expected_schema)
{
    if (payload == NULL || length == 0 || length > AI_USAGE_MAX_SNAPSHOT_BYTES) {
        return AI_USAGE_STORE_INVALID_LENGTH;
    }
    if (ai_usage_snapshot_crc32(payload, length) != crc) return AI_USAGE_STORE_CRC_MISMATCH;

    ai_usage_document_t *next;
    ai_usage_snapshot_result_t parsed = ai_usage_document_parse(payload, length, expected_schema, &next);
    if (parsed == AI_USAGE_SNAPSHOT_INVALID) return AI_USAGE_STORE_PARSE_ERROR;
    if (parsed != AI_USAGE_SNAPSHOT_OK) return AI_USAGE_STORE_STORAGE_ERROR;

    const ai_usage_snapshot_t *view = ai_usage_document_view(next);
    if (s_metadata.available && s_metadata.snapshot_id == view->snapshot_id &&
        s_metadata.crc32 == crc && s_metadata.payload_length == length) {
        ai_usage_document_destroy(next);
        return AI_USAGE_STORE_ALREADY_COMMITTED;
    }
    ai_usage_document_destroy(s_document);
    s_document = next;
    s_metadata = (ai_usage_store_metadata_t){.available = true, .snapshot_id = view->snapshot_id,
                                            .payload_length = (uint32_t)length, .crc32 = crc};
    ai_usage_clock_anchor(&s_clock, view->generated_at, milliseconds());
    return AI_USAGE_STORE_COMMITTED;
}

void home_hub_cloud_get_refresh_state(ai_usage_refresh_state_t *state)
{
    ai_usage_refresh_tick(&s_refresh, milliseconds());
    *state = s_refresh;
}

void home_hub_cloud_request_usage_refresh(const char *provider_id, const char *account_id)
{
    uint64_t now = milliseconds();
    ai_usage_refresh_tick(&s_refresh, now);
    if (ai_usage_refresh_active(&s_refresh)) return;

    ai_usage_refresh_begin(&s_refresh, provider_id, account_id, now);
    if (!s_wifi.connected || !s_cloud_online)
    {
        ai_usage_refresh_finish(&s_refresh, AI_REFRESH_OFFLINE, now);
        return;
    }
    if (s_cloud.mode != CLOUD_MODE_USAGE)
    {
        ai_usage_refresh_finish(&s_refresh, AI_REFRESH_FAILED, now);
        return;
    }

    char id[AI_USAGE_REFRESH_ID_CAPACITY];
    snprintf(id, sizeof(id), "sim-%" PRIu32, ++s_request_id);
    ai_usage_refresh_bind(&s_refresh, id, now);
    s_refresh_stage = 0;
}

static void feedback(ai_usage_refresh_phase_t phase, uint64_t now)
{
    ai_usage_refresh_receive(&s_refresh, s_refresh.request_id, phase, now);
    ui_shell_simulator_sync();
}

void sim_platform_tick(void)
{
    sim_cloud_sync();
    uint64_t now = milliseconds();
    ai_usage_refresh_tick(&s_refresh, now);
    if (s_cloud.mode != CLOUD_MODE_USAGE || s_cloud.connection != CLOUD_CONN_LIVE ||
        !ai_usage_refresh_active(&s_refresh)) return;

    uint64_t age = now - s_refresh.started_ms;
    if (age >= 400 && s_refresh_stage == 0)
    {
        feedback(AI_REFRESH_QUERYING, now);
        s_refresh_stage = 1;
    }
    if (age >= 1800 && s_refresh_stage == 1)
    {
        feedback(AI_REFRESH_TRANSFERRING, now);
        s_refresh_stage = 2;
    }
    if (age < 3100 || s_refresh_stage != 2) return;

    if (strcmp(s_outcome, "timeout") == 0)
    {
        ai_usage_refresh_finish(&s_refresh, AI_REFRESH_TIMEOUT, now);
        ui_shell_simulator_sync();
    }
    else if (strcmp(s_outcome, "auth") == 0)
        feedback(AI_REFRESH_AUTH_REQUIRED, now);
    else if (strcmp(s_outcome, "partial") == 0)
        feedback(AI_REFRESH_PARTIAL, now);
    else if (strcmp(s_outcome, "error") == 0)
        feedback(AI_REFRESH_FAILED, now);
    else
    {
        /* 重新加载场景时保留请求关联与账号标识。 */
        ai_usage_refresh_state_t request = s_refresh;
        bool installed = sim_load_scenario(s_scenario);
        s_refresh = request;
        feedback(installed ? AI_REFRESH_DONE : AI_REFRESH_FAILED, now);
    }
}
void sim_key(const char *key)
{
    const char *names[] = { "left", "lock", "right" };
    for (unsigned i = 0; i < 3; i++)
        if (strcmp(key, names[i]) == 0)
            s_key_until[i] = milliseconds() + 180;
}
void sim_platform_command(const cJSON *command)
{
    const char *type = cJSON_GetStringValue(cJSON_GetObjectItem(command, "type"));
    const char *value = cJSON_GetStringValue(cJSON_GetObjectItem(command, "value"));
    if (!type)
        return;
    if (strcmp(type, "scenario") == 0 && value)
    {
        if (sim_load_scenario(value))
            ui_shell_simulator_sync();
    }
    else if (strcmp(type, "key") == 0 && value)
        sim_key(value);
    else if (strcmp(type, "page") == 0 && value)
        ui_shell_simulator_open(value);
    else if (strcmp(type, "outcome") == 0 && value)
    {
        const char *outcomes[] = { "success", "auth", "partial", "error", "timeout" };
        for (unsigned i = 0; i < 5; i++)
            if (strcmp(value, outcomes[i]) == 0)
                snprintf(s_outcome, sizeof(s_outcome), "%s", value);
    }
    else if (strcmp(type, "cloud") == 0)
    {
        s_cloud_online = cJSON_IsTrue(cJSON_GetObjectItem(command, "online"));
        sim_cloud_sync();
        ui_shell_simulator_sync();
    }
}
void sim_platform_status(cJSON *root)
{
    cJSON_AddStringToObject(root, "scenario", s_scenario);
    cJSON_AddStringToObject(root, "outcome", s_outcome);
    cJSON_AddBoolToObject(root, "cloudOnline", s_cloud_online);
    cJSON_AddStringToObject(root, "page", ui_shell_simulator_page());
    cJSON_AddStringToObject(root, "refresh", ai_usage_refresh_text(s_refresh.phase));
    cJSON_AddNumberToObject(root, "refreshPhase", s_refresh.phase);
    cJSON_AddNumberToObject(root, "snapshotId", s_metadata.snapshot_id);
    cJSON_AddNumberToObject(root, "accountCount",
        s_document ? ai_usage_document_view(s_document)->subscription_count : 0);
    cJSON_AddNumberToObject(root, "brightness", s_brightness);
    cJSON_AddNumberToObject(root, "screenState", s_screen_state);
}
