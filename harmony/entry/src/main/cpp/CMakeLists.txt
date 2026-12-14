cmake_minimum_required(VERSION 3.5.0)
project(xpanel)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

set(NATIVERENDER_ROOT_PATH ${CMAKE_CURRENT_SOURCE_DIR})

include_directories(${NATIVERENDER_ROOT_PATH})
include_directories(${NATIVERENDER_ROOT_PATH}/include)

# 面板本体是 Go 写的，编成动态库后随 HAP 装进应用的 libs 目录（scripts/ohos/build-so.sh
# 生成 entry/libs/<abi>/libxpanel.so）。这里只做链接：libentry.so 会记一条 NEEDED，
# 运行时由系统的 ldso 从同一个 libs 目录加载。
#
# 为什么不用 c-archive 静态链进来：Go runtime 在 c-archive 里用 initial-exec 访问 TLS，
# 而鸿蒙的应用 so 是 dlopen 的，musl 会拒绝「initial-exec TLS resolves to dynamic
# definition」，模块整个加载不起来。c-shared 用 global-dynamic，没有这个问题。
add_library(xpango SHARED IMPORTED)
set_target_properties(xpango PROPERTIES
    IMPORTED_LOCATION ${NATIVERENDER_ROOT_PATH}/../../../libs/${OHOS_ARCH}/libxpanel.so)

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
