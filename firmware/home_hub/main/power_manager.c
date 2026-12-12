#include "power_manager.h"

#include <string.h>

#include "bsp/esp-bsp.h"
#include "driver/i2c_master.h"
#include "esp_log.h"
#include "freertos/FreeRTOS.h"
#include "freertos/semphr.h"

#define AXP2101_ADDRESS              0x34
#define AXP2101_STATUS1              0x00
#define AXP2101_STATUS2              0x01
#define AXP2101_CHIP_ID              0x03
#define AXP2101_EXPECTED_CHIP_ID     0x4A
#define AXP2101_PWROFF_EN           0x22
#define AXP2101_POWER_KEY_TIMING    0x27
#define AXP2101_LONG_PRESS_MASK     0x03
#define AXP2101_LONG_PRESS_OFF      0x02
#define AXP2101_KEY_TIMING_MASK     0x0F
#define AXP2101_KEY_OFF_6S_ON_1S    0x06
#define AXP2101_ADC_CHANNEL_CTRL     0x30
#define AXP2101_BATTERY_VOLTAGE_H    0x34
#define AXP2101_BATTERY_PERCENT      0xA4
#define AXP2101_I2C_TIMEOUT_MS       100

static const char *TAG = "power";
static i2c_master_dev_handle_t s_device;
static SemaphoreHandle_t s_lock;
static power_status_t s_status;

static esp_err_t read_registers(uint8_t reg, uint8_t *value, size_t length)
{
    return i2c_master_transmit_receive(s_device, &reg, 1, value, length,
                                       AXP2101_I2C_TIMEOUT_MS);
}

static esp_err_t write_register(uint8_t reg, uint8_t value)
{
    uint8_t packet[2] = {reg, value};
    return i2c_master_transmit(s_device, packet, sizeof(packet),
                               AXP2101_I2C_TIMEOUT_MS);
}

static esp_err_t update_register_verified(uint8_t reg, uint8_t mask,
                                           uint8_t bits)
{
    uint8_t value = 0;
    esp_err_t result = read_registers(reg, &value, 1);
    if (result != ESP_OK) {
        return result;
    }
    uint8_t next = (value & (uint8_t)~mask) | (bits & mask);
    if (next != value) {
        result = write_register(reg, next);
        if (result != ESP_OK) {
            return result;
        }
    }
    result = read_registers(reg, &value, 1);
    if (result != ESP_OK) {
        return result;
    }
    return (value & mask) == (bits & mask) ? ESP_OK : ESP_ERR_INVALID_RESPONSE;
}

static esp_err_t configure_power_key(void)
{
    /* AXP2101 datasheet: REG27[3:2]=01 selects 6 s power-off and
     * REG27[1:0]=10 selects 1 s power-on. Preserve the IRQ pulse timing.
     * Configure the timer before enabling the hardware power-off source. */
    esp_err_t result = update_register_verified(
        AXP2101_POWER_KEY_TIMING, AXP2101_KEY_TIMING_MASK,
        AXP2101_KEY_OFF_6S_ON_1S);
    if (result != ESP_OK) {
        return result;
    }
    /* REG22[1] enables PWRON long-press; bit 0=0 selects power-off.
     * Leave thermal protection and all other power settings untouched.
     * The PMU handles the hold even while ESP32/LVGL are sleeping. */
    result = update_register_verified(AXP2101_PWROFF_EN,
                                      AXP2101_LONG_PRESS_MASK,
                                      AXP2101_LONG_PRESS_OFF);
    if (result == ESP_OK) {
        ESP_LOGI(TAG, "PWR key verified: hold 6s to power off, 1s to power on");
    }
    return result;
}

static bool status_changed(const power_status_t *left,
                           const power_status_t *right)
{
    return left->available != right->available ||
           left->battery_present != right->battery_present ||
           left->usb_present != right->usb_present ||
           left->charging != right->charging ||
           left->charge_complete != right->charge_complete ||
           left->percent != right->percent ||
           left->voltage_mv != right->voltage_mv;
}

