#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "esp_err.h"

typedef enum {
    SCREEN_MANAGER_ACTIVE,
    SCREEN_MANAGER_LOCKED,
    SCREEN_MANAGER_OFF,
} screen_manager_state_t;

esp_err_t screen_manager_init(void);

uint8_t screen_manager_get_brightness(void);
esp_err_t screen_manager_preview_brightness(uint8_t brightness);
esp_err_t screen_manager_set_brightness(uint8_t brightness);

uint32_t screen_manager_get_timeout_seconds(void);
esp_err_t screen_manager_set_timeout_seconds(uint32_t timeout_seconds);

bool screen_manager_get_auto_rotate(void);
bool screen_manager_rotation_available(void);
/* UI-thread API: disabling locks and saves the current orientation. */
esp_err_t screen_manager_set_auto_rotate(bool enabled);

screen_manager_state_t screen_manager_get_state(void);
void screen_manager_note_activity(void);
bool screen_manager_active_timeout_due(void);
bool screen_manager_locked_timeout_due(void);
esp_err_t screen_manager_lock(void);
esp_err_t screen_manager_wake(void);
void screen_manager_unlock(void);
