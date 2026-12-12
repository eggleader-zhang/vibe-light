cmake_minimum_required(VERSION 3.22)
project(brand_icon_host_test C)

get_filename_component(HUB_DIR "${CMAKE_CURRENT_LIST_DIR}/../.." ABSOLUTE)
set(CONFIG_LV_BUILD_EXAMPLES OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_BUILD_DEMOS OFF CACHE BOOL "" FORCE)
set(CONFIG_LV_USE_THORVG_INTERNAL OFF CACHE BOOL "" FORCE)
set(LV_BUILD_CONF_PATH "${CMAKE_CURRENT_LIST_DIR}/lv_conf.h" CACHE PATH "" FORCE)
add_subdirectory("${HUB_DIR}/managed_components/lvgl__lvgl" lvgl)
add_executable(brand_icon_host_test
    "${HUB_DIR}/tests/brand_icon_host_test.c"
    "${HUB_DIR}/main/assets/brand_icons.c")
target_include_directories(brand_icon_host_test PRIVATE
    "${HUB_DIR}/main"
    "${HUB_DIR}/main/assets")
target_link_libraries(brand_icon_host_test PRIVATE lvgl::lvgl)
if(CMAKE_C_COMPILER_ID MATCHES "Clang|GNU")
    target_compile_options(lvgl PRIVATE -fsanitize=address,undefined -fno-omit-frame-pointer)
    target_compile_options(brand_icon_host_test PRIVATE
        -Wall -Wextra -Werror -UNDEBUG -fsanitize=address,undefined -fno-omit-frame-pointer)
    target_link_options(brand_icon_host_test PRIVATE -fsanitize=address,undefined)
endif()
enable_testing()
add_test(NAME brand_icons COMMAND brand_icon_host_test)
