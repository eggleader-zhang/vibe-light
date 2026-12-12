#include "ai_usage_snapshot.h"
#include "ai_usage_memory.h"
#include "home_hub_json.h"

#include <math.h>
#include <stdlib.h>
#include <string.h>

struct ai_usage_document {
    cJSON *root;
    ai_usage_snapshot_t view;
    ai_usage_subscription_t *subscriptions;
    ai_usage_limit_t **limit_blocks;
};

void ai_usage_snapshot_init_allocator(void)
{
    cJSON_Hooks hooks = {
        .malloc_fn = ai_usage_data_malloc,
        .free_fn = free,
    };
    cJSON_InitHooks(&hooks);
}

static ai_usage_status_t decode_status(const cJSON *item)
{
    const char *value = cJSON_GetStringValue(item);
    if (value == NULL) {
        return AI_USAGE_STATUS_ERROR;
    }
    if (strcmp(value, "ok") == 0) {
        return AI_USAGE_STATUS_OK;
    }
    if (strcmp(value, "stale") == 0) {
        return AI_USAGE_STATUS_STALE;
    }
    if (strcmp(value, "auth_required") == 0) {
        return AI_USAGE_STATUS_SIGN_IN;
    }
    if (strcmp(value, "rate_limited") == 0) {
        return AI_USAGE_STATUS_RATE_LIMITED;
    }
    return AI_USAGE_STATUS_ERROR;
}

static cJSON *parse_snapshot_json(const uint8_t *payload, size_t payload_length)
{
    if (payload_length > AI_USAGE_MAX_SNAPSHOT_BYTES) return NULL;
    return home_hub_json_parse((const char *)payload, payload_length);
}

void ai_usage_document_destroy(ai_usage_document_t *runtime)
{
    if (runtime == NULL) {
        return;
    }
    if (runtime->limit_blocks != NULL) {
        for (size_t i = 0; i < runtime->view.subscription_count; ++i) {
            free(runtime->limit_blocks[i]);
        }
    }
    free(runtime->limit_blocks);
    free(runtime->subscriptions);
    cJSON_Delete(runtime->root);
    free(runtime);
}

static uint16_t derive_percent_remaining(const cJSON *window,
                                         bool *has_percent)
{
    const cJSON *percent = cJSON_GetObjectItemCaseSensitive(
        window, "percentRemainingBp");
    if (cJSON_IsNumber(percent)) {
        *has_percent = true;
        return (uint16_t)percent->valuedouble;
    }

    const cJSON *limit = cJSON_GetObjectItemCaseSensitive(window, "limit");
    const cJSON *remaining = cJSON_GetObjectItemCaseSensitive(window,
                                                               "remaining");
    const cJSON *used = cJSON_GetObjectItemCaseSensitive(window, "used");
    if (!cJSON_IsNumber(limit) || limit->valuedouble <= 0) {
        *has_percent = false;
        return 0;
    }

    double basis_points = 0;
    if (cJSON_IsNumber(remaining)) {
        basis_points = remaining->valuedouble * 10000.0 / limit->valuedouble;
    } else if (cJSON_IsNumber(used)) {
        basis_points = (limit->valuedouble - used->valuedouble) * 10000.0 /
                       limit->valuedouble;
    } else {
        *has_percent = false;
        return 0;
    }
    if (basis_points < 0) {
        basis_points = 0;
    } else if (basis_points > 10000) {
        basis_points = 10000;
    }
    *has_percent = true;
    return (uint16_t)(basis_points + 0.5);
}

