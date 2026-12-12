#include <assert.h>
#include <locale.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "vibe_light_model.h"

static void check_devices(void)
{
    const char *json = "{\"serverTime\":1796700000,\"devices\":["
        "{\"deviceId\":\"idle\",\"online\":true,\"state\":\"idle\",\"counts\":{\"idle\":3}},"
        "{\"deviceId\":\"gone\",\"online\":false,\"state\":\"waiting_input\",\"updatedAt\":1796700000},"
        "{\"deviceId\":\"macbook-pro-peer\",\"state\":\"waiting_input\",\"updatedAt\":1796699995000},"
        "{\"deviceId\":\"red\",\"online\":true,\"state\":\"running\",\"updatedAt\":1796699999},"
        "{\"deviceId\":\"macbook-pro\",\"deviceName\":\"MacBook Pro · 工作室\",\"online\":true,"
        "\"state\":\"waiting_input\",\"counts\":{\"waiting\":1,\"running\":2,\"idle\":1},\"updatedAt\":1796699995},"
        "{\"deviceId\":\"yellow-new\",\"state\":\"waiting_input\",\"updatedAt\":1796699995001},"
        "{\"deviceId\":\"off\",\"online\":true,\"state\":\"offline\"},null,{}]}";
    const char *order[] = {"yellow-new", "macbook-pro", "macbook-pro-peer", "red", "idle", "gone", "off"};
    vibe_device_list_t list;
    assert(vibe_light_parse_device_list(json, &list));
    assert(list.server_time == INT64_C(1796700000));
    assert(list.device_count == sizeof(order) / sizeof(order[0]));
    for (size_t i = 0; i < list.device_count; ++i) {
        assert(strcmp(list.devices[i].device_id, order[i]) == 0);
    }
    assert(strcmp(list.devices[1].device_name, "MacBook Pro · 工作室") == 0);
    assert(list.devices[1].online && list.devices[1].state == VIBE_STATE_WAITING_INPUT);
    assert(list.devices[1].waiting_count == 1 && list.devices[1].running_count == 2 && list.devices[1].idle_count == 1);
    assert(list.devices[1].updated_at == INT64_C(1796699995));
    assert(vibe_light_timestamp_seconds(list.devices[2].updated_at) == list.devices[1].updated_at);
    assert(list.devices[4].idle_count == 3);
    assert(!list.devices[5].online && vibe_light_device_state(&list.devices[5]) == VIBE_STATE_OFFLINE);
    assert(list.devices[6].state == VIBE_STATE_OFFLINE);

    assert(vibe_light_parse_device_list("{\"devices\":[]}", &list));
    assert(list.server_time == 0 && list.device_count == 0);
    assert(vibe_light_parse_device_list("{\"devices\":null}", &list));
    assert(list.device_count == 0);
    assert(vibe_light_parse_device_list("{\"devices\":[{\"deviceId\":\"minimal\"}]}", &list));
    assert(list.device_count == 1 && !list.devices[0].online && list.devices[0].device_name[0] == '\0');
}

