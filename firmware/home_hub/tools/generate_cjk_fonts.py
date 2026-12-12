#!/usr/bin/env python3
"""使用 Pillow 和 macOS 系统字体生成 LVGL 9 的常用中文字库。"""

import argparse
from pathlib import Path

from PIL import Image, ImageFont


FONTS = (
    (Path("/System/Library/Fonts/Hiragino Sans GB.ttc"), 0),
    (Path("/System/Library/Fonts/STHeiti Medium.ttc"), 1),
)
PUNCTUATION = "·—–…、。，！？；：“”‘’（）【】《》〈〉〔〕「」『』－～•￥"
OPACITY = [(opacity * 15 + 127) // 255 for opacity in range(256)]
ASSETS = Path(__file__).resolve().parents[1] / "main" / "assets"
NOTICE = "/* 由 home_hub/tools/generate_cjk_fonts.py 生成，请勿手动修改。 */\n"


def character_set():
    hanzi = {
        ord(bytes((area, position)).decode("gb2312"))
        for area in range(0xB0, 0xD8)
        for position in range(0xA1, 0xFF)
        if area != 0xD7 or position < 0xFA
    }
    if len(hanzi) != 3755:
        raise ValueError(f"GB2312 一级汉字数量错误：{len(hanzi)}")
    return sorted(hanzi | set(map(ord, PUNCTUATION)))


def rasterize(font, character):
    mask, (offset_x, offset_y) = font.getmask2(character, mode="L", anchor="ls")
    if 0 in mask.size:
        return None
    image = Image.frombytes("L", mask.size, bytes(mask)).point(OPACITY)
    box = image.getbbox()
    if box is None:
        return None
    left, top, right, bottom = box
    width = right - left
    height = bottom - top
    pixels = image.crop(box).tobytes()
    bitmap = bytearray()
    # LVGL 4bpp 的高半字节在前，奇数宽度的每行末尾填充四位。
    for start in range(0, len(pixels), width):
        row = pixels[start : start + width]
        bitmap.extend(
            (row[x] << 4) | (row[x + 1] if x + 1 < width else 0)
            for x in range(0, width, 2)
        )

    # Pillow 的 ls 锚点以基线为 y=0，LVGL 记录字形底边到基线的距离。
    advance = int(font.getlength(character) * 16 + 0.5)
    return bytes(bitmap), (advance, width, height, offset_x + left, -(offset_y + bottom))


def values(stream, items, columns, digits):
    for start in range(0, len(items), columns):
        stream.write("    " + ", ".join(f"0x{n:0{digits}x}" for n in items[start : start + columns]) + ",\n")


def write_font(stream, font_path, font_index, size, codepoints):
    font = ImageFont.truetype(str(font_path), size, index=font_index, layout_engine=ImageFont.Layout.BASIC)
    missing = rasterize(font, "\U0010ffff")
    bitmap = bytearray()
    glyphs = []
    ascent, descent = font.getmetrics()
    for codepoint in codepoints:
        raster = rasterize(font, chr(codepoint))
        if raster is None or raster == missing:
            raise ValueError(f"{font.getname()} 缺少 U+{codepoint:04X}，请指定覆盖该字符的字体")
        pixels, (advance, width, height, x, y) = raster
        if not (0 < advance < 4096 and 0 < width < 256 and 0 < height < 256
                and -128 <= x < 128 and -128 <= y < 128):
            raise ValueError(f"U+{codepoint:04X} 超出 LVGL 紧凑字形描述符的范围")
        glyphs.append((len(bitmap), advance, width, height, x, y))
        bitmap.extend(pixels)
        ascent = max(ascent, height + y)
        descent = max(descent, -y)

    if len(bitmap) > 1 << 20:
        raise ValueError(f"{size}px 字形位图超过 LVGL 紧凑描述符的 1 MiB 限制")

    stream.write(f"static const uint8_t bitmap_{size}[] = {{\n")
    values(stream, bitmap, 16, 2)
    stream.write(f"}};\n\nstatic const lv_font_fmt_txt_glyph_dsc_t glyphs_{size}[] = {{\n")
    stream.write("    {0}, /* 字形 ID 0 为 LVGL 保留项。 */\n")
    for index, advance, width, height, x, y in glyphs:
        stream.write(f"    {{.bitmap_index = {index}, .adv_w = {advance}, .box_w = {width}, "
                     f".box_h = {height}, .ofs_x = {x}, .ofs_y = {y}}},\n")
    stream.write(f"""}};

static const lv_font_fmt_txt_dsc_t font_data_{size} = {{
    .glyph_bitmap = bitmap_{size},
    .glyph_dsc = glyphs_{size},
    .cmaps = cjk_cmap,
    .cmap_num = 1,
    .bpp = 4,
    .bitmap_format = LV_FONT_FMT_TXT_PLAIN,
    .stride = 1,
}};

const lv_font_t vibe_cjk_{size} = {{
    .get_glyph_dsc = lv_font_get_glyph_dsc_fmt_txt,
    .get_glyph_bitmap = lv_font_get_bitmap_fmt_txt,
    .line_height = {ascent + descent},
    .base_line = {descent},
    .static_bitmap = 1,
    .dsc = &font_data_{size},
}};

""")
    print(f"{size}px：位图 {len(bitmap):,} 字节，含紧凑描述符约 {len(bitmap) + (len(glyphs) + 1) * 8:,} 字节")
    return len(bitmap) + (len(glyphs) + 1) * 8


def write_header():
    (ASSETS / "cjk_fonts.h").write_text(NOTICE + """#pragma once

#include "lvgl.h"

#ifdef __cplusplus
extern "C" {
#endif

extern const lv_font_t vibe_cjk_16;
extern const lv_font_t vibe_cjk_20;

/* 在 LVGL 界面线程调用，首次使用时初始化对应的混排字体。 */
const lv_font_t *home_hub_font_14(void);
const lv_font_t *home_hub_font_16(void);
const lv_font_t *home_hub_font_18(void);
const lv_font_t *home_hub_font_20(void);
#if LV_FONT_MONTSERRAT_22
const lv_font_t *home_hub_font_22(void);
#endif

#ifdef __cplusplus
}
#endif
""", encoding="utf-8")


def write_source(font_path, font_index, codepoints):
    start, end = codepoints[0], codepoints[-1]
    if end - start >= 65535:
        raise ValueError("字符范围超出 LVGL 单个稀疏映射的范围")

    destination = ASSETS / "cjk_fonts.c"
    temporary = destination.with_suffix(".c.tmp")
    try:
        with temporary.open("w", encoding="utf-8", newline="\n") as stream:
            stream.write(NOTICE + '#include "cjk_fonts.h"\n\n')
            stream.write("static const uint16_t unicode_offsets[] = {\n")
            values(stream, [point - start for point in codepoints], 12, 4)
            stream.write(f"""}};

static const lv_font_fmt_txt_cmap_t cjk_cmap[] = {{
    {{
        .range_start = 0x{start:04x},
        .range_length = {end - start + 1},
        .glyph_id_start = 1,
        .unicode_list = unicode_offsets,
        .list_length = sizeof(unicode_offsets) / sizeof(unicode_offsets[0]),
        .type = LV_FONT_FMT_TXT_CMAP_SPARSE_TINY,
    }},
}};

""")
            total = sum(write_font(stream, font_path, font_index, size, codepoints) for size in (16, 20))
            stream.write("""static const lv_font_t *with_fallback(lv_font_t *font, const lv_font_t *latin,
                                      const lv_font_t *cjk)
{
    if (font->fallback == NULL) {
        *font = *latin;
        font->fallback = cjk;
        /* 共用基线，并为较高的中文笔画及下沉标点预留空间。 */
        int32_t ascent = latin->line_height - latin->base_line;
        int32_t cjk_ascent = cjk->line_height - cjk->base_line;
        font->base_line = LV_MAX(latin->base_line, cjk->base_line);
        font->line_height = LV_MAX(ascent, cjk_ascent) + font->base_line;
    }
    return font;
}

""")
            for size, fallback in ((14, 16), (16, 16), (18, 16), (20, 20), (22, 20)):
                if size == 22:
                    stream.write("#if LV_FONT_MONTSERRAT_22\n")
                stream.write(f"""const lv_font_t *home_hub_font_{size}(void)
{{
    static lv_font_t font;
    return with_fallback(&font, &lv_font_montserrat_{size}, &vibe_cjk_{fallback});
}}
""")
                stream.write("#endif\n" if size == 22 else "\n")
        temporary.replace(destination)
    finally:
        temporary.unlink(missing_ok=True)
    print(f"双字号共约 {total + 2 * len(codepoints):,} 字节（含共用字符映射）")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--font", type=Path, help="覆盖默认系统字体路径")
    parser.add_argument("--index", type=int, help="TTC 集合中的字面索引，从 0 开始")
    args = parser.parse_args()
    default = next(((path, index) for path, index in FONTS if path.is_file()), None)
    if args.font is None and default is None:
        parser.error("找不到 macOS 系统黑体，请用 --font 指定字体")
    path, index = (args.font, dict(FONTS).get(args.font, 0)) if args.font else default
    if args.index is not None:
        index = args.index
    codepoints = character_set()
    print(f"{path.name} 索引 {index}：3755 个一级汉字 + {len(codepoints) - 3755} 个标点")
    try:
        write_source(path, index, codepoints)
        write_header()
    except (OSError, ValueError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