static ai_usage_document_t *decode_snapshot_root(cJSON *root)
{
    ai_usage_document_t *runtime = ai_usage_data_calloc(1, sizeof(*runtime));
    if (runtime == NULL) {
        cJSON_Delete(root);
        return NULL;
    }
    runtime->root = root;

    const cJSON *subscriptions = cJSON_GetObjectItemCaseSensitive(
        root, "subscriptions");
    size_t subscription_count = (size_t)cJSON_GetArraySize(subscriptions);
    if (subscription_count > 0) {
        runtime->subscriptions = ai_usage_data_calloc(subscription_count,
                                        sizeof(*runtime->subscriptions));
        runtime->limit_blocks = ai_usage_data_calloc(subscription_count,
                                       sizeof(*runtime->limit_blocks));
        if (runtime->subscriptions == NULL || runtime->limit_blocks == NULL) {
            runtime->view.subscription_count = subscription_count;
            ai_usage_document_destroy(runtime);
            return NULL;
        }
    }

    runtime->view.schema_version = (uint16_t)cJSON_GetObjectItemCaseSensitive(
        root, "schemaVersion")->valuedouble;
    runtime->view.snapshot_id = (uint32_t)cJSON_GetObjectItemCaseSensitive(
        root, "snapshotId")->valuedouble;
    runtime->view.generated_at = (uint32_t)cJSON_GetObjectItemCaseSensitive(
        root, "generatedAt")->valuedouble;
    runtime->view.subscriptions = runtime->subscriptions;
    runtime->view.subscription_count = subscription_count;

    for (size_t i = 0; i < subscription_count; ++i) {
        const cJSON *source = cJSON_GetArrayItem(subscriptions, (int)i);
        ai_usage_subscription_t *destination = &runtime->subscriptions[i];
        destination->provider_id = cJSON_GetStringValue(
            cJSON_GetObjectItemCaseSensitive(source, "providerId"));
        destination->account_id = cJSON_GetStringValue(
            cJSON_GetObjectItemCaseSensitive(source, "accountId"));
        destination->name = cJSON_GetStringValue(
            cJSON_GetObjectItemCaseSensitive(source, "name"));
        destination->source = cJSON_GetStringValue(
            cJSON_GetObjectItemCaseSensitive(source, "source"));
        const cJSON *message = cJSON_GetObjectItemCaseSensitive(source,
                                                                 "message");
        destination->message = cJSON_IsString(message) ? message->valuestring : "";
        destination->last_updated_at = (uint32_t)cJSON_GetObjectItemCaseSensitive(
            source, "lastUpdatedAt")->valuedouble;
        destination->status = decode_status(cJSON_GetObjectItemCaseSensitive(
            source, "status"));
        const cJSON *omitted = cJSON_GetObjectItemCaseSensitive(source, "omittedWindows");
        destination->omitted_windows = cJSON_IsNumber(omitted) ? (uint16_t)omitted->valuedouble : 0;

        const cJSON *limits = cJSON_GetObjectItemCaseSensitive(source, "limits");
        size_t limit_count = (size_t)cJSON_GetArraySize(limits);
        destination->limit_count = limit_count;
        if (limit_count == 0) {
            continue;
        }
        runtime->limit_blocks[i] = ai_usage_data_calloc(limit_count,
                                          sizeof(*runtime->limit_blocks[i]));
        if (runtime->limit_blocks[i] == NULL) {
            ai_usage_document_destroy(runtime);
            return NULL;
        }
        destination->limits = runtime->limit_blocks[i];
        for (size_t j = 0; j < limit_count; ++j) {
            const cJSON *window = cJSON_GetArrayItem(limits, (int)j);
            ai_usage_limit_t *limit = &runtime->limit_blocks[i][j];
            limit->window_id = cJSON_GetStringValue(
                cJSON_GetObjectItemCaseSensitive(window, "windowId"));
            limit->label = cJSON_GetStringValue(
                cJSON_GetObjectItemCaseSensitive(window, "label"));
            limit->window_kind = cJSON_GetStringValue(
                cJSON_GetObjectItemCaseSensitive(window, "windowKind"));
            limit->unit = cJSON_GetStringValue(
                cJSON_GetObjectItemCaseSensitive(window, "unit"));
            limit->pool_id = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(window, "poolId"));
            limit->is_blocking = !cJSON_IsFalse(cJSON_GetObjectItemCaseSensitive(window, "isBlocking"));
            limit->is_unlimited = cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(window, "isUnlimited"));
            const cJSON *display = cJSON_GetObjectItemCaseSensitive(window, "display");
            limit->value_text = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "valueText"));
            limit->presentation_kind = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "kind"));
            limit->role = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "role"));
            limit->amount = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "amount"));
            limit->currency = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "currency"));
            limit->status_text = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "statusText"));
            limit->tone = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "tone"));
            limit->group_title = cJSON_GetStringValue(cJSON_GetObjectItemCaseSensitive(display, "groupTitle"));
            const cJSON *overview = cJSON_GetObjectItemCaseSensitive(display, "overview");
            limit->has_overview = cJSON_IsBool(overview);
            limit->show_in_overview = cJSON_IsTrue(overview);
            const cJSON *remaining = cJSON_GetObjectItemCaseSensitive(window, "remaining");
            limit->has_remaining = cJSON_IsNumber(remaining);
            if (limit->has_remaining) limit->remaining = (uint64_t)remaining->valuedouble;
            limit->percent_remaining_bp = derive_percent_remaining(
                window, &limit->has_percent_remaining);
            const cJSON *reset = cJSON_GetObjectItemCaseSensitive(window,
                                                                   "resetAt");
            if (cJSON_IsNumber(reset)) {
                limit->has_reset_at = true;
                limit->reset_at = (uint32_t)reset->valuedouble;
            }
            limit->status = decode_status(cJSON_GetObjectItemCaseSensitive(
                window, "status"));
            limit->exceeded = cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(
                window, "exceeded"));
        }
    }
    return runtime;
}