static void check_detail(void)
{
    const char *json = "{\"serverTime\":1796700000,\"deviceId\":\"macbook-pro\","
        "\"deviceName\":\"工作室（主机）\",\"online\":true,\"state\":\"waiting_input\","
        "\"counts\":{\"waiting\":3,\"running\":1,\"idle\":1},\"updatedAt\":1796699998,"
        "\"agents\":[{\"sessionId\":\"idle\",\"state\":\"idle\",\"updatedAt\":1796699999},"
        "{\"sessionId\":\"yellow-b\",\"state\":\"waiting_input\",\"updatedAt\":1796699996},"
        "{\"sessionId\":\"red\",\"harness\":\"antigravity\",\"state\":\"running\"},"
        "{\"sessionId\":\"codex-a1b2\",\"harness\":\"codex\",\"project\":\"智能家居控制面板\","
        "\"title\":\"红绿灯调研\",\"state\":\"waiting_input\",\"detail\":\"等待工具授权\",\"updatedAt\":1796699996},"
        "{\"sessionId\":\"off\",\"state\":\"offline\",\"updatedAt\":1796700000},"
        "{\"sessionId\":\"yellow-new\",\"state\":\"waiting_input\",\"updatedAt\":1796699997},{}]}";
    const char *order[] = {"yellow-new", "codex-a1b2", "yellow-b", "red", "idle", "off"};
    vibe_device_detail_t detail;
    assert(vibe_light_parse_device_detail(json, &detail));
    assert(detail.server_time == INT64_C(1796700000));
    assert(strcmp(detail.device.device_id, "macbook-pro") == 0);
    assert(strcmp(detail.device.device_name, "工作室（主机）") == 0);
    assert(detail.device.online && detail.device.state == VIBE_STATE_WAITING_INPUT);
    assert(detail.device.updated_at == INT64_C(1796699998));
    assert(detail.device.waiting_count == 3 && detail.device.running_count == 1 && detail.device.idle_count == 1);
    assert(detail.agent_count == sizeof(order) / sizeof(order[0]));
    for (size_t i = 0; i < detail.agent_count; ++i) {
        assert(strcmp(detail.agents[i].session_id, order[i]) == 0);
    }
    const vibe_agent_item_t *agent = &detail.agents[1];
    assert(strcmp(agent->harness, "codex") == 0 && strcmp(agent->project, "智能家居控制面板") == 0);
    assert(strcmp(agent->title, "红绿灯调研") == 0 && strcmp(agent->detail, "等待工具授权") == 0);
    assert(agent->state == VIBE_STATE_WAITING_INPUT && agent->updated_at == INT64_C(1796699996));
    assert(detail.agents[5].state == VIBE_STATE_OFFLINE);

    assert(vibe_light_parse_device_detail("{\"deviceId\":\"offline\",\"online\":false,\"state\":\"offline\",\"agents\":[]}",
                                          &detail));
    assert(!detail.device.online && detail.device.state == VIBE_STATE_OFFLINE && detail.agent_count == 0);
    assert(vibe_light_parse_device_detail("{\"deviceId\":\"minimal\"}", &detail));
    assert(detail.agent_count == 0);
}

static void check_legacy_layouts(void)
{
    vibe_device_list_t list;
    assert(vibe_light_parse_device_list("{\"server_time\":1700000000000,\"devices\":["
        "{\"device_id\":\"legacy\",\"device_name\":\"旧工作室\",\"state\":\"running\","
        "\"waiting_count\":1,\"running_count\":2,\"idle_count\":3,\"updated_at\":1699999999000}]}", &list));
    assert(list.server_time == INT64_C(1700000000000) && list.device_count == 1);
    assert(strcmp(list.devices[0].device_id, "legacy") == 0 && strcmp(list.devices[0].device_name, "旧工作室") == 0);
    assert(list.devices[0].waiting_count == 1 && list.devices[0].running_count == 2 && list.devices[0].idle_count == 3);
    assert(list.devices[0].updated_at == INT64_C(1699999999000));

    vibe_device_detail_t detail;
    assert(vibe_light_parse_device_detail("{\"server_time\":0,\"device_id\":\"flat-ignored\",\"device\":{\"device_id\":\"nested\","
        "\"device_name\":\"旧主机\",\"online\":false,\"state\":\"offline\",\"server_time\":1700000000},"
        "\"agents\":[{\"session_id\":\"legacy-agent\",\"state\":\"offline\",\"updated_at\":1699999999}]}", &detail));
    assert(strcmp(detail.device.device_id, "nested") == 0 && strcmp(detail.device.device_name, "旧主机") == 0);
    assert(detail.server_time == INT64_C(1700000000) && !detail.device.online);
    assert(detail.agent_count == 1 && strcmp(detail.agents[0].session_id, "legacy-agent") == 0);
    assert(detail.agents[0].updated_at == INT64_C(1699999999));

    assert(vibe_light_parse_device_detail("{\"device_id\":\"flat\",\"device_name\":\"开发机\","
        "\"online\":true,\"agents\":[{\"session_id\":\"a\"}]}", &detail));
    assert(detail.device.online && detail.device.state == VIBE_STATE_IDLE);
    assert(strcmp(detail.device.device_name, "开发机") == 0);
    assert(detail.agent_count == 1 && detail.agents[0].state == VIBE_STATE_OFFLINE);
    assert(detail.agents[0].title[0] == '\0' && detail.agents[0].updated_at == 0);
}

