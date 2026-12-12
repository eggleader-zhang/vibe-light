#include "vibe_light_model.h"

#include <string.h>

#include "cJSON.h"

#define MIN_MILLISECOND_TIMESTAMP INT64_C(100000000000)

static size_t utf8_character_size(const unsigned char *text)
{
    unsigned char lead = text[0];
    if (lead < 0x80) {
        return lead != 0;
    }

    size_t length;
    if (lead >= 0xC2 && lead <= 0xDF) {
        length = 2;
    } else if (lead >= 0xE0 && lead <= 0xEF) {
        length = 3;
    } else if (lead >= 0xF0 && lead <= 0xF4) {
        length = 4;
    } else {
        return 0;
    }
    for (size_t i = 1; i < length; ++i) {
        if ((text[i] & 0xC0) != 0x80) {
            return 0;
        }
    }
    if ((lead == 0xE0 && text[1] < 0xA0) || (lead == 0xED && text[1] >= 0xA0) ||
        (lead == 0xF0 && text[1] < 0x90) || (lead == 0xF4 && text[1] >= 0x90)) {
        return 0;
    }
    return length;
}

void vibe_light_copy_utf8(char *out, size_t capacity, const char *text)
{
    if (out == NULL || capacity == 0) {
        return;
    }

    size_t length = 0;
    if (text != NULL) {
        while (length < capacity - 1) {
            size_t next = utf8_character_size((const unsigned char *)text + length);
            if (next == 0 || next > capacity - 1 - length) {
                break;
            }
            length += next;
        }
        memmove(out, text, length);
    }
    out[length] = '\0';
}

int64_t vibe_light_timestamp_seconds(int64_t timestamp)
{
    return timestamp >= MIN_MILLISECOND_TIMESTAMP ? timestamp / 1000 : timestamp;
}

vibe_state_t vibe_light_device_state(const vibe_device_t *device)
{
    return device->online ? device->state : VIBE_STATE_OFFLINE;
}

static const cJSON *field(const cJSON *object, const char *name)
{
    return cJSON_GetObjectItemCaseSensitive(object, name);
}

static const char *text_field(const cJSON *object, const char *name)
{
    return cJSON_GetStringValue(field(object, name));
}

static const char *preferred_text(const cJSON *object, const char *name, const char *legacy_name)
{
    const char *value = text_field(object, name);
    return value != NULL ? value : text_field(object, legacy_name);
}

static bool read_integer(const cJSON *item, int64_t *out)
{
    if (!cJSON_IsNumber(item)) {
        return false;
    }

    /* cJSON 使用 double，先检查范围再转换，避免越界的浮点转整数。 */
    double number = item->valuedouble;
    if (!(number >= 0.0 && number < 0x1p63)) {
        return false;
    }
    int64_t integer = (int64_t)number;
    if ((double)integer != number) {
        return false;
    }
    *out = integer;
    return true;
}

static bool integer_field(const cJSON *object, const char *name, const char *legacy_name, int64_t *out)
{
    return read_integer(field(object, name), out) || read_integer(field(object, legacy_name), out);
}

static uint32_t count_field(const cJSON *device, const cJSON *counts, const char *name, const char *legacy_name)
{
    int64_t count = 0;
    /* 嵌套计数逐项优先，有效的 0 保留原值。 */
    if (!read_integer(field(counts, name), &count)) {
        read_integer(field(device, legacy_name), &count);
    }
    return count <= UINT32_MAX ? (uint32_t)count : UINT32_MAX;
}

static vibe_state_t parse_state(const char *value, vibe_state_t fallback)
{
    if (value == NULL) {
        return fallback;
    }
    if (strcmp(value, "waiting_input") == 0) {
        return VIBE_STATE_WAITING_INPUT;
    }
    if (strcmp(value, "running") == 0) {
        return VIBE_STATE_RUNNING;
    }
    if (strcmp(value, "idle") == 0) {
        return VIBE_STATE_IDLE;
    }
    return VIBE_STATE_OFFLINE;
}

static bool parse_device(const cJSON *object, vibe_device_t *device)
{
    memset(device, 0, sizeof(*device));
    vibe_light_copy_utf8(device->device_id, sizeof(device->device_id),
                         preferred_text(object, "deviceId", "device_id"));
    if (device->device_id[0] == '\0') {
        return false;
    }

    const cJSON *online = field(object, "online");
    device->state = parse_state(text_field(object, "state"),
                                cJSON_IsTrue(online) ? VIBE_STATE_IDLE : VIBE_STATE_OFFLINE);
    device->online = cJSON_IsBool(online) ? cJSON_IsTrue(online) : device->state != VIBE_STATE_OFFLINE;
    vibe_light_copy_utf8(device->device_name, sizeof(device->device_name),
                         preferred_text(object, "deviceName", "device_name"));
    const cJSON *counts = field(object, "counts");
    device->waiting_count = count_field(object, counts, "waiting", "waiting_count");
    device->running_count = count_field(object, counts, "running", "running_count");
    device->idle_count = count_field(object, counts, "idle", "idle_count");
    integer_field(object, "updatedAt", "updated_at", &device->updated_at);
    return true;
}

