#include "sim_platform.h"

#include "screen_manager.h"
#include "ui_shell.h"
#include <SDL2/SDL.h>
#include <errno.h>
#include <fcntl.h>
#include <png.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#define SIDE 480
static uint16_t s_pixels[SIDE * SIDE];
static SDL_Window *s_window;
static SDL_Renderer *s_renderer;
static SDL_Texture *s_texture;
static lv_indev_t *s_pointer;
static lv_point_t s_point;
static bool s_down, s_dirty = true;
static char s_runtime[1024];
static uint64_t s_frame;
static bool s_running = true;

static uint32_t ticks(void)
{
    return (uint32_t)(esp_timer_get_time() / 1000);
}
static void pointer_read(lv_indev_t *device, lv_indev_data_t *data)
{
    data->point = s_point;
    data->state = s_down ? LV_INDEV_STATE_PRESSED : LV_INDEV_STATE_RELEASED;
}
static void pointer(int x, int y, bool down)
{
    s_point.x = LV_CLAMP(0, x, SIDE - 1);
    s_point.y = LV_CLAMP(0, y, SIDE - 1);
    s_down = down;
    screen_manager_note_activity();
    lv_indev_read(s_pointer);
}
static void wheel(int x, int y, int pixels)
{
    lv_point_t point = { .x = LV_CLAMP(0, x, SIDE - 1), .y = LV_CLAMP(0, y, SIDE - 1) };
    lv_obj_t *object = lv_indev_search_obj(lv_screen_active(), &point);
    while (object)
    {
        if (lv_obj_has_flag(object, LV_OBJ_FLAG_SCROLLABLE)
            && (lv_obj_get_scroll_top(object) > 0 || lv_obj_get_scroll_bottom(object) > 0))
        {
            if (lv_obj_get_scroll_snap_y(object) != LV_SCROLL_SNAP_NONE)
            {
                if (pixels == 0 || lv_obj_is_scrolling(object))
                    return;
                int32_t height = lv_obj_get_content_height(object);
                int32_t current = lv_obj_get_scroll_y(object);
                int32_t maximum = current + lv_obj_get_scroll_bottom(object);
                int32_t page = (current + height / 2) / height + (pixels > 0 ? 1 : -1);
                lv_obj_scroll_to_y(object, LV_CLAMP(0, page * height, maximum), LV_ANIM_ON);
                return;
            }
            lv_obj_scroll_by_bounded(object, 0, -LV_CLAMP(-240, pixels, 240), LV_ANIM_OFF);
            return;
        }
        object = lv_obj_get_parent(object);
    }
}
static void paint(void)
{
    SDL_UpdateTexture(s_texture, NULL, s_pixels, SIDE * 2);
    SDL_SetRenderDrawColor(s_renderer, 0, 0, 0, 255);
    SDL_RenderClear(s_renderer);
    if (screen_manager_get_state() != SCREEN_MANAGER_OFF)
        SDL_RenderCopy(s_renderer, s_texture, NULL, NULL);
    SDL_RenderPresent(s_renderer);
}
static void flush(lv_display_t *display, const lv_area_t *area, uint8_t *pixels)
{
    if (lv_display_flush_is_last(display))
    {
        s_dirty = true;
        paint();
    }
    lv_display_flush_ready(display);
}
static void write_png(void)
{
    char path[1200], temporary[1200];
    snprintf(path, sizeof(path), "%s/frame.png", s_runtime);
    snprintf(temporary, sizeof(temporary), "%s/frame.tmp", s_runtime);
    FILE *file = fopen(temporary, "wb");
    if (!file)
        return;
    png_structp png = png_create_write_struct(PNG_LIBPNG_VER_STRING, NULL, NULL, NULL);
    png_infop info = png ? png_create_info_struct(png) : NULL;
    if (!png || !info)
    {
        if (png)
            png_destroy_write_struct(&png, NULL);
        fclose(file);
        return;
    }
    if (setjmp(png_jmpbuf(png)))
    {
        png_destroy_write_struct(&png, &info);
        fclose(file);
        return;
    }
    png_init_io(png, file);
    png_set_compression_level(png, 1);
    png_set_IHDR(png, info, SIDE, SIDE, 8, PNG_COLOR_TYPE_RGB, PNG_INTERLACE_NONE,
        PNG_COMPRESSION_TYPE_DEFAULT, PNG_FILTER_TYPE_DEFAULT);
    png_write_info(png, info);
    uint8_t row[SIDE * 3];
    bool off = screen_manager_get_state() == SCREEN_MANAGER_OFF;
    for (unsigned y = 0; y < SIDE; y++)
    {
        for (unsigned x = 0; x < SIDE; x++)
        {
            uint16_t pixel = off ? 0 : s_pixels[y * SIDE + x];
            row[x * 3] = (uint8_t)(((pixel >> 11) & 31) * 255 / 31);
            row[x * 3 + 1] = (uint8_t)(((pixel >> 5) & 63) * 255 / 63);
            row[x * 3 + 2] = (uint8_t)((pixel & 31) * 255 / 31);
        }
        png_write_row(png, row);
    }
    png_write_end(png, info);
    png_destroy_write_struct(&png, &info);
    fclose(file);
    rename(temporary, path);
    s_frame++;
}
static void status(void)
{
    cJSON *root = cJSON_CreateObject();
    sim_platform_status(root);
    cJSON_AddNumberToObject(root, "frame", (double)s_frame);
    cJSON_AddBoolToObject(root, "pressed", s_down);
    cJSON_AddNumberToObject(root, "x", s_point.x);
    cJSON_AddNumberToObject(root, "y", s_point.y);
    char *text = cJSON_PrintUnformatted(root);
    cJSON_Delete(root);
    if (!text)
        return;
    char path[1200], temporary[1200];
    snprintf(path, sizeof(path), "%s/state.json", s_runtime);
    snprintf(temporary, sizeof(temporary), "%s/state.tmp", s_runtime);
    FILE *file = fopen(temporary, "w");
    if (file)
    {
        fputs(text, file);
        fclose(file);
        rename(temporary, path);
    }
    free(text);
}
static void command(const char *line)
{
    cJSON *root = cJSON_Parse(line);
    if (!root)
        return;
    const char *type = cJSON_GetStringValue(cJSON_GetObjectItem(root, "type"));
    if (type && strcmp(type, "pointer") == 0)
    {
        const cJSON *x = cJSON_GetObjectItem(root, "x"), *y = cJSON_GetObjectItem(root, "y");
        if (cJSON_IsNumber(x) && cJSON_IsNumber(y))
            pointer(x->valueint, y->valueint, cJSON_IsTrue(cJSON_GetObjectItem(root, "down")));
    }
    else if (type && strcmp(type, "wheel") == 0)
    {
        const cJSON *x = cJSON_GetObjectItem(root, "x"), *y = cJSON_GetObjectItem(root, "y");
        const cJSON *pixels = cJSON_GetObjectItem(root, "pixels");
        if (cJSON_IsNumber(x) && cJSON_IsNumber(y) && cJSON_IsNumber(pixels))
            wheel(x->valueint, y->valueint, pixels->valueint);
    }
    else
        sim_platform_command(root);
    cJSON_Delete(root);
}
static void read_commands(void)
{
    static char input[32768];
    static size_t used;
    ssize_t n = read(STDIN_FILENO, input + used, sizeof(input) - used - 1);
    if (n <= 0)
        return;
    used += (size_t)n;
    input[used] = '\0';
    char *begin = input, *newline;
    while ((newline = strchr(begin, '\n')) != NULL)
    {
        *newline = '\0';
        command(begin);
        begin = newline + 1;
    }
    size_t remaining = used - (size_t)(begin - input);
    memmove(input, begin, remaining);
    used = remaining;
    if (used == sizeof(input) - 1)
        used = 0;
}
static void events(void)
{
    SDL_Event event;
    while (SDL_PollEvent(&event))
    {
        if (event.type == SDL_QUIT)
            s_running = false;
        else if (event.type == SDL_MOUSEBUTTONDOWN && event.button.button == SDL_BUTTON_LEFT)
            pointer(event.button.x, event.button.y, true);
        else if (event.type == SDL_MOUSEBUTTONUP && event.button.button == SDL_BUTTON_LEFT)
            pointer(event.button.x, event.button.y, false);
        else if (event.type == SDL_MOUSEMOTION && s_down)
            pointer(event.motion.x, event.motion.y, true);
        else if (event.type == SDL_MOUSEWHEEL)
        {
            int x, y;
            SDL_GetMouseState(&x, &y);
            wheel(x, y, -event.wheel.y * 55);
        }
        else if (event.type == SDL_KEYDOWN && !event.key.repeat)
        {
            SDL_Keycode key = event.key.keysym.sym;
            if (key == SDLK_SPACE)
                sim_key("lock");
            else if (key == SDLK_LEFT)
                sim_key("left");
            else if (key == SDLK_RIGHT)
                sim_key("right");
            else if (key == SDLK_h || key == SDLK_ESCAPE)
                ui_shell_simulator_open("home");
            else if (key == SDLK_u)
                ui_shell_simulator_open("usage");
            else if (key >= SDLK_1 && key <= SDLK_6)
            {
                const char *scenes[] = { "mixed", "limited", "auth", "stale", "stress", "empty" };
                sim_load_scenario(scenes[key - SDLK_1]);
            }
        }
    }
}
int main(int argc, char **argv)
{
    const char *scenario = "mixed", *page = "usage";
    bool headless = false, validate = false;
    snprintf(s_runtime, sizeof(s_runtime), "/tmp/home-hub-simulator");
    for (int i = 1; i < argc; i++)
    {
        if (strcmp(argv[i], "--headless") == 0)
            headless = true;
        else if (strcmp(argv[i], "--validate-fixtures") == 0)
            validate = true;
        else if (strcmp(argv[i], "--runtime") == 0 && i + 1 < argc)
            snprintf(s_runtime, sizeof(s_runtime), "%s", argv[++i]);
        else if (strcmp(argv[i], "--scenario") == 0 && i + 1 < argc)
            scenario = argv[++i];
        else if (strcmp(argv[i], "--page") == 0 && i + 1 < argc)
            page = argv[++i];
        else
        {
            fprintf(stderr, "Unknown argument: %s\n", argv[i]);
            return 2;
        }
    }
    if (validate)
    {
        if (!sim_validate_fixtures()) return 1;
        puts("PASS: six AI Usage scenarios and Vibe Light fixtures accepted by production parsers");
        return 0;
    }
    mkdir(s_runtime, 0700);
    if (headless)
        SDL_setenv("SDL_VIDEODRIVER", "dummy", 1);
    if (SDL_Init(SDL_INIT_VIDEO | SDL_INIT_TIMER | SDL_INIT_EVENTS) != 0)
    {
        fprintf(stderr, "SDL: %s\n", SDL_GetError());
        return 1;
    }
    s_window = SDL_CreateWindow("Home Hub · 界面预览 · 模拟数据", SDL_WINDOWPOS_CENTERED,
        SDL_WINDOWPOS_CENTERED, SIDE, SIDE, headless ? SDL_WINDOW_HIDDEN : SDL_WINDOW_SHOWN);
    s_renderer = s_window ? SDL_CreateRenderer(s_window, -1, SDL_RENDERER_SOFTWARE) : NULL;
    s_texture = s_renderer ? SDL_CreateTexture(s_renderer, SDL_PIXELFORMAT_RGB565,
                                 SDL_TEXTUREACCESS_STREAMING, SIDE, SIDE)
                           : NULL;
    if (!s_texture)
    {
        fprintf(stderr, "SDL window: %s\n", SDL_GetError());
        return 1;
    }
    lv_init();
    lv_tick_set_cb(ticks);
    lv_display_t *display = lv_display_create(SIDE, SIDE);
    lv_display_set_color_format(display, LV_COLOR_FORMAT_RGB565);
    lv_display_set_buffers(
        display, s_pixels, NULL, sizeof(s_pixels), LV_DISPLAY_RENDER_MODE_DIRECT);
    lv_display_set_flush_cb(display, flush);
    s_pointer = lv_indev_create();
    lv_indev_set_type(s_pointer, LV_INDEV_TYPE_POINTER);
    lv_indev_set_read_cb(s_pointer, pointer_read);
    lv_indev_set_display(s_pointer, display);
    sim_platform_init(s_pointer);
    if (!sim_load_scenario(scenario))
        return 1;
    ui_shell_start();
    ui_shell_simulator_open(page);
    int flags = fcntl(STDIN_FILENO, F_GETFL, 0);
    if (flags >= 0)
        fcntl(STDIN_FILENO, F_SETFL, flags | O_NONBLOCK);
    uint32_t last_status = 0;
    screen_manager_state_t previous = screen_manager_get_state();
    while (s_running)
    {
        events();
        read_commands();
        sim_platform_tick();
        lv_timer_handler();
        screen_manager_state_t current = screen_manager_get_state();
        if (previous != current)
        {
            s_dirty = true;
            paint();
            previous = current;
        }
        if (ticks() - last_status >= 80)
        {
            if (s_dirty)
            {
                write_png();
                s_dirty = false;
            }
            status();
            last_status = ticks();
        }
        SDL_Delay(4);
    }
    lv_display_delete(display);
    lv_deinit();
    SDL_DestroyTexture(s_texture);
    SDL_DestroyRenderer(s_renderer);
    SDL_DestroyWindow(s_window);
    SDL_Quit();
    return 0;
}