static void check_field_precedence(void)
{
    const char *json = "{\"serverTime\":0,\"server_time\":1796700000,\"deviceId\":\"cloud\",\"device_id\":\"legacy\","
        "\"deviceName\":\"云端主机\",\"device_name\":\"旧名称\",\"updatedAt\":0,\"updated_at\":1796699998,"
        "\"counts\":{\"waiting\":0,\"idle\":null},\"waiting_count\":7,\"running_count\":2,\"idle_count\":3,"
        "\"device\":{\"device_id\":\"nested\",\"server_time\":1796700001},"
        "\"agents\":[{\"sessionId\":\"cloud-session\",\"session_id\":\"legacy-session\","
        "\"updatedAt\":0,\"updated_at\":1796699996}]}";
    vibe_device_detail_t detail;
    assert(vibe_light_parse_device_detail(json, &detail));
    assert(detail.server_time == 0 && detail.device.updated_at == 0);
    assert(strcmp(detail.device.device_id, "cloud") == 0 && strcmp(detail.device.device_name, "云端主机") == 0);
    assert(detail.device.waiting_count == 0 && detail.device.running_count == 2 && detail.device.idle_count == 3);
    assert(detail.agent_count == 1 && strcmp(detail.agents[0].session_id, "cloud-session") == 0);
    assert(detail.agents[0].updated_at == 0);
}

static void check_utf8(void)
{
    assert(setlocale(LC_CTYPE, "C.UTF-8") != NULL || setlocale(LC_CTYPE, "en_US.UTF-8") != NULL);
    const char *expected[] = {"", "A", "A", "A", "A中", "A中", "A中", "A中", "A中😀", "A中😀B"};
    for (size_t capacity = 1; capacity <= sizeof(expected) / sizeof(expected[0]); ++capacity) {
        char output[12];
        memset(output, 'x', sizeof(output));
        vibe_light_copy_utf8(output, capacity, "A中😀B");
        assert(strcmp(output, expected[capacity - 1]) == 0);
        assert(mbstowcs(NULL, output, 0) != (size_t)-1 && output[capacity] == 'x');
    }

    char output[10];
    const char invalid[][6] = {"a\xE4\xB8", "a\xED\xA0\x80", "a\xC0\x80", "a\xF4\x90\x80\x80"};
    for (size_t i = 0; i < sizeof(invalid) / sizeof(invalid[0]); ++i) {
        vibe_light_copy_utf8(output, sizeof(output), invalid[i]);
        assert(strcmp(output, "a") == 0);
    }
    vibe_light_copy_utf8(output, sizeof(output), NULL);
    assert(output[0] == '\0');
    vibe_light_copy_utf8(NULL, 5, "中文");
    vibe_light_copy_utf8(output, 0, "中文");
    assert(output[0] == '\0');

    char name[2 + 3 * 60 + 1] = "AB";
    for (size_t i = 0; i < 60; ++i) {
        memcpy(name + 2 + i * 3, "中", 3);
    }
    char json[768];
    int size = snprintf(json, sizeof(json), "{\"deviceId\":\"truncation\",\"deviceName\":\"%s\","
                        "\"agents\":[{\"sessionId\":\"long\",\"project\":\"%s\",\"title\":\"%s\"}]}", name, name, name);
    assert(size > 0 && (size_t)size < sizeof(json));
    vibe_device_detail_t detail;
    assert(vibe_light_parse_device_detail(json, &detail));
    assert(strlen(detail.device.device_name) == 95 && mbstowcs(NULL, detail.device.device_name, 0) == 33);
    assert(strlen(detail.agents[0].project) == 95 && mbstowcs(NULL, detail.agents[0].project, 0) == 33);
    assert(strlen(detail.agents[0].title) == 143 && mbstowcs(NULL, detail.agents[0].title, 0) == 49);
}