static bool parse_agent(const cJSON *object, vibe_agent_item_t *agent)
{
    memset(agent, 0, sizeof(*agent));
    vibe_light_copy_utf8(agent->session_id, sizeof(agent->session_id),
                         preferred_text(object, "sessionId", "session_id"));
    if (agent->session_id[0] == '\0') {
        return false;
    }

    vibe_light_copy_utf8(agent->harness, sizeof(agent->harness), text_field(object, "harness"));
    vibe_light_copy_utf8(agent->project, sizeof(agent->project), text_field(object, "project"));
    vibe_light_copy_utf8(agent->title, sizeof(agent->title), text_field(object, "title"));
    vibe_light_copy_utf8(agent->detail, sizeof(agent->detail), text_field(object, "detail"));
    agent->state = parse_state(text_field(object, "state"), VIBE_STATE_OFFLINE);
    integer_field(object, "updatedAt", "updated_at", &agent->updated_at);
    return true;
}

static bool ordered_before(vibe_state_t state, int64_t updated_at, const char *id,
                           vibe_state_t other_state, int64_t other_updated_at, const char *other_id)
{
    if (state != other_state) {
        return state > other_state;
    }
    /* 按毫秒比较，秒级时间戳的乘积也在 int64_t 范围内。 */
    int64_t time_ms = updated_at < MIN_MILLISECOND_TIMESTAMP ? updated_at * 1000 : updated_at;
    int64_t other_ms = other_updated_at < MIN_MILLISECOND_TIMESTAMP ? other_updated_at * 1000 : other_updated_at;
    return time_ms != other_ms ? time_ms > other_ms : strcmp(id, other_id) < 0;
}

static void insert_device(vibe_device_list_t *list, const vibe_device_t *device)
{
    size_t index = 0;
    for (; index < list->device_count; ++index) {
        const vibe_device_t *other = &list->devices[index];
        if (ordered_before(vibe_light_device_state(device), device->updated_at, device->device_id,
                           vibe_light_device_state(other), other->updated_at, other->device_id)) {
            break;
        }
    }
    if (index == VIBE_MAX_DEVICES) {
        return;
    }
    if (list->device_count < VIBE_MAX_DEVICES) {
        ++list->device_count;
    }
    memmove(&list->devices[index + 1], &list->devices[index],
            (list->device_count - index - 1) * sizeof(*device));
    list->devices[index] = *device;
}

static void insert_agent(vibe_device_detail_t *detail, const vibe_agent_item_t *agent)
{
    size_t index = 0;
    for (; index < detail->agent_count; ++index) {
        const vibe_agent_item_t *other = &detail->agents[index];
        if (ordered_before(agent->state, agent->updated_at, agent->session_id,
                           other->state, other->updated_at, other->session_id)) {
            break;
        }
    }
    if (index == VIBE_MAX_AGENTS) {
        return;
    }
    if (detail->agent_count < VIBE_MAX_AGENTS) {
        ++detail->agent_count;
    }
    memmove(&detail->agents[index + 1], &detail->agents[index],
            (detail->agent_count - index - 1) * sizeof(*agent));
    detail->agents[index] = *agent;
}

bool vibe_light_parse_device_list(const char *json, vibe_device_list_t *out)
{
    if (json == NULL || out == NULL) {
        return false;
    }
    cJSON *root = cJSON_ParseWithOpts(json, NULL, true);
    const cJSON *devices = field(root, "devices");
    bool valid = cJSON_IsObject(root) && (cJSON_IsArray(devices) || cJSON_IsNull(devices));
    if (valid) {
        memset(out, 0, sizeof(*out));
        integer_field(root, "serverTime", "server_time", &out->server_time);
        const cJSON *entry;
        cJSON_ArrayForEach(entry, devices) {
            vibe_device_t device;
            if (parse_device(entry, &device)) {
                insert_device(out, &device);
            }
        }
    }
    cJSON_Delete(root);
    return valid;
}

bool vibe_light_parse_device_detail(const char *json, vibe_device_detail_t *out)
{
    if (json == NULL || out == NULL) {
        return false;
    }
    cJSON *root = cJSON_ParseWithOpts(json, NULL, true);
    const cJSON *summary = field(root, "device");
    const cJSON *agents = field(root, "agents");
    /* 云端 v1 的设备摘要位于顶层，旧格式仍优先使用嵌套的 device。 */
    const char *device_id = text_field(root, "deviceId");
    bool flat = device_id != NULL && device_id[0] != '\0';
    const cJSON *preferred = flat ? root : summary;
    const cJSON *fallback = flat ? summary : root;
    vibe_device_t device;
    bool valid = cJSON_IsObject(root) && (parse_device(preferred, &device) || parse_device(fallback, &device));
    if (valid) {
        memset(out, 0, sizeof(*out));
        out->device = device;
        if (!read_integer(field(root, "serverTime"), &out->server_time)) {
            read_integer(field(root, "server_time"), &out->server_time);
            if (out->server_time == 0) {
                integer_field(summary, "serverTime", "server_time", &out->server_time);
            }
        }
        if (agents == NULL) {
            agents = field(summary, "agents");
        }
        if (cJSON_IsArray(agents)) {
            const cJSON *entry;
            cJSON_ArrayForEach(entry, agents) {
                vibe_agent_item_t agent;
                if (parse_agent(entry, &agent)) {
                    insert_agent(out, &agent);
                }
            }
        }
    }
    cJSON_Delete(root);
    return valid;
}
