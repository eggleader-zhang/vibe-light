#pragma once
#include "cJSON.h"
#include "esp_err.h"
#include "lvgl.h"
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>

typedef int gpio_num_t;
#define GPIO_NUM_0 0
#define GPIO_NUM_16 16
#define GPIO_NUM_18 18
#define GPIO_MODE_INPUT 1
#define GPIO_PULLUP_DISABLE 0
#define GPIO_PULLDOWN_DISABLE 0
#define GPIO_INTR_DISABLE 0
typedef struct
{
    uint64_t pin_bit_mask;
    int mode, pull_up_en, pull_down_en, intr_type;
} gpio_config_t;
int gpio_get_level(gpio_num_t gpio);
esp_err_t gpio_config(const gpio_config_t *config);
esp_err_t gpio_pullup_en(gpio_num_t gpio);
int64_t esp_timer_get_time(void);
#define ESP_ERROR_CHECK(expr)                                                                      \
    do                                                                                             \
    {                                                                                              \
        if ((expr) != ESP_OK)                                                                      \
            abort();                                                                               \
    } while (0)
void sim_log(const char *tag, const char *format, ...) __attribute__((format(printf, 2, 3)));
#define ESP_LOGI(tag, ...) sim_log(tag, __VA_ARGS__)
#define ESP_LOGW(tag, ...) sim_log(tag, __VA_ARGS__)
#define ESP_LOGD(tag, ...) ((void)0)
#define MALLOC_CAP_SPIRAM 1
size_t heap_caps_get_total_size(unsigned caps);
typedef struct
{
    int revision;
    unsigned cores;
} esp_chip_info_t;
void esp_chip_info(esp_chip_info_t *info);
esp_err_t esp_flash_get_size(void *chip, uint32_t *size);
typedef struct
{
    const char *project_name;
} esp_app_desc_t;
const esp_app_desc_t *esp_app_get_description(void);
const char *esp_get_idf_version(void);
#define ESP_MAC_WIFI_STA 0
esp_err_t esp_read_mac(uint8_t address[6], int type);
lv_indev_t *bsp_display_get_input_dev(void);

void sim_platform_init(lv_indev_t *pointer);
void sim_platform_tick(void);
void sim_platform_command(const cJSON *command);
bool sim_load_scenario(const char *name);
bool sim_validate_fixtures(void);
void sim_key(const char *key);
void sim_platform_status(cJSON *root);
void ui_shell_simulator_open(const char *page);
const char *ui_shell_simulator_page(void);
void ui_shell_simulator_sync(void);
