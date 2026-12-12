#pragma once

#include <stdbool.h>
#include "esp_err.h"

typedef struct {
    float x, y, z;
} motion_acceleration_t;

/* Uses the BSP's existing I2C bus. Called serially by the screen manager. */
esp_err_t motion_sensor_init(void);
bool motion_sensor_available(void);
esp_err_t motion_sensor_set_enabled(bool enabled);
/* ESP_ERR_NOT_FINISHED means no new accelerometer sample yet. */
esp_err_t motion_sensor_read(motion_acceleration_t *sample);
