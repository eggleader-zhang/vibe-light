#pragma once
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include "esp_rom_crc.h"
#include "mbedtls/base64.h"

// The control bytes are outside both text consoles. Data records are independent
// base64 lines so logs may share the endpoint. Pixels are panel-order RGB565.
enum { SCREEN_FULL = 0x1e, SCREEN_NEXT = 0x1f };
typedef bool (*screen_write_line_t)(const char *, size_t);
typedef struct {
    screen_write_line_t write_line;
    uint8_t data[288];
    size_t used;
} screen_output_t;

static inline bool screen_flush(screen_output_t *out)
{
    if (!out->used) return true;
    unsigned char line[392] = "@D ";
    size_t n;
    if (mbedtls_base64_encode(line + 3, sizeof(line) - 4, &n, out->data, out->used) != 0)
        return false;
    line[3 + n] = '\n';
    out->used = 0;
    return out->write_line((const char *)line, n + 4);
}

static inline bool screen_append(screen_output_t *out, const void *data, size_t size)
{
    const uint8_t *src = (const uint8_t *)data;
    while (size) {
        size_t n = sizeof(out->data) - out->used;
        if (n > size) n = size;
        memcpy(out->data + out->used, src, n);
        out->used += n;
        if (out->used == sizeof(out->data) && !screen_flush(out)) return false;
        src += n;
        size -= n;
    }
    return true;
}

static inline bool screen_send_frame(screen_write_line_t write_line,
                                     const char *device, const uint16_t *pixels,
                                     unsigned width, unsigned height, uint32_t generation)
{
    char line[80];
    int len = snprintf(line, sizeof(line), "\n@SC1 FRAME %s %u %u %lu\n",
                       device, width, height, (unsigned long)generation);
    if (!write_line(line, (size_t)len)) return false;
    screen_output_t out = {write_line, {0}, 0};
    const size_t count = (size_t)width * height;
    for (size_t i = 0; i < count;) {
        size_t start = i++;
        bool repeat = i < count && pixels[i] == pixels[start];
        if (repeat) {
            while (i < count && i - start < 128 && pixels[i] == pixels[start]) ++i;
        } else {
            while (i < count && i - start < 128 &&
                   (i + 1 == count || pixels[i] != pixels[i + 1])) ++i;
        }
        size_t n = i - start;
        uint8_t control = (uint8_t)((repeat ? 0x80 : 0) | (n - 1));
        if (!screen_append(&out, &control, 1) ||
            !screen_append(&out, pixels + start, repeat ? 2 : n * 2)) return false;
    }
    if (!screen_flush(&out)) return false;
    uint32_t crc = esp_rom_crc32_le(0, (const uint8_t *)pixels, count * 2);
    len = snprintf(line, sizeof(line), "@SC1 END %lu %08lx\n",
                   (unsigned long)generation, (unsigned long)crc);
    return write_line(line, (size_t)len);
}

static inline bool screen_send_same(screen_write_line_t write_line, uint32_t generation)
{
    char line[40];
    int len = snprintf(line, sizeof(line), "\n@SC1 SAME %lu\n", (unsigned long)generation);
    return write_line(line, (size_t)len);
}