static bool number_is_integer_in_range(const cJSON *item, double maximum)
{
    if (!cJSON_IsNumber(item) || !isfinite(item->valuedouble)) {
        return false;
    }
    double value = item->valuedouble;
    return value >= 0 && value <= maximum && floor(value) == value;
}

static bool utf8_is_valid(const unsigned char *value, size_t length)
{
    for (size_t i = 0; i < length;) {
        unsigned char first = value[i++];
        if (first <= 0x7f) {
            continue;
        }
        if (first >= 0xc2 && first <= 0xdf) {
            if (i >= length || (value[i++] & 0xc0) != 0x80) {
                return false;
            }
            continue;
        }
        if (first >= 0xe0 && first <= 0xef) {
            if (i + 1 >= length) {
                return false;
            }
            unsigned char second = value[i++];
            unsigned char third = value[i++];
            if ((third & 0xc0) != 0x80 ||
                (first == 0xe0 ? second < 0xa0 || second > 0xbf
                               : first == 0xed ? second < 0x80 || second > 0x9f
                                               : (second & 0xc0) != 0x80)) {
                return false;
            }
            continue;
        }
        if (first >= 0xf0 && first <= 0xf4) {
            if (i + 2 >= length) {
                return false;
            }
            unsigned char second = value[i++];
            unsigned char third = value[i++];
            unsigned char fourth = value[i++];
            if ((third & 0xc0) != 0x80 || (fourth & 0xc0) != 0x80 ||
                (first == 0xf0 ? second < 0x90 || second > 0xbf
                               : first == 0xf4 ? second < 0x80 || second > 0x8f
                                               : (second & 0xc0) != 0x80)) {
                return false;
            }
            continue;
        }
        return false;
    }
    return true;
}

static bool string_is_valid(const cJSON *item, size_t maximum_bytes)
{
    if (!cJSON_IsString(item) || item->valuestring == NULL ||
        item->valuestring[0] == '\0') {
        return false;
    }
    size_t length = strlen(item->valuestring);
    return length <= maximum_bytes &&
           utf8_is_valid((const unsigned char *)item->valuestring, length);
}

static bool identifier_is_valid(const cJSON *item)
{
    if (!string_is_valid(item, 40)) {
        return false;
    }
    const char *value = item->valuestring;
    bool previous_was_separator = true;
    for (size_t i = 0; value[i] != '\0'; ++i) {
        char character = value[i];
        bool alphanumeric = (character >= 'a' && character <= 'z') ||
                            (character >= '0' && character <= '9');
        bool separator = character == '.' || character == '_' ||
                         character == '-';
        if (!alphanumeric && !separator) {
            return false;
        }
        if (separator && previous_was_separator) {
            return false;
        }
        previous_was_separator = separator;
    }
    return !previous_was_separator;
}

static bool string_is_one_of(const cJSON *item, const char *const *values,
                             size_t value_count)
{
    if (!cJSON_IsString(item) || item->valuestring == NULL) {
        return false;
    }
    for (size_t i = 0; i < value_count; ++i) {
        if (strcmp(item->valuestring, values[i]) == 0) {
            return true;
        }
    }
    return false;
}

static bool object_keys_are_valid(const cJSON *object,
                                  const char *const *allowed_keys,
                                  size_t allowed_count)
{
    if (!cJSON_IsObject(object)) {
        return false;
    }
    for (const cJSON *item = object->child; item != NULL; item = item->next) {
        bool allowed = false;
        for (size_t i = 0; i < allowed_count; ++i) {
            if (item->string != NULL &&
                strcmp(item->string, allowed_keys[i]) == 0) {
                allowed = true;
                break;
            }
        }
        if (!allowed) {
            return false;
        }
        for (const cJSON *previous = object->child; previous != item;
             previous = previous->next) {
            if (previous->string != NULL && item->string != NULL &&
                strcmp(previous->string, item->string) == 0) {
                return false;
            }
        }
    }
    return true;
}

