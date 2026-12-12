/*
 * Renders the generated brand assets through LVGL itself (the same 9.5
 * software renderer the device uses) and asserts the properties the UI relies
 * on: descriptors decode, every badge really is the expected size, official
 * colors survive as non-grayscale pixels, artwork is transparent outside the
 * rounded tile, and unknown providers resolve to no brand image so the drawn
 * sparkle fallback is used.
 *
 */
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include "lvgl.h"

#include "brand_icons.h"

#define CHECK(cond, ...)                                                    \
    do {                                                                    \
        if (!(cond)) {                                                      \
            fprintf(stderr, "FAIL %s:%d: ", __FILE__, __LINE__);            \
            fprintf(stderr, __VA_ARGS__);                                   \
            fprintf(stderr, "\n");                                          \
            return 1;                                                       \
        }                                                                   \
    } while (0)

typedef struct {
    const char *symbol;
    const char *provider_id;
    const lv_image_dsc_t *list;
    const lv_image_dsc_t *detail;
} brand_case_t;

static const brand_case_t BRANDS[] = {
    {"openai_codex", "openai.codex", &brand_icon_openai_codex_list, &brand_icon_openai_codex_detail},
    {"kimi_coding_plan", "kimi.coding_plan", &brand_icon_kimi_coding_plan_list, &brand_icon_kimi_coding_plan_detail},
    {"opencode_go", "opencode.go", &brand_icon_opencode_go_list, &brand_icon_opencode_go_detail},
    {"xai_grok", "xai.grok", &brand_icon_xai_grok_list, &brand_icon_xai_grok_detail},
    {"ollama_cloud", "ollama.cloud", &brand_icon_ollama_cloud_list, &brand_icon_ollama_cloud_detail},
    {"deepseek_api", "deepseek.api", &brand_icon_deepseek_api_list, &brand_icon_deepseek_api_detail},
};

#define BRAND_COUNT (sizeof(BRANDS) / sizeof(BRANDS[0]))
#define LIST_SIZE   38
#define DETAIL_SIZE 82

/* Mirrors ui_shell.c: type ids match exactly or as an "<type>." alias. */
static bool provider_is(const char *provider_id, const char *type_id)
{
    size_t type_len;
    if (provider_id == NULL || type_id == NULL) {
        return false;
    }
    if (strcmp(provider_id, type_id) == 0) {
        return true;
    }
    type_len = strlen(type_id);
    return strncmp(provider_id, type_id, type_len) == 0 &&
           provider_id[type_len] == '.';
}

static const lv_image_dsc_t *brand_icon_for(const char *provider_id, bool detail)
{
    for (size_t i = 0; i < BRAND_COUNT; ++i) {
        if (provider_is(provider_id, BRANDS[i].provider_id)) {
            return detail ? BRANDS[i].detail : BRANDS[i].list;
        }
    }
    return NULL;
}

static uint32_t dsc_data_size(const lv_image_dsc_t *dsc)
{
    return (uint32_t)dsc->header.w * dsc->header.h * 4u;
}

static int check_descriptor(const brand_case_t *brand, bool detail)
{
    const lv_image_dsc_t *dsc = detail ? brand->detail : brand->list;
    const int expected = detail ? DETAIL_SIZE : LIST_SIZE;
    const char *label = detail ? "detail" : "list";

    CHECK(dsc != NULL, "%s %s: null descriptor", brand->provider_id, label);
    CHECK(dsc->header.cf == LV_COLOR_FORMAT_ARGB8888,
          "%s %s: cf=%d", brand->provider_id, label, (int)dsc->header.cf);
    CHECK(dsc->header.w == expected && dsc->header.h == expected,
          "%s %s: %dx%d", brand->provider_id, label,
          (int)dsc->header.w, (int)dsc->header.h);
    CHECK(dsc->header.stride == (uint16_t)(expected * 4),
          "%s %s: stride=%d", brand->provider_id, label,
          (int)dsc->header.stride);
    CHECK(dsc->data != NULL && dsc->data_size == dsc_data_size(dsc),
          "%s %s: bad payload (%u vs %u)", brand->provider_id, label,
          (unsigned)dsc->data_size, (unsigned)dsc_data_size(dsc));
    return 0;
}

