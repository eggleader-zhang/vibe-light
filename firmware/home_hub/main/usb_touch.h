#pragma once
#include "lvgl.h"

enum { USB_TOUCH_PREFIX = 0x1d, USB_TOUCH_PAYLOAD = 15 };

/* Install under the display lock. Only LVGL's normal input timer dispatches
 * remote samples to widgets. */
void usb_touch_init(lv_indev_t *touch);
bool usb_touch_available(void);
const char *usb_touch_submit(const char *payload);
