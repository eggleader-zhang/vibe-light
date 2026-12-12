#include <assert.h>
#include <stdio.h>
#include <string.h>

#include "cjk_fonts.h"

enum { WIDTH = 420, HEIGHT = 160, LEFT = 8, FIRST_ROW = 8, ROW_GAP = 30 };
static LV_ATTRIBUTE_MEM_ALIGN uint16_t s_pixels[HEIGHT][WIDTH];

static void check_cmap(const lv_font_t *font)
{
    const lv_font_fmt_txt_dsc_t *data = font->dsc;
    assert(data->bpp == 4 && data->bitmap_format == LV_FONT_FMT_TXT_PLAIN);
    assert(data->cmap_num == 1 && data->stride == 1);
    const lv_font_fmt_txt_cmap_t *cmap = data->cmaps;
    assert(cmap->type == LV_FONT_FMT_TXT_CMAP_SPARSE_TINY && cmap->glyph_id_start == 1);
    assert(data->glyph_dsc[0].adv_w == 0 && data->glyph_dsc[0].box_w == 0 && data->glyph_dsc[0].box_h == 0);
    unsigned hanzi = 0;
    uint32_t previous = 0;
    uint32_t offset = 0;
    for (uint16_t index = 0; index < cmap->list_length; ++index) {
        uint32_t codepoint = cmap->range_start + cmap->unicode_list[index];
        assert(codepoint > previous && cmap->unicode_list[index] < cmap->range_length);
        previous = codepoint;
        hanzi += codepoint >= 0x4e00 && codepoint <= 0x9fff;

        lv_font_glyph_dsc_t glyph;
        assert(lv_font_get_glyph_dsc(font, &glyph, codepoint, 0));
        assert(glyph.resolved_font == font && !glyph.is_placeholder && glyph.gid.index == 1u + index);
        assert(glyph.adv_w > 0 && glyph.box_w > 0 && glyph.box_h > 0);
        assert(glyph.format == LV_FONT_GLYPH_FORMAT_A4);
        assert(glyph.stride == (glyph.box_w + 1u) / 2);
        const uint8_t *bitmap = lv_font_get_glyph_static_bitmap(&glyph);
        assert(bitmap == data->glyph_bitmap + offset);
        bool visible = false;
        uint32_t bitmap_size = (uint32_t)glyph.stride * glyph.box_h;
        for (uint32_t byte = 0; byte < bitmap_size; ++byte) {
            visible |= bitmap[byte] != 0;
        }
        assert(visible);
        offset += bitmap_size;
    }
    assert(hanzi == 3755);
    assert(cmap->list_length > hanzi);
    lv_font_glyph_dsc_t glyph;
    assert(!lv_font_get_glyph_dsc(font, &glyph, 0x1f600, 0));
    assert(!lv_font_get_glyph_dsc(font, &glyph, 0x4e02, 0));
}

static void check_mixed_font(const lv_font_t *font, const lv_font_t *latin, const lv_font_t *cjk)
{
    const uint32_t chinese[] = {0x7ea2, 0x7eff, 0x706f, 0x8c03, 0x7814, 0x4e00, 0xff0c, 0x3002, 0x3010, 0xff1f, 0x00b7};
    const uint32_t ascii[] = {'M', 'a', 'c', 'B', 'k', '0', '9'};
    assert(font->fallback == cjk && font->dsc == latin->dsc);
    assert(font->line_height - font->base_line >= cjk->line_height - cjk->base_line);
    assert(font->base_line >= cjk->base_line);
    lv_font_glyph_dsc_t glyph;
    for (size_t i = 0; i < sizeof(chinese) / sizeof(chinese[0]); ++i) {
        assert(lv_font_get_glyph_dsc(font, &glyph, chinese[i], 0));
        assert(glyph.resolved_font == cjk && !glyph.is_placeholder);
        assert(glyph.adv_w > 0 && glyph.box_w > 0 && glyph.box_h > 0);
    }
    for (size_t i = 0; i < sizeof(ascii) / sizeof(ascii[0]); ++i) {
        lv_font_glyph_dsc_t original;
        assert(lv_font_get_glyph_dsc(font, &glyph, ascii[i], 0));
        assert(lv_font_get_glyph_dsc(latin, &original, ascii[i], 0));
        assert(glyph.resolved_font == font && !glyph.is_placeholder);
        assert(glyph.box_w == original.box_w && glyph.box_h == original.box_h && glyph.adv_w == original.adv_w);
    }
}

