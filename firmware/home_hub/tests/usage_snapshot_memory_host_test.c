#include <assert.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "esp_heap_caps.h"
#include "ai_usage_snapshot.h"

static size_t allocation_count;
static size_t fail_at = SIZE_MAX;

static bool allow_allocation(uint32_t caps)
{
    /* 快照文档不得占用 Wi-Fi 和 DMA 使用的内部堆。 */
    assert(caps == (MALLOC_CAP_SPIRAM | MALLOC_CAP_8BIT));
    return allocation_count++ != fail_at;
}

void *heap_caps_malloc(size_t size, uint32_t caps)
{
    return allow_allocation(caps) ? malloc(size) : NULL;
}

void *heap_caps_calloc(size_t count, size_t size, uint32_t caps)
{
    return allow_allocation(caps) ? calloc(count, size) : NULL;
}

int main(int argc, char **argv)
{
    assert(argc == 2);
    FILE *file = fopen(argv[1], "rb");
    assert(file != NULL && fseek(file, 0, SEEK_END) == 0);
    long length = ftell(file);
    assert(length > 0);
    rewind(file);
    uint8_t *payload = malloc((size_t)length);
    assert(payload != NULL && fread(payload, 1, (size_t)length, file) == (size_t)length);
    fclose(file);

    ai_usage_snapshot_init_allocator();
    ai_usage_document_t *saved = ai_usage_document_decode(payload, (size_t)length);
    assert(saved != NULL);
    size_t allocations_per_decode = allocation_count;
    assert(allocations_per_decode > 100); /* 包括 cJSON 节点。 */
    const ai_usage_snapshot_t *view = ai_usage_document_view(saved);
    uint32_t saved_id = view->snapshot_id;
    assert(view->subscription_count != 0 && view->subscriptions[0].name != NULL);

    /* 逐个模拟解析和模型构建的分配失败，检查旧文档仍然有效。 */
    for (size_t failure = 0; failure < allocations_per_decode; ++failure) {
        allocation_count = 0;
        fail_at = failure;
        ai_usage_document_t *replacement = ai_usage_document_decode(payload, (size_t)length);
        assert(replacement == NULL);
        assert(view->snapshot_id == saved_id && strlen(view->subscriptions[0].name) > 0);
    }
    fail_at = SIZE_MAX;
    ai_usage_document_t *replacement = ai_usage_document_decode(payload, (size_t)length);
    assert(replacement != NULL);
    ai_usage_document_destroy(replacement);
    ai_usage_document_destroy(saved);
    free(payload);

    printf("PASS: PSRAM-only snapshot allocations; %zu allocation failures preserve the saved document and allow retry\n", allocations_per_decode);
    return 0;
}
