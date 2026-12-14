/*
 * 鸿蒙侧的 NAPI 桥：把 Go 编出来的面板服务装进应用进程。
 *
 * 鸿蒙沙箱不允许 fork/exec 自己的二进制，所以「完整客户端」的做法是：
 * Go 编成 c-archive（scripts/ohos/build-so.sh）→ 在这里静态链成 libentry.so →
 * ArkTS 调 start(filesDir) → Go 在 127.0.0.1 的随机端口上起 HTTP 服务 →
 * Web 组件加载这个本地地址。SSH 采集、终端、告警全在 Go 里，和 Windows 桌面版同一份代码。
 *
 * 注意：Go 的 runtime 会在库被首次调用时启动（c-archive 的 init），
 * 之后它的 goroutine 一直活着；应用进程结束就一起没了，不需要显式 stop。
 */

#include <napi/native_api.h>
#include <cstring>
#include <string>

extern "C" {
int XPStart(char *dataDir);
char *XPVersion(void);
char *XPLastError(void);
void XPFree(char *p);
}

namespace {

// 取第一个字符串参数；没有就返回空串
std::string ArgString(napi_env env, napi_value value) {
    size_t len = 0;
    if (napi_get_value_string_utf8(env, value, nullptr, 0, &len) != napi_ok || len == 0) {
        return std::string();
    }
    std::string out(len, '\0');
    size_t copied = 0;
    // C++11 的 data() 返回 const char*，取首地址拿到可写的缓冲区（&s[0] 在 C++11 起保证连续）
    if (napi_get_value_string_utf8(env, value, &out[0], len + 1, &copied) != napi_ok) {
        return std::string();
    }
    out.resize(copied);
    return out;
}

napi_value MakeString(napi_env env, const char *s) {
    napi_value v = nullptr;
    napi_create_string_utf8(env, s == nullptr ? "" : s, NAPI_AUTO_LENGTH, &v);
    return v;
}

// start(dataDir: string): number —— 成功返回端口，失败返回 -1（原因见 lastError）
napi_value Start(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value args[1] = {nullptr};
    napi_get_cb_info(env, info, &argc, args, nullptr, nullptr);

    napi_value ret = nullptr;
    if (argc < 1) {
        napi_create_int32(env, -1, &ret);
        return ret;
    }
    std::string dir = ArgString(env, args[0]);
    if (dir.empty()) {
        napi_create_int32(env, -1, &ret);
        return ret;
    }
    // XPStart 要的是可写 char*，这里给个副本，Go 侧只读不改
    std::string buf = dir;
    int port = XPStart(&buf[0]);
    napi_create_int32(env, port, &ret);
    return ret;
}

napi_value Version(napi_env env, napi_callback_info info) {
    char *s = XPVersion();
    napi_value v = MakeString(env, s);
    XPFree(s);
    return v;
}

napi_value LastError(napi_env env, napi_callback_info info) {
    char *s = XPLastError();
    napi_value v = MakeString(env, s);
    XPFree(s);
    return v;
}

napi_value Init(napi_env env, napi_value exports) {
    napi_property_descriptor desc[] = {
        {"start", nullptr, Start, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"version", nullptr, Version, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"lastError", nullptr, LastError, nullptr, nullptr, nullptr, napi_default, nullptr},
    };
    napi_define_properties(env, exports, sizeof(desc) / sizeof(desc[0]), desc);
    return exports;
}

napi_module g_module = {
    .nm_version = 1,
    .nm_flags = 0,
    .nm_filename = nullptr,
    .nm_register_func = Init,
    // 模块名必须和产物 so 的文件名对上：框架是 dlopen("libentry.so") 之后在已注册的
    // napi_module 里找 nm_modname == "entry" 的那个。写成 "xpanel" 会让 ArkTS 侧
    // import 时报「export objects of native so is undefined」，整个模块变成 undefined。
    .nm_modname = "entry",
    .nm_priv = nullptr,
    .reserved = {0},
};

} // namespace

extern "C" __attribute__((constructor)) void RegisterXPanelModule(void) {
    napi_module_register(&g_module);
}
