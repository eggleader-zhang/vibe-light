cmake_minimum_required(VERSION 3.22)
project(screen_rotation_host_test C)

get_filename_component(HUB_DIR "${CMAKE_CURRENT_LIST_DIR}/../.." ABSOLUTE)
set(CONFIG_LV_BUILD_EXAMPLES OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_BUILD_DEMOS OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_USE_THORVG_INTERNAL OFF CACHE BOOL "" FORCE)
set(LV_BUILD_CONF_PATH "${CMAKE_CURRENT_LIST_DIR}/lv_conf.h" CACHE PATH "" FORCE)
add_subdirectory("${HUB_DIR}/managed_components/lvgl__lvgl" lvgl)
add_executable(screen_rotation_host_test
    "${HUB_DIR}/tests/screen_rotation_host_test.c"
    "${HUB_DIR}/main/screen_rotation.c"
    "${HUB_DIR}/main/orientation_filter.c")
target_include_directories(screen_rotation_host_test PRIVATE "${HUB_DIR}/main")
target_link_libraries(screen_rotation_host_test PRIVATE lvgl::lvgl m)
if(CMAKE_C_COMPILER_ID MATCHES "Clang|GNU")
    target_compile_options(lvgl PRIVATE -fsanitize=address,undefined -fno-omit-frame-pointer)
    target_compile_options(screen_rotation_host_test PRIVATE
        -Wall -Wextra -Werror -UNDEBUG -fsanitize=address,undefined -fno-omit-frame-pointer)
    target_link_options(screen_rotation_host_test PRIVATE -fsanitize=address,undefined)
endif()
enable_testing()
add_test(NAME screen_rotation COMMAND screen_rotation_host_test)
