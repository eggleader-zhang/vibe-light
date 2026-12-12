#include "ai_usage_store.h"
#include "ai_usage_memory.h"
#include "ai_usage_snapshot.h"
#include "ai_usage_presentation.h"
#include "esp_timer.h"

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

#include "esp_log.h"
#include "esp_spiffs.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"
#include "nvs.h"

#define STORE_BASE_PATH     "/storage"
#define STORE_LEGACY_PATH   STORE_BASE_PATH "/ai_usage.json"
#define STORE_SLOT_0_PATH   STORE_BASE_PATH "/ai_usage.0"
#define STORE_SLOT_1_PATH   STORE_BASE_PATH "/ai_usage.1"
#define STORE_NVS_NAMESPACE "ai_usage"

static const char *TAG = "ai_usage_store";
static SemaphoreHandle_t s_lock;
static StaticSemaphore_t s_writer_storage;
static SemaphoreHandle_t s_writer;
static ai_usage_store_metadata_t s_metadata;
static ai_usage_clock_t s_clock;

static ai_usage_document_t *s_runtime_snapshot;
static const char *const s_slot_paths[] = {
    STORE_SLOT_0_PATH,
    STORE_SLOT_1_PATH,
};
static uint8_t s_active_slot = UINT8_MAX;

typedef struct {
    uint8_t slot;
    uint32_t snapshot_id;
    uint32_t payload_length;
    uint32_t crc32;
} persisted_metadata_t;

static void runtime_snapshot_replace(ai_usage_document_t *replacement,
                                     uint32_t snapshot_id,
                                     uint32_t payload_length, uint32_t crc32, bool live)
{
    xSemaphoreTake(s_lock, portMAX_DELAY);
    ai_usage_document_t *previous = s_runtime_snapshot;
    s_runtime_snapshot = replacement;
    s_metadata.available = true;
    s_metadata.snapshot_id = snapshot_id;
    s_metadata.payload_length = payload_length;
    s_metadata.crc32 = crc32;
    if (live) ai_usage_clock_anchor(&s_clock, ai_usage_document_view(replacement)->generated_at,
                                    (uint64_t)esp_timer_get_time() / 1000);
    xSemaphoreGive(s_lock);
    ai_usage_document_destroy(previous);
}

static esp_err_t metadata_save_to_nvs(uint8_t slot, uint32_t snapshot_id,
                                      uint32_t payload_length, uint32_t crc32)
{
    nvs_handle_t handle = 0;
    esp_err_t result = nvs_open(STORE_NVS_NAMESPACE, NVS_READWRITE, &handle);
    if (result == ESP_OK) {
        result = nvs_set_u8(handle, "slot", slot);
    }
    if (result == ESP_OK) {
        result = nvs_set_u32(handle, "snapshot", snapshot_id);
    }
    if (result == ESP_OK) {
        result = nvs_set_u32(handle, "length", payload_length);
    }
    if (result == ESP_OK) {
        result = nvs_set_u32(handle, "crc32", crc32);
    }
    if (result == ESP_OK) {
        result = nvs_commit(handle);
    }
    if (result != ESP_OK) {
        ESP_LOGW(TAG, "Could not persist metadata in NVS: %s",
                 esp_err_to_name(result));
    }
    if (handle != 0) {
        nvs_close(handle);
    }
    return result;
}

static bool metadata_load_from_nvs(persisted_metadata_t *metadata)
{
    nvs_handle_t handle = 0;
    esp_err_t result = nvs_open(STORE_NVS_NAMESPACE, NVS_READONLY, &handle);
    if (result == ESP_OK) {
        result = nvs_get_u8(handle, "slot", &metadata->slot);
    }
    if (result == ESP_OK) {
        result = nvs_get_u32(handle, "snapshot", &metadata->snapshot_id);
    }
    if (result == ESP_OK) {
        result = nvs_get_u32(handle, "length", &metadata->payload_length);
    }
    if (result == ESP_OK) {
        result = nvs_get_u32(handle, "crc32", &metadata->crc32);
    }
    if (handle != 0) {
        nvs_close(handle);
    }
    return result == ESP_OK && metadata->slot < 2;
}