static bool status_is_valid(const cJSON *item)
{
    static const char *const values[] = {
        "ok", "stale", "auth_required", "rate_limited", "error",
    };
    return string_is_one_of(item, values, sizeof(values) / sizeof(values[0]));
}

static bool source_is_valid(const cJSON *item)
{
    static const char *const values[] = {
        "official_api", "vendor_client_protocol", "derived", "manual",
        "demo",
    };
    return string_is_one_of(item, values, sizeof(values) / sizeof(values[0]));
}

static bool optional_text(const cJSON *object, const char *key, size_t maximum)
{
    const cJSON *item = cJSON_GetObjectItemCaseSensitive(object, key);
    return item == NULL || string_is_valid(item, maximum);
}

static bool decimal_text_is_valid(const cJSON *item)
{
    if (!string_is_valid(item, 64)) return false;
    const char *text = item->valuestring;
    bool dot = false;
    for (size_t i = 0; text[i] != '\0'; ++i) {
        if (text[i] == '.' && !dot && i > 0 && text[i + 1] != '\0') dot = true;
        else if (text[i] < '0' || text[i] > '9') return false;
    }
    return true;
}

/* v2 允许有界扩展，同时拒绝重复键和无效字段。v1 保持原有字段限制。 */
static bool tree_is_valid(const cJSON *item, unsigned depth, size_t *nodes)
{
    if (item == NULL || depth > 8 || ++*nodes > 4096) return false;
    if (cJSON_IsString(item) && (item->valuestring == NULL || strlen(item->valuestring) > 256 ||
        !utf8_is_valid((const unsigned char *)item->valuestring, strlen(item->valuestring)))) return false;
    if (cJSON_IsNumber(item) && !isfinite(item->valuedouble)) return false;
    for (const cJSON *child = item->child; child != NULL; child = child->next) {
        if (cJSON_IsObject(item)) {
            if (child->string == NULL || strlen(child->string) == 0 || strlen(child->string) > 64) return false;
            for (const cJSON *previous = item->child; previous != child; previous = previous->next) {
                if (strcmp(previous->string, child->string) == 0) return false;
            }
        }
        if (!tree_is_valid(child, depth + 1, nodes)) return false;
    }
    return true;
}

static bool display_is_valid(const cJSON *display)
{
    if (!cJSON_IsObject(display) || !string_is_valid(cJSON_GetObjectItemCaseSensitive(display, "valueText"), 64) ||
        !optional_text(display, "kind", 24) || !optional_text(display, "role", 24) ||
        !optional_text(display, "statusText", 24) || !optional_text(display, "tone", 24) ||
        !optional_text(display, "groupTitle", 48)) return false;
    const cJSON *overview = cJSON_GetObjectItemCaseSensitive(display, "overview");
    if (overview != NULL && !cJSON_IsBool(overview)) return false;
    const cJSON *amount = cJSON_GetObjectItemCaseSensitive(display, "amount");
    if (amount != NULL && !decimal_text_is_valid(amount)) return false;
    const cJSON *currency = cJSON_GetObjectItemCaseSensitive(display, "currency");
    if (currency != NULL) {
        if (amount == NULL || !string_is_valid(currency, 3) || strlen(currency->valuestring) != 3) return false;
        for (unsigned i = 0; i < 3; ++i) if (currency->valuestring[i] < 'A' || currency->valuestring[i] > 'Z') return false;
    }
    return true;
}

