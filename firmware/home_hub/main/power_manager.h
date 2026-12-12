#pragma once

#include <stdbool.h>
#include <stdint.h>

#include "esp_err.h"

typedef struct {
    bool available;
    bool battery_present;
    bool usb_present;
    bool charging;
    bool charge_complete;
    uint8_t percent;
    uint16_t voltage_mv;
    uint32_t generation;
} power_status_t;

esp_err_t power_manager_init(void);
esp_err_t power_manager_refresh(void);
void power_manager_get_status(power_status_t *status);