static bool recover_snapshot_file(const char *path, uint8_t slot,
                                  const persisted_metadata_t *expected)
{
    FILE *file = fopen(path, "rb");
    if (file == NULL) {
        return false;
    }
    if (fseek(file, 0, SEEK_END) != 0) {
        fclose(file);
        return false;
    }
    long file_length = ftell(file);
    rewind(file);
    if (file_length <= 0 || file_length > AI_USAGE_MAX_SNAPSHOT_BYTES) {
        ESP_LOGW(TAG, "Saved snapshot has invalid length: %ld", file_length);
        fclose(file);
        return false;
    }

    uint8_t *payload = ai_usage_data_malloc((size_t)file_length);
    if (payload == NULL) {
        fclose(file);
        return false;
    }
    size_t read_length = fread(payload, 1, (size_t)file_length, file);
    fclose(file);
    uint32_t crc32 = ai_usage_snapshot_crc32(payload, read_length);
    ai_usage_document_t *runtime = read_length == (size_t)file_length
        ? ai_usage_document_decode(payload, read_length) : NULL;
    free(payload);
    if (runtime == NULL) {
        ESP_LOGW(TAG, "Saved AI Usage snapshot failed validation");
        return false;
    }
    uint32_t snapshot_id = ai_usage_document_view(runtime)->snapshot_id;
    if (expected != NULL &&
        (snapshot_id != expected->snapshot_id ||
         read_length != expected->payload_length || crc32 != expected->crc32)) {
        ESP_LOGW(TAG, "Saved snapshot does not match committed metadata");
        ai_usage_document_destroy(runtime);
        return false;
    }

    runtime_snapshot_replace(runtime, snapshot_id, (uint32_t)read_length,
                             crc32, false);
    s_active_slot = slot;
    if (slot < 2 && expected == NULL) {
        metadata_save_to_nvs(slot, snapshot_id, (uint32_t)read_length, crc32);
    }
    ESP_LOGI(TAG,
             "Recovered snapshot=%" PRIu32 ", bytes=%u, crc=%08" PRIx32
             ", slot=%s",
             snapshot_id, (unsigned)read_length, crc32,
             slot < 2 ? (slot == 0 ? "0" : "1") : "legacy");
    return true;
}

static void recover_existing_snapshot(void)
{
    persisted_metadata_t metadata = {0};
    if (metadata_load_from_nvs(&metadata)) {
        if (recover_snapshot_file(s_slot_paths[metadata.slot], metadata.slot,
                                  &metadata)) {
            return;
        }
        uint8_t fallback_slot = metadata.slot == 0 ? 1 : 0;
        if (recover_snapshot_file(s_slot_paths[fallback_slot], fallback_slot,
                                  NULL)) {
            return;
        }
    } else {
        for (uint8_t slot = 0; slot < 2; ++slot) {
            if (recover_snapshot_file(s_slot_paths[slot], slot, NULL)) {
                return;
            }
        }
    }

    if (!recover_snapshot_file(STORE_LEGACY_PATH, UINT8_MAX, NULL)) {
        ESP_LOGI(TAG, "No saved AI Usage snapshot");
    }
}

esp_err_t ai_usage_store_init(void)
{
    ai_usage_snapshot_init_allocator();
    s_lock = xSemaphoreCreateMutex();
    if (s_lock == NULL) {
        return ESP_ERR_NO_MEM;
    }

    esp_vfs_spiffs_conf_t config = {
        .base_path = STORE_BASE_PATH,
        .partition_label = "storage",
        .max_files = 4,
        .format_if_mount_failed = true,
    };
    esp_err_t result = esp_vfs_spiffs_register(&config);
    if (result != ESP_OK) {
        ESP_LOGE(TAG, "SPIFFS mount failed: %s", esp_err_to_name(result));
        return result;
    }

    size_t total = 0;
    size_t used = 0;
    result = esp_spiffs_info("storage", &total, &used);
    if (result != ESP_OK) {
        return result;
    }
    ESP_LOGI(TAG, "SPIFFS ready: total=%u, used=%u", (unsigned)total,
             (unsigned)used);
    recover_existing_snapshot();
    s_writer = xSemaphoreCreateMutexStatic(&s_writer_storage);
    return ESP_OK;
}

void ai_usage_store_get_metadata(ai_usage_store_metadata_t *metadata)
{
    if (metadata == NULL || s_lock == NULL) {
        return;
    }
    xSemaphoreTake(s_lock, portMAX_DELAY);
    *metadata = s_metadata;
    xSemaphoreGive(s_lock);
}