static void check_limits(void)
{
    char json[4096];
    size_t length = strlen(strcpy(json, "{\"devices\":["));
    for (int i = 0; i < VIBE_MAX_DEVICES + 5; ++i) {
        int written = snprintf(json + length, sizeof(json) - length,
                               "%s{\"deviceId\":\"d%02d\",\"state\":\"idle\",\"updatedAt\":%d}",
                               i == 0 ? "" : ",", i, i);
        assert(written > 0 && (size_t)written < sizeof(json) - length);
        length += (size_t)written;
    }
    strcpy(json + length, "]}");
    vibe_device_list_t list;
    assert(vibe_light_parse_device_list(json, &list));
    assert(list.device_count == VIBE_MAX_DEVICES);
    assert(strcmp(list.devices[0].device_id, "d20") == 0);
    assert(strcmp(list.devices[VIBE_MAX_DEVICES - 1].device_id, "d05") == 0);

    length = strlen(strcpy(json, "{\"deviceId\":\"d\",\"agents\":["));
    for (int i = 0; i < VIBE_MAX_AGENTS + 5; ++i) {
        int written = snprintf(json + length, sizeof(json) - length,
                               "%s{\"sessionId\":\"a%02d\",\"state\":\"running\",\"updatedAt\":%d}",
                               i == 0 ? "" : ",", i, i);
        assert(written > 0 && (size_t)written < sizeof(json) - length);
        length += (size_t)written;
    }
    strcpy(json + length, "]}");
    vibe_device_detail_t detail;
    assert(vibe_light_parse_device_detail(json, &detail));
    assert(detail.agent_count == VIBE_MAX_AGENTS);
    assert(strcmp(detail.agents[0].session_id, "a16") == 0);
    assert(strcmp(detail.agents[VIBE_MAX_AGENTS - 1].session_id, "a05") == 0);
}

static void check_invalid(void)
{
    vibe_device_list_t list = {.server_time = 123};
    vibe_device_detail_t detail = {.server_time = 123};
    assert(!vibe_light_parse_device_list(NULL, &list));
    assert(!vibe_light_parse_device_list("{\"devices\":[]}", NULL));
    assert(!vibe_light_parse_device_list("", &list));
    assert(!vibe_light_parse_device_list("{\"devices\":[]}junk", &list));
    assert(!vibe_light_parse_device_list("{\"devices\":{} }", &list));
    assert(!vibe_light_parse_device_list("[]", &list));
    assert(list.server_time == 123);
    assert(!vibe_light_parse_device_detail(NULL, &detail));
    assert(!vibe_light_parse_device_detail("{\"deviceId\":\"mac\"}", NULL));
    assert(!vibe_light_parse_device_detail("{\"deviceId\":\"mac\",}", &detail));
    assert(!vibe_light_parse_device_detail("{\"device\":{}}", &detail));
    assert(detail.server_time == 123);

    assert(vibe_light_parse_device_detail("{\"deviceId\":\"mac\",\"serverTime\":1e100,"
        "\"counts\":{\"waiting\":4294967296,\"running\":-1,\"idle\":2.5}}", &detail));
    assert(detail.server_time == 0 && detail.device.waiting_count == UINT32_MAX);
    assert(detail.device.running_count == 0 && detail.device.idle_count == 0);
}

int main(void)
{
    check_devices();
    check_detail();
    check_legacy_layouts();
    check_field_precedence();
    check_utf8();
    check_limits();
    check_invalid();
    puts("Vibe Light model: PASS");
    return 0;
}
