#pragma once
#include <stdbool.h>
#include <stdint.h>
#include "lvgl.h"

void usb_screen_start(void);
void usb_screen_tile(const lv_area_t *area, const void *pixels, bool last);
void usb_screen_panel_power(bool on);