static bool quota_window_is_valid(const cJSON *window, uint16_t schema)
{
    static const char *const allowed_keys[] = {
        "windowId", "label", "windowKind", "used", "limit", "remaining",
        "unit", "percentRemainingBp", "resetAt", "status", "exceeded",
    };
    if (!cJSON_IsObject(window) || (schema == 1 && !object_keys_are_valid(window, allowed_keys,
                               sizeof(allowed_keys) / sizeof(allowed_keys[0])))) {
        return false;
    }

    if (!identifier_is_valid(cJSON_GetObjectItemCaseSensitive(window,
                                                               "windowId")) ||
        !string_is_valid(cJSON_GetObjectItemCaseSensitive(window, "label"),
                         48) ||
        !string_is_valid(cJSON_GetObjectItemCaseSensitive(window,
                                                          "windowKind"),
                         24) ||
        !string_is_valid(cJSON_GetObjectItemCaseSensitive(window, "unit"),
                         16) ||
        !status_is_valid(cJSON_GetObjectItemCaseSensitive(window, "status"))) {
        return false;
    }

    const cJSON *used = cJSON_GetObjectItemCaseSensitive(window, "used");
    const cJSON *limit = cJSON_GetObjectItemCaseSensitive(window, "limit");
    const cJSON *remaining = cJSON_GetObjectItemCaseSensitive(window,
                                                               "remaining");
    const cJSON *percent = cJSON_GetObjectItemCaseSensitive(
        window, "percentRemainingBp");
    const cJSON *display = cJSON_GetObjectItemCaseSensitive(window, "display");
    if (schema >= 2) {
        const cJSON *pool = cJSON_GetObjectItemCaseSensitive(window, "poolId");
        const cJSON *blocking = cJSON_GetObjectItemCaseSensitive(window, "isBlocking");
        const cJSON *unlimited = cJSON_GetObjectItemCaseSensitive(window, "isUnlimited");
        if ((pool != NULL && !identifier_is_valid(pool)) ||
            (blocking != NULL && !cJSON_IsBool(blocking)) ||
            (unlimited != NULL && !cJSON_IsBool(unlimited)) ||
            (display != NULL && !display_is_valid(display))) return false;
    }
    if (used == NULL && remaining == NULL && percent == NULL &&
        !(schema >= 2 && (display != NULL || cJSON_IsTrue(cJSON_GetObjectItemCaseSensitive(window, "isUnlimited"))))) {
        return false;
    }
    if ((used != NULL && !number_is_integer_in_range(used, 9.223372e18)) ||
        (limit != NULL && !number_is_integer_in_range(limit, 9.223372e18)) ||
        (remaining != NULL &&
         !number_is_integer_in_range(remaining, 9.223372e18)) ||
        (percent != NULL && !number_is_integer_in_range(percent, 10000))) {
        return false;
    }

    const cJSON *reset = cJSON_GetObjectItemCaseSensitive(window, "resetAt");
    if (reset != NULL && !number_is_integer_in_range(reset, UINT32_MAX)) {
        return false;
    }
    const cJSON *exceeded = cJSON_GetObjectItemCaseSensitive(window,
                                                              "exceeded");
    return exceeded == NULL || cJSON_IsBool(exceeded);
}

static bool subscription_is_valid(const cJSON *subscription, uint16_t schema)
{
    static const char *const allowed_keys[] = {
        "providerId", "accountId", "name", "status", "source",
        "lastUpdatedAt", "message", "limits",
    };
    if (!cJSON_IsObject(subscription) || (schema == 1 && !object_keys_are_valid(subscription, allowed_keys,
                               sizeof(allowed_keys) / sizeof(allowed_keys[0])))) {
        return false;
    }

    if (!identifier_is_valid(cJSON_GetObjectItemCaseSensitive(subscription,
                                                               "providerId")) ||
        !identifier_is_valid(cJSON_GetObjectItemCaseSensitive(subscription,
                                                               "accountId")) ||
        !string_is_valid(cJSON_GetObjectItemCaseSensitive(subscription, "name"),
                         48) ||
        !status_is_valid(cJSON_GetObjectItemCaseSensitive(subscription,
                                                           "status")) ||
        !(schema == 1 ? source_is_valid(cJSON_GetObjectItemCaseSensitive(subscription, "source")) :
          string_is_valid(cJSON_GetObjectItemCaseSensitive(subscription, "source"), 32)) ||
        !number_is_integer_in_range(
            cJSON_GetObjectItemCaseSensitive(subscription, "lastUpdatedAt"),
            UINT32_MAX)) {
        return false;
    }

    const cJSON *message = cJSON_GetObjectItemCaseSensitive(subscription,
                                                             "message");
    if (message != NULL &&
        (!cJSON_IsString(message) || message->valuestring == NULL ||
         strlen(message->valuestring) > 96)) {
        return false;
    }
    const cJSON *omitted = cJSON_GetObjectItemCaseSensitive(subscription, "omittedWindows");
    if (schema >= 2 && omitted != NULL && !number_is_integer_in_range(omitted, UINT16_MAX)) return false;
    const cJSON *limits = cJSON_GetObjectItemCaseSensitive(subscription,
                                                            "limits");
    if (!cJSON_IsArray(limits) || cJSON_GetArraySize(limits) > 8) {
        return false;
    }
    const cJSON *window = NULL;
    cJSON_ArrayForEach(window, limits) {
        if (!quota_window_is_valid(window, schema)) {
            return false;
        }
    }
    return true;
}