static void flush(lv_display_t *display, const lv_area_t *area, uint8_t *pixels)
{
    (void)area;
    (void)pixels;
    lv_display_flush_ready(display);
}

static size_t ink_in(int32_t x1, int32_t y1, int32_t x2, int32_t y2)
{
    assert(x1 >= 0 && y1 >= 0 && x2 <= WIDTH && y2 <= HEIGHT && x1 < x2 && y1 < y2);
    size_t ink = 0;
    for (int32_t y = y1; y < y2; ++y) {
        for (int32_t x = x1; x < x2; ++x) {
            ink += s_pixels[y][x] != 0;
        }
    }
    return ink;
}

static int32_t text_end(const char *text, const lv_font_t *font)
{
    lv_point_t size;
    lv_text_get_size(&size, text, font, 0, 0, WIDTH, LV_TEXT_FLAG_EXPAND);
    return LEFT + size.x;
}

int main(void)
{
    lv_init();
    check_cmap(&vibe_cjk_16);
    check_cmap(&vibe_cjk_20);

    const lv_font_t *fonts[] = {home_hub_font_14(), home_hub_font_16(), home_hub_font_18(),
                                home_hub_font_20(), home_hub_font_22()};
    const lv_font_t *latin[] = {&lv_font_montserrat_14, &lv_font_montserrat_16, &lv_font_montserrat_18,
                                &lv_font_montserrat_20, &lv_font_montserrat_22};
    lv_display_t *display = lv_display_create(WIDTH, HEIGHT);
    lv_display_set_color_format(display, LV_COLOR_FORMAT_RGB565);
    lv_display_set_buffers(display, s_pixels, NULL, sizeof(s_pixels), LV_DISPLAY_RENDER_MODE_DIRECT);
    lv_display_set_flush_cb(display, flush);
    lv_obj_t *screen = lv_screen_active();
    lv_obj_remove_style_all(screen);
    lv_obj_set_style_bg_color(screen, lv_color_black(), 0);
    lv_obj_set_style_bg_opa(screen, LV_OPA_COVER, 0);

    const char prefix[] = "MacBook Pro · ";
    const char before_punctuation[] = "MacBook Pro · 红绿灯调研（你好）";
    const char mixed[] = "MacBook Pro · 红绿灯调研（你好）！？";
    for (size_t i = 0; i < sizeof(fonts) / sizeof(fonts[0]); ++i) {
        check_mixed_font(fonts[i], latin[i], i < 3 ? &vibe_cjk_16 : &vibe_cjk_20);
        lv_obj_t *label = lv_label_create(screen);
        lv_obj_set_pos(label, LEFT, FIRST_ROW + (int32_t)i * ROW_GAP);
        lv_obj_set_style_text_font(label, fonts[i], 0);
        lv_obj_set_style_text_color(label, lv_color_white(), 0);
        lv_label_set_text(label, mixed);
    }
    lv_refr_now(display);

    /* 分别检查每行的拉丁字母、汉字和末尾标点所在区域。 */
    for (size_t i = 0; i < sizeof(fonts) / sizeof(fonts[0]); ++i) {
        int32_t y1 = FIRST_ROW + (int32_t)i * ROW_GAP;
        int32_t y2 = y1 + lv_font_get_line_height(fonts[i]);
        int32_t chinese = text_end(prefix, fonts[i]);
        int32_t punctuation = text_end(before_punctuation, fonts[i]);
        int32_t end = text_end(mixed, fonts[i]);
        assert(ink_in(LEFT, y1, chinese - 20, y2) > 40);
        assert(ink_in(chinese, y1, punctuation, y2) > 100);
        assert(ink_in(punctuation, y1, end, y2) > 10);
    }
    assert(ink_in(0, 0, WIDTH, FIRST_ROW) == 0);
    lv_display_delete(display);
    lv_deinit();
    puts("LVGL CJK font lookup and mixed-script rendering: PASS");
    return 0;
}
