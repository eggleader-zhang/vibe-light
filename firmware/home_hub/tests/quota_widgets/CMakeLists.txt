cmake_minimum_required(VERSION 3.22)
project(quota_widgets_host_test C)
get_filename_component(HUB_DIR "${CMAKE_CURRENT_LIST_DIR}/../.." ABSOLUTE)
set(CONFIG_LV_BUILD_EXAMPLES OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_BUILD_DEMOS OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_USE_THORVG_INTERNAL OFF CACHE BOOL "" FORCE)
set(LV_BUILD_CONF_PATH "${CMAKE_CURRENT_LIST_DIR}/lv_conf.h" CACHE PATH "" FORCE)
add_subdirectory("${HUB_DIR}/managed_components/lvgl__lvgl" lvgl)
add_executable(quota_widgets_host_test
    "${HUB_DIR}/tests/quota_widgets_host_test.c"
    "${HUB_DIR}/main/ai_usage_widgets.c"
    "${HUB_DIR}/main/ai_usage_presentation.c"
    "${HUB_DIR}/main/ai_usage_view_state.c"
    "${HUB_DIR}/main/assets/cjk_fonts.c"
    "${HUB_DIR}/main/ai_usage_model.c")
target_include_directories(quota_widgets_host_test PRIVATE "${HUB_DIR}/main")
target_link_libraries(quota_widgets_host_test PRIVATE lvgl::lvgl)
set_target_properties(quota_widgets_host_test PROPERTIES C_STANDARD 11 C_STANDARD_REQUIRED YES C_EXTENSIONS NO)
target_compile_options(quota_widgets_host_test PRIVATE -Wall -Wextra -Werror -UNDEBUG -fsanitize=address,undefined)
target_link_options(quota_widgets_host_test PRIVATE -fsanitize=address,undefined)
enable_testing()
add_test(NAME quota_layout COMMAND quota_widgets_host_test "${CMAKE_CURRENT_BINARY_DIR}/quota-layout.ppm")