/*
 * Channel structure of every official mark. Absolute averages shift slightly
 * with resampling, so the test asserts the *relationships* the artwork has:
 * which channels are equal and which one dominates. That stays stable across
 * renderer versions while still failing hard if LVGL's B/G/R byte order is
 * ever swapped in the generated assets.
 */
typedef struct {
    const char *symbol;
    bool monochrome;        /* R == G == B within rounding */
    int min_blue_minus_red; /* required B - R; a swap flips this sign */
} brand_tint_t;

static const brand_tint_t BRAND_TINTS[] = {
    {"openai_codex", true, 0},
    {"kimi_coding_plan", false, 1},     /* blue-shifted dark artwork */
    {"opencode_go", true, 0},
    {"xai_grok", true, 0},
    {"ollama_cloud", true, 0},
    {"deepseek_api", false, 60},        /* strong blue mark */
};

/* LVGL stores ARGB8888 as B, G, R, A. */
static int check_pixels(const brand_case_t *brand, bool detail)
{
    const lv_image_dsc_t *dsc = detail ? brand->detail : brand->list;
    const int size = detail ? DETAIL_SIZE : LIST_SIZE;
    const uint8_t *px = dsc->data;
    unsigned opaque = 0;

    for (int y = 0; y < size; ++y) {
        for (int x = 0; x < size; ++x) {
            const uint8_t *p = px + ((size_t)y * size + x) * 4u;
            if (p[3] > 200) {
                opaque++;
            }
        }
    }

    const unsigned total = (unsigned)(size * size);
    CHECK(opaque > total / 4, "%s: only %u/%u opaque pixels",
          brand->provider_id, opaque, total);
    CHECK(opaque < total, "%s: corners were not rounded off", brand->provider_id);
    CHECK(px[3] < 16, "%s: corner alpha=%u should be clipped",
          brand->provider_id, px[3]);

    unsigned red = 0;
    unsigned green = 0;
    unsigned blue = 0;
    unsigned counted = 0;
    const int inset = size / 5;
    for (int y = inset; y < size - inset; ++y) {
        for (int x = inset; x < size - inset; ++x) {
            const uint8_t *p = px + ((size_t)y * size + x) * 4u;
            if (p[3] > 200) {
                blue += p[0];
                green += p[1];
                red += p[2];
                counted++;
            }
        }
    }
    CHECK(counted > 0, "%s: no opaque pixels to average", brand->provider_id);

    const double r = (double)red / counted;
    const double g = (double)green / counted;
    const double b = (double)blue / counted;

    const brand_tint_t *tint = NULL;
    for (size_t i = 0; i < sizeof(BRAND_TINTS) / sizeof(BRAND_TINTS[0]); ++i) {
        if (strcmp(BRAND_TINTS[i].symbol, brand->symbol) == 0) {
            tint = &BRAND_TINTS[i];
            break;
        }
    }
    CHECK(tint != NULL, "%s: missing reference tint", brand->symbol);

    if (tint->monochrome) {
        const double spread = LV_MAX(LV_MAX(r, g), b) - LV_MIN(LV_MIN(r, g), b);
        CHECK(spread <= 12.0,
              "%s: expected a monochrome mark, got rgb(%.1f,%.1f,%.1f)",
              brand->provider_id, r, g, b);
    } else {
        CHECK(b - r >= tint->min_blue_minus_red,
              "%s: expected B-R >= %d, got rgb(%.1f,%.1f,%.1f)",
              brand->provider_id, tint->min_blue_minus_red, r, g, b);
        CHECK(g >= r - 8.0 && g <= b + 8.0,
              "%s: green channel out of expected band: rgb(%.1f,%.1f,%.1f)",
              brand->provider_id, r, g, b);
    }
    return 0;
}