esp_err_t power_manager_refresh(void)
{
    if (s_device == NULL || s_lock == NULL) {
        return ESP_ERR_INVALID_STATE;
    }

    uint8_t registers[2] = {0};
    esp_err_t result = read_registers(AXP2101_STATUS1, registers,
                                      sizeof(registers));
    if (result != ESP_OK) {
        return result;
    }

    power_status_t next = {
        .available = true,
        .battery_present = (registers[0] & (1U << 3)) != 0,
        .usb_present = (registers[0] & (1U << 5)) != 0 &&
                       (registers[1] & (1U << 3)) == 0,
        .charging = (registers[1] >> 5) == 0x01,
        .charge_complete = (registers[1] & 0x07U) == 0x04,
    };

    if (next.battery_present) {
        uint8_t percent = 0;
        if (read_registers(AXP2101_BATTERY_PERCENT, &percent, 1) == ESP_OK) {
            next.percent = percent <= 100 ? percent : 100;
        }
        uint8_t voltage[2] = {0};
        if (read_registers(AXP2101_BATTERY_VOLTAGE_H, voltage,
                           sizeof(voltage)) == ESP_OK) {
            next.voltage_mv = (uint16_t)(((voltage[0] & 0x1FU) << 8) |
                                         voltage[1]);
        }
    }

    xSemaphoreTake(s_lock, portMAX_DELAY);
    next.generation = s_status.generation;
    if (status_changed(&next, &s_status)) {
        ++next.generation;
    }
    s_status = next;
    xSemaphoreGive(s_lock);
    return ESP_OK;
}

esp_err_t power_manager_init(void)
{
    if (s_device != NULL) {
        return ESP_OK;
    }
    s_lock = xSemaphoreCreateMutex();
    if (s_lock == NULL) {
        return ESP_ERR_NO_MEM;
    }

    i2c_device_config_t config = {
        .dev_addr_length = I2C_ADDR_BIT_LEN_7,
        .device_address = AXP2101_ADDRESS,
        .scl_speed_hz = 400000,
    };
    esp_err_t result = i2c_master_bus_add_device(bsp_i2c_get_handle(), &config,
                                                  &s_device);
    if (result != ESP_OK) {
        return result;
    }

    uint8_t chip_id = 0;
    result = read_registers(AXP2101_CHIP_ID, &chip_id, 1);
    if (result != ESP_OK || chip_id != AXP2101_EXPECTED_CHIP_ID) {
        ESP_LOGW(TAG, "AXP2101 not detected (id=0x%02x, result=%s)",
                 chip_id, esp_err_to_name(result));
        return result == ESP_OK ? ESP_ERR_NOT_FOUND : result;
    }

    result = configure_power_key();
    if (result != ESP_OK) {
        ESP_LOGE(TAG, "PWR key configuration failed: %s", esp_err_to_name(result));
        return result;
    }

    /* Enable only the battery-voltage ADC channel. This does not alter any
     * charger, regulator, or power-path setting. */
    uint8_t adc_control = 0;
    if (read_registers(AXP2101_ADC_CHANNEL_CTRL, &adc_control, 1) == ESP_OK &&
        (adc_control & 0x01U) == 0) {
        (void)write_register(AXP2101_ADC_CHANNEL_CTRL, adc_control | 0x01U);
    }

    result = power_manager_refresh();
    if (result == ESP_OK) {
        power_status_t status;
        power_manager_get_status(&status);
        ESP_LOGI(TAG, "Battery: present=%d usb=%d charging=%d level=%u%% voltage=%umV",
                 status.battery_present, status.usb_present, status.charging,
                 status.percent, status.voltage_mv);
    }
    return result;
}

void power_manager_get_status(power_status_t *status)
{
    if (status == NULL) {
        return;
    }
    if (s_lock == NULL) {
        memset(status, 0, sizeof(*status));
        return;
    }
    xSemaphoreTake(s_lock, portMAX_DELAY);
    *status = s_status;
    xSemaphoreGive(s_lock);
}
