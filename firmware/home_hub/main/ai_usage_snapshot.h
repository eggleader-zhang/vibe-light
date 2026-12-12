#pragma once

#include "ai_usage_model.h"

typedef struct ai_usage_document ai_usage_document_t;

#define AI_USAGE_SCHEMA_VERSION 2
#define AI_USAGE_MAX_SNAPSHOT_BYTES (64 * 1024)

typedef enum {
    AI_USAGE_SNAPSHOT_OK,
    AI_USAGE_SNAPSHOT_INVALID,
    AI_USAGE_SNAPSHOT_NO_MEMORY,
} ai_usage_snapshot_result_t;

/* 启动时设置一次 cJSON 的全局分配器，解析开始后保持不变。 */
void ai_usage_snapshot_init_allocator(void);

/* expected_schema 为零时接受两个版本，用于读取历史快照。 */
bool ai_usage_snapshot_validate(const uint8_t *payload, size_t length,
                                uint32_t expected_id, uint32_t *parsed_id,
                                uint16_t expected_schema);
ai_usage_snapshot_result_t ai_usage_document_parse(const uint8_t *payload, size_t length,
                                                    uint16_t expected_schema,
                                                    ai_usage_document_t **out);
ai_usage_document_t *ai_usage_document_decode(const uint8_t *payload, size_t length);
const ai_usage_snapshot_t *ai_usage_document_view(const ai_usage_document_t *document);
void ai_usage_document_destroy(ai_usage_document_t *document);
uint32_t ai_usage_snapshot_crc32(const uint8_t *payload, size_t length);