static bool snapshot_root_is_valid(const cJSON *root, uint16_t expected_schema)
{
    static const char *const allowed_keys[] = {
        "schemaVersion", "snapshotId", "generatedAt", "subscriptions",
    };
    const cJSON *schema = cJSON_GetObjectItemCaseSensitive(root,
                                                           "schemaVersion");
    size_t nodes = 0;
    bool valid = cJSON_IsObject(root) && number_is_integer_in_range(schema, AI_USAGE_SCHEMA_VERSION) &&
        schema->valuedouble >= 1 && tree_is_valid(root, 0, &nodes);
    if (valid && schema->valuedouble == 1) valid = object_keys_are_valid(
        root, allowed_keys, sizeof(allowed_keys) / sizeof(allowed_keys[0]));
    if (valid && expected_schema != 0) valid = schema->valuedouble == expected_schema;
    const cJSON *snapshot_id = cJSON_GetObjectItemCaseSensitive(root,
                                                                 "snapshotId");
    const cJSON *generated_at = cJSON_GetObjectItemCaseSensitive(root,
                                                                  "generatedAt");
    const cJSON *subscriptions = cJSON_GetObjectItemCaseSensitive(
        root, "subscriptions");
    valid = valid && number_is_integer_in_range(snapshot_id, UINT32_MAX) &&
            number_is_integer_in_range(generated_at, UINT32_MAX) &&
            cJSON_IsArray(subscriptions) &&
            cJSON_GetArraySize(subscriptions) <= 16;

    if (!valid) return false;
    const cJSON *subscription;
    cJSON_ArrayForEach(subscription, subscriptions) {
        if (!subscription_is_valid(subscription, (uint16_t)schema->valuedouble)) return false;
    }
    return true;
}

bool ai_usage_snapshot_validate(const uint8_t *payload, size_t payload_length,
                                uint32_t expected_snapshot_id, uint32_t *parsed_snapshot_id,
                                uint16_t expected_schema)
{
    cJSON *root = parse_snapshot_json(payload, payload_length);
    bool valid = snapshot_root_is_valid(root, expected_schema);
    if (valid) {
        uint32_t id = (uint32_t)cJSON_GetObjectItemCaseSensitive(root, "snapshotId")->valuedouble;
        valid = expected_snapshot_id == UINT32_MAX || id == expected_snapshot_id;
        if (valid && parsed_snapshot_id != NULL) *parsed_snapshot_id = id;
    }
    cJSON_Delete(root);
    return valid;
}

ai_usage_snapshot_result_t ai_usage_document_parse(const uint8_t *payload, size_t length,
                                                    uint16_t expected_schema,
                                                    ai_usage_document_t **out)
{
    *out = NULL;
    cJSON *root = parse_snapshot_json(payload, length);
    if (!snapshot_root_is_valid(root, expected_schema)) {
        cJSON_Delete(root);
        return AI_USAGE_SNAPSHOT_INVALID;
    }
    *out = decode_snapshot_root(root);
    return *out != NULL ? AI_USAGE_SNAPSHOT_OK : AI_USAGE_SNAPSHOT_NO_MEMORY;
}

ai_usage_document_t *ai_usage_document_decode(const uint8_t *payload, size_t length)
{
    ai_usage_document_t *document;
    ai_usage_document_parse(payload, length, 0, &document);
    return document;
}

uint32_t ai_usage_snapshot_crc32(const uint8_t *payload, size_t length)
{
    uint32_t crc = UINT32_MAX;
    for (size_t i = 0; i < length; ++i) {
        crc ^= payload[i];
        for (unsigned bit = 0; bit < 8; ++bit) {
            uint32_t mask = (uint32_t)-(int32_t)(crc & 1);
            crc = (crc >> 1) ^ (0xEDB88320U & mask);
        }
    }
    return crc ^ UINT32_MAX;
}

const ai_usage_snapshot_t *ai_usage_document_view(const ai_usage_document_t *document)
{
    return document == NULL ? NULL : &document->view;
}
