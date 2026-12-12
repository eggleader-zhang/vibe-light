#pragma once

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#include "esp_err.h"

#include "ai_usage_model.h"

typedef enum {
    AI_USAGE_STORE_COMMITTED,
    AI_USAGE_STORE_ALREADY_COMMITTED,
    AI_USAGE_STORE_INVALID_LENGTH,
    AI_USAGE_STORE_CRC_MISMATCH,
    AI_USAGE_STORE_PARSE_ERROR,
    AI_USAGE_STORE_STORAGE_ERROR,
} ai_usage_store_status_t;

typedef struct {
    bool available;
    uint32_t snapshot_id;
    uint32_t payload_length;
    uint32_t crc32;
} ai_usage_store_metadata_t;

esp_err_t ai_usage_store_init(void);
void ai_usage_store_get_metadata(ai_usage_store_metadata_t *metadata);
/* 返回只读快照。非空时持有读锁，调用方用完后必须释放。 */
const ai_usage_snapshot_t *ai_usage_store_snapshot_acquire(void);
void ai_usage_store_snapshot_release(void);
/* 冷启动后直到收到云端快照才有时间锚点。 */
bool ai_usage_store_current_time(uint32_t *epoch_seconds);
/* 提交前验证 CRC 和完整文档，从文档提取快照 ID 与版本。 */
ai_usage_store_status_t ai_usage_store_commit(const uint8_t *payload, size_t payload_length,
                                             uint32_t crc32, uint16_t expected_schema);