const ai_usage_snapshot_t *ai_usage_store_snapshot_acquire(void)
{
    if (s_lock == NULL) {
        return NULL;
    }
    xSemaphoreTake(s_lock, portMAX_DELAY);
    if (s_runtime_snapshot == NULL) {
        xSemaphoreGive(s_lock);
        return NULL;
    }
    return ai_usage_document_view(s_runtime_snapshot);
}

void ai_usage_store_snapshot_release(void)
{
    if (s_lock != NULL) {
        xSemaphoreGive(s_lock);
    }
}

static bool write_slot(uint8_t slot, const uint8_t *payload, size_t length)
{
    FILE *file = fopen(s_slot_paths[slot], "wb");
    if (file == NULL) {
        ESP_LOGE(TAG, "Could not open snapshot slot %u", slot);
        return false;
    }
    bool saved = fwrite(payload, 1, length, file) == length &&
                 fflush(file) == 0 && fsync(fileno(file)) == 0;
    if (fclose(file) != 0) {
        saved = false;
    }
    if (!saved) {
        ESP_LOGE(TAG, "Could not write snapshot slot %u", slot);
    }
    return saved;
}

ai_usage_store_status_t ai_usage_store_commit(const uint8_t *payload, size_t payload_length,
                                             uint32_t crc32, uint16_t expected_schema)
{
    if (payload == NULL || payload_length == 0 || payload_length > AI_USAGE_MAX_SNAPSHOT_BYTES) {
        return AI_USAGE_STORE_INVALID_LENGTH;
    }
    if (ai_usage_snapshot_crc32(payload, payload_length) != crc32) return AI_USAGE_STORE_CRC_MISMATCH;
    if (s_writer == NULL) return AI_USAGE_STORE_STORAGE_ERROR;

    ai_usage_document_t *runtime;
    ai_usage_snapshot_result_t parsed = ai_usage_document_parse(payload, payload_length,
                                                               expected_schema, &runtime);
    if (parsed == AI_USAGE_SNAPSHOT_INVALID) return AI_USAGE_STORE_PARSE_ERROR;
    if (parsed != AI_USAGE_SNAPSHOT_OK) return AI_USAGE_STORE_STORAGE_ERROR;
    const ai_usage_snapshot_t *snapshot = ai_usage_document_view(runtime);
    uint32_t snapshot_id = snapshot->snapshot_id;

    /* 串行写入备用槽。刷写 SPIFFS/NVS 时界面仍可读取当前快照。 */
    xSemaphoreTake(s_writer, portMAX_DELAY);
    xSemaphoreTake(s_lock, portMAX_DELAY);
    bool duplicate = s_metadata.available && s_metadata.snapshot_id == snapshot_id &&
        s_metadata.payload_length == payload_length && s_metadata.crc32 == crc32;
    if (duplicate && !s_clock.valid) {
        ai_usage_clock_anchor(&s_clock, snapshot->generated_at, (uint64_t)esp_timer_get_time() / 1000);
    }
    xSemaphoreGive(s_lock);
    if (duplicate) {
        xSemaphoreGive(s_writer);
        ai_usage_document_destroy(runtime);
        return AI_USAGE_STORE_ALREADY_COMMITTED;
    }

    uint8_t target_slot = s_active_slot == 0 ? 1 : 0;
    if (!write_slot(target_slot, payload, payload_length) ||
        metadata_save_to_nvs(target_slot, snapshot_id, (uint32_t)payload_length, crc32) != ESP_OK) {
        xSemaphoreGive(s_writer);
        ai_usage_document_destroy(runtime);
        return AI_USAGE_STORE_STORAGE_ERROR;
    }
    s_active_slot = target_slot;
    runtime_snapshot_replace(runtime, snapshot_id, (uint32_t)payload_length,
                             crc32, true);
    unlink(STORE_LEGACY_PATH);
    xSemaphoreGive(s_writer);
    ESP_LOGI(TAG,
             "Committed snapshot=%" PRIu32 ", bytes=%u, crc=%08" PRIx32
             ", slot=%u",
             snapshot_id, (unsigned)payload_length, crc32, target_slot);
    return AI_USAGE_STORE_COMMITTED;
}

bool ai_usage_store_current_time(uint32_t *epoch_seconds)
{
    if (s_lock == NULL || epoch_seconds == NULL) return false;
    xSemaphoreTake(s_lock, portMAX_DELAY);
    bool valid = ai_usage_clock_now(&s_clock, (uint64_t)esp_timer_get_time() / 1000, epoch_seconds);
    xSemaphoreGive(s_lock);
    return valid;
}
