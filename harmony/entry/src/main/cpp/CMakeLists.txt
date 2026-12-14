cmake_minimum_required(VERSION 3.5.0)
project(xpanel)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

set(NATIVERENDER_ROOT_PATH ${CMAKE_CURRENT_SOURCE_DIR})

include_directories(${NATIVERENDER_ROOT_PATH})
include_directories(${NATIVERENDER_ROOT_PATH}/include)

# 面板本体是 Go 写的，编成 c-archive 后在这里静态链进来（scripts/ohos/build-so.sh 生成）。
# 它是静态库，顺序无所谓，但必须带 -lpthread：Go 的 runtime 要建线程。
add_library(xpango STATIC IMPORTED)
set_target_properties(xpango PROPERTIES
    IMPORTED_LOCATION ${NATIVERENDER_ROOT_PATH}/prebuilt/${OHOS_ARCH}/libxpanel.a)

add_library(entry SHARED napi_init.cpp)

# NAPI 的符号在 NDK sysroot 里（libace_napi.z.so）。官方模板用 find_library +
# 变量名链接，但那要求库在搜索路径上；这里显式指到 sysroot，免得 -llibace_napi.z 找不到。
find_library(ace_napi
    NAMES ace_napi.z
    HINTS ${CMAKE_SYSROOT}/usr/lib/aarch64-linux-ohos ${CMAKE_SYSROOT}/usr/lib
)

target_link_libraries(entry PUBLIC ${ace_napi} xpango)
# Go runtime 需要的东西：线程、dl。musl 里 pthread 并进 libc，但显式列出来不会出错。
target_link_libraries(entry PUBLIC -lpthread -ldl)