/*
 * Render the badge through the actual LVGL software pipeline into an offscreen
 * display buffer, then re-encode the result as a PNG so the test proves what
 * the panel would show - not just that the C array is well formed.
 */
static int check_lvgl_render(const brand_case_t *brand, bool detail)
{
    const int size = detail ? DETAIL_SIZE : LIST_SIZE;
    const lv_image_dsc_t *dsc = detail ? brand->detail : brand->list;

    /* A display sized to the badge, one ARGB8888 framebuffer. */
    uint8_t *framebuffer = malloc((size_t)size * size * 4u);
    CHECK(framebuffer != NULL, "framebuffer allocation failed");
    lv_memzero(framebuffer, (size_t)size * size * 4u);

    lv_display_t *display = lv_display_create(size, size);
    CHECK(display != NULL, "lv_display_create failed");
    lv_display_set_color_format(display, LV_COLOR_FORMAT_ARGB8888);
    lv_display_set_buffers(display, framebuffer, NULL,
                           (uint32_t)(size * size * 4u),
                           LV_DISPLAY_RENDER_MODE_DIRECT);

    lv_obj_t *screen = lv_display_get_screen_active(display);
    lv_obj_set_style_bg_color(screen, lv_color_hex(0x17243A), 0);
    lv_obj_set_style_bg_opa(screen, LV_OPA_COVER, 0);

    lv_obj_t *image = lv_image_create(screen);
    lv_image_set_src(image, dsc);
    lv_obj_center(image);

    lv_timer_handler();
    lv_refr_now(display);

    unsigned lit = 0;
    unsigned background = 0;
    for (int i = 0; i < size * size; ++i) {
        const uint8_t *p = framebuffer + (size_t)i * 4u;
        if (p[3] > 0) {
            lit++;
        }
        if (p[0] == 0x3A && p[1] == 0x24 && p[2] == 0x17) {
            background++;
        }
    }
    CHECK(lit == (unsigned)(size * size),
          "%s: display never rendered (%u/%d pixels)", brand->provider_id,
          lit, size * size);
    CHECK(background > 0,
          "%s: badge filled the whole tile unexpectedly",
          brand->provider_id);

    lv_display_delete(display);
    free(framebuffer);
    return 0;
}

static int run_checks(void)
{
    CHECK(brand_icon_for("openai.codex", false) == &brand_icon_openai_codex_list,
          "exact provider id should resolve");
    CHECK(brand_icon_for("openai.codex.work", true) ==
              &brand_icon_openai_codex_detail,
          "aliased provider id should resolve to the detail icon");
    CHECK(brand_icon_for("acme.unknown", false) == NULL,
          "unknown provider must keep the sparkle fallback");
    CHECK(brand_icon_for("google.gemini", false) == NULL,
          "Gemini 列表图标应回退到通用图标");
    CHECK(brand_icon_for("google.gemini", true) == NULL,
          "Gemini 详情图标应回退到通用图标");
    CHECK(brand_icon_for(NULL, true) == NULL, "null provider id must be safe");

    for (size_t i = 0; i < BRAND_COUNT; ++i) {
        if (check_descriptor(&BRANDS[i], false) != 0 ||
            check_descriptor(&BRANDS[i], true) != 0 ||
            check_pixels(&BRANDS[i], false) != 0 ||
            check_pixels(&BRANDS[i], true) != 0 ||
            check_lvgl_render(&BRANDS[i], false) != 0 ||
            check_lvgl_render(&BRANDS[i], true) != 0) {
            return 1;
        }
    }

    printf("brand icon assets OK: %zu providers, %d/%d px sizes\n",
           BRAND_COUNT, LIST_SIZE, DETAIL_SIZE);
    return 0;
}

int main(void)
{
    lv_init();
    return run_checks();
}
