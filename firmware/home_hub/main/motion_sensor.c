#include "motion_sensor.h"

#include "bsp/esp-bsp.h"
#include "driver/i2c_master.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/task.h"

/* QMI8658 register definitions verified against the SensorLib driver bundled
 * in Waveshare's ESP32-S3-Touch-AMOLED-2.16 official examples. */
#define QMI_WHO_AM_I        0x00
#define QMI_CTRL1           0x02
#define QMI_CTRL2           0x03
#define QMI_CTRL5           0x06
#define QMI_CTRL7           0x08
#define QMI_STATUS0         0x2E
#define QMI_ACCEL_X_L       0x35
#define QMI_RESET_RESULT    0x4D
#define QMI_RESET           0x60
#define QMI_TIMEOUT_MS      20

static const char *TAG = "motion";
static i2c_master_dev_handle_t s_device;
static bool s_available;
static bool s_enabled;

static esp_err_t read_registers(uint8_t reg, uint8_t *data, size_t length)
{
    return i2c_master_transmit_receive(s_device, &reg, 1, data, length,
                                       QMI_TIMEOUT_MS);
}

static esp_err_t write_register(uint8_t reg, uint8_t value)
{
    uint8_t packet[] = {reg, value};
    return i2c_master_transmit(s_device, packet, sizeof(packet), QMI_TIMEOUT_MS);
}

bool motion_sensor_available(void)
{
    return s_available;
}

esp_err_t motion_sensor_set_enabled(bool enabled)
{
    if (!s_available) {
        return ESP_ERR_INVALID_STATE;
    }
    /* Asynchronous polling, data-ready interrupt output disabled, gyro off.
     * The accelerometer is also disabled while rotation is locked/asleep. */
    esp_err_t result = write_register(QMI_CTRL7, enabled ? 0x21 : 0x20);
    if (result == ESP_OK) {
        s_enabled = enabled;
    }
    return result;
}

esp_err_t motion_sensor_init(void)
{
    if (s_available) {
        return ESP_OK;
    }
    const uint8_t addresses[] = {0x6B, 0x6A};
    esp_err_t result = ESP_ERR_NOT_FOUND;
    uint8_t address = 0;
    for (size_t i = 0; i < sizeof(addresses); ++i) {
        if (i2c_master_probe(bsp_i2c_get_handle(), addresses[i],
                             QMI_TIMEOUT_MS) != ESP_OK) {
            continue;
        }
        i2c_device_config_t config = {
            .dev_addr_length = I2C_ADDR_BIT_LEN_7,
            .device_address = addresses[i],
            .scl_speed_hz = 400000,
        };
        result = i2c_master_bus_add_device(bsp_i2c_get_handle(), &config,
                                           &s_device);
        if (result != ESP_OK) {
            return result;
        }
        uint8_t id = 0;
        result = read_registers(QMI_WHO_AM_I, &id, 1);
        if (result == ESP_OK && id == 0x05) {
            address = addresses[i];
            break;
        }
        i2c_master_bus_rm_device(s_device);
        s_device = NULL;
        result = ESP_ERR_NOT_FOUND;
    }
    if (s_device == NULL) {
        return result;
    }

    result = write_register(QMI_RESET, 0xB0);
    if (result != ESP_OK) {
        goto fail;
    }
    vTaskDelay(pdMS_TO_TICKS(20));
    uint8_t reset_result = 0;
    result = read_registers(QMI_RESET_RESULT, &reset_result, 1);
    if (result != ESP_OK || reset_result != 0x80) {
        result = result == ESP_OK ? ESP_ERR_INVALID_RESPONSE : result;
        goto fail;
    }
    /* Auto-increment, little endian; +/-2 g, 31.25 Hz; acceleration LPF.
     * CTRL7 is left disabled until the screen's saved preference is applied. */
    const uint8_t setup[][2] = {
        {QMI_CTRL1, 0x40}, {QMI_CTRL7, 0x20},
        {QMI_CTRL2, 0x08}, {QMI_CTRL5, 0x01},
    };
    for (size_t i = 0; i < sizeof(setup) / sizeof(setup[0]); ++i) {
        result = write_register(setup[i][0], setup[i][1]);
        if (result != ESP_OK) {
            goto fail;
        }
    }
    s_available = true;
    s_enabled = false;
    ESP_LOGI(TAG, "QMI8658 detected at 0x%02x; accelerometer +/-2g, 31.25Hz",
             address);
    return ESP_OK;

fail:
    i2c_master_bus_rm_device(s_device);
    s_device = NULL;
    return result;
}

esp_err_t motion_sensor_read(motion_acceleration_t *sample)
{
    if (sample == NULL) {
        return ESP_ERR_INVALID_ARG;
    }
    if (!s_available || !s_enabled) {
        return ESP_ERR_INVALID_STATE;
    }
    uint8_t status = 0;
    esp_err_t result = read_registers(QMI_STATUS0, &status, 1);
    if (result != ESP_OK) {
        return result;
    }
    if ((status & 0x01) == 0) {
        return ESP_ERR_NOT_FINISHED;
    }
    uint8_t data[6];
    result = read_registers(QMI_ACCEL_X_L, data, sizeof(data));
    if (result == ESP_OK) {
        sample->x = (int16_t)((uint16_t)data[1] << 8 | data[0]) / 16384.0f;
        sample->y = (int16_t)((uint16_t)data[3] << 8 | data[2]) / 16384.0f;
        sample->z = (int16_t)((uint16_t)data[5] << 8 | data[4]) / 16384.0f;
    }
    return result;
}
