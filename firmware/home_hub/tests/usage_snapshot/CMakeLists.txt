cmake_minimum_required(VERSION 3.22)
project(usage_snapshot_host_tests C)
get_filename_component(HUB_DIR "${CMAKE_CURRENT_LIST_DIR}/../.." ABSOLUTE)
set(CJSON_DIR "$ENV{IDF_PATH}/components/json/cJSON" CACHE PATH "cJSON source directory")
add_executable(usage_snapshot_host_test
    "${HUB_DIR}/tests/usage_snapshot_host_test.c"
    "${HUB_DIR}/main/ai_usage_snapshot.c"
    "${HUB_DIR}/main/ai_usage_presentation.c"
    "${HUB_DIR}/main/ai_usage_view_state.c"
    "${HUB_DIR}/main/ai_usage_model.c"
    "${HUB_DIR}/main/home_hub_cloud_stream.c"
    "${HUB_DIR}/main/home_hub_json.c"
    "${CJSON_DIR}/cJSON.c")
target_include_directories(usage_snapshot_host_test PRIVATE "${HUB_DIR}/main" "${CJSON_DIR}")
target_link_libraries(usage_snapshot_host_test PRIVATE m)
add_executable(usage_snapshot_memory_host_test
    "${HUB_DIR}/tests/usage_snapshot_memory_host_test.c"
    "${HUB_DIR}/main/ai_usage_snapshot.c"
    "${HUB_DIR}/main/ai_usage_model.c"
    "${HUB_DIR}/main/home_hub_json.c"
    "${CJSON_DIR}/cJSON.c")
target_include_directories(usage_snapshot_memory_host_test PRIVATE
    "${CMAKE_CURRENT_LIST_DIR}/platform" "${HUB_DIR}/main" "${CJSON_DIR}")
target_compile_definitions(usage_snapshot_memory_host_test PRIVATE ESP_PLATFORM=1)
target_link_libraries(usage_snapshot_memory_host_test PRIVATE m)
if(APPLE)
    set_source_files_properties("${CJSON_DIR}/cJSON.c" PROPERTIES COMPILE_OPTIONS -Wno-deprecated-declarations)
endif()
foreach(target usage_snapshot_host_test usage_snapshot_memory_host_test)
    target_compile_features(${target} PRIVATE c_std_11)
    target_compile_options(${target} PRIVATE -Wall -Wextra -Werror -UNDEBUG -fsanitize=address,undefined -fno-omit-frame-pointer)
    target_link_options(${target} PRIVATE -fsanitize=address,undefined)
endforeach()
enable_testing()
add_test(NAME snapshot_versions_and_presentation COMMAND usage_snapshot_host_test
    "${HUB_DIR}/../protocol/fixtures/valid-three-providers.wire.json"
    "${HUB_DIR}/../protocol/fixtures/valid-generic-v2.wire.json")
add_test(NAME snapshot_psram_and_allocation_failures COMMAND usage_snapshot_memory_host_test
    "${HUB_DIR}/../protocol/fixtures/valid-generic-v2.wire.json")
