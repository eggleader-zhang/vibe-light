/* 由 home_hub/tools/generate_cjk_fonts.py 生成，请勿手动修改。 */
#pragma once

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
