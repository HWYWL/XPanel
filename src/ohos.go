//go:build ohos

// 鸿蒙原生入口：把整块面板服务编成 c-archive，由 ArkTS 侧通过 NAPI 装进
// 应用进程里跑（见 harmony/entry/src/main/cpp/napi_init.cpp）。
//
// 为什么这么做：鸿蒙的应用沙箱只允许执行方舟字节码和随包签名的 .so，不能
// fork/exec 一个 Go 二进制。所以「完整客户端」不是把 xpanel 当成独立进程启动，
// 而是让它成为应用进程里的一个库 —— 起来之后绑 127.0.0.1 的随机端口，
// ArkTS 用 Web 组件加载这个本地地址，功能和 Windows 桌面版完全一致
// （SSH 采集、终端、告警全都在 Go 里）。
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"sync"
	"unsafe"
)

var (
	ohosMu      sync.Mutex
	ohosStarted bool
	ohosPort    int
	ohosErr     string
)

// XPStart 初始化并启动面板服务，返回本地端口；失败返回 -1，原因用 XPLastError 取。
//
// dataDir 由 ArkTS 传进来（context.filesDir 之类），必须是可写目录：认证、设置、
// 主机列表、历史数据都写在这里。起来之后重复调用直接返回同一个端口；
// 上一次失败的话会真的重试一遍（界面上那个「重试」按钮得有用）。
//
//export XPStart
func XPStart(cdataDir *C.char) C.int {
	ohosMu.Lock()
	defer ohosMu.Unlock()
	if ohosStarted {
		return C.int(ohosPort)
	}
	ohosErr = ""
	dataDir = C.GoString(cdataDir)
	// 鸿蒙上应用的 stderr 进不了 hilog，日志落到数据目录里，出问题用 hdc file recv 捞。
	openOHOSLog()

	// Go 的 runtime 在 ArkTS 进程里跑，出点意外不能把整个应用带崩 —— 兜住，
	// 把栈写进日志，界面显示原因。
	defer func() {
		if r := recover(); r != nil {
			ohosErr = fmt.Sprintf("服务启动时崩溃：%v", r)
			log.Printf("xpanel/ohos: panic: %v\n%s", r, debug.Stack())
		}
	}()

	// 客户端形态：只服务本机，不需要登录，也不会去绑 0.0.0.0
	clientMode = true
	// 手机上「本机」没有可监控的服务数据，前端按控制台形态处理：
	// 打开落在「我的主机」，引导去 SSH 连一台真正的 Linux 机器。
	localOK = false
	platformName = "harmonyos"

	log.Printf("xpanel/ohos: 开始启动，数据目录 %s，版本 %s", dataDir, version)
	detectPlatform()
	if err := bootCore(); err != nil {
		ohosErr = err.Error()
		log.Printf("xpanel/ohos: 初始化失败：%v", err)
		return 0
	}
	h, err := buildHandler()
	if err != nil {
		ohosErr = err.Error()
		log.Printf("xpanel/ohos: 建路由失败：%v", err)
		return 0
	}
	// 端口用 0 让内核分配：同一台手机上可能有别的实例，写死容易撞
	rootHandler = lanGate(h)
	if err := serveSwitch("127.0.0.1:0", rootHandler); err != nil {
		ohosErr = err.Error()
		log.Printf("xpanel/ohos: 监听失败：%v", err)
		return 0
	}
	listenMu.Lock()
	real := listenAddr
	listenMu.Unlock()
	_, portStr, err := net.SplitHostPort(real)
	if err != nil {
		ohosErr = "监听地址解析失败：" + real
		log.Printf("xpanel/ohos: %s", ohosErr)
		return 0
	}
	p, err := strconv.Atoi(portStr)
	if err != nil || p <= 0 {
		ohosErr = "监听端口解析失败：" + portStr
		log.Printf("xpanel/ohos: %s", ohosErr)
		return 0
	}
	listenPort = p
	ohosPort = p
	ohosStarted = true
	log.Printf("xpanel/ohos: 面板已在 127.0.0.1:%d 起来", p)
	return C.int(ohosPort)
}

// openOHOSLog 把标准库日志同时写到 <dataDir>/xpanel.log。
//
// 应用沙箱里 stderr 是黑洞（hilog 里看不到 Go 的输出），真机上排查只能靠文件。
// 超过 1MB 就从头写，避免长期使用把手机空间吃满。句柄故意不关：进程活多久写多久。
func openOHOSLog() {
	if dataDir == "" {
		return
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return
	}
	path := filepath.Join(dataDir, "xpanel.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		_ = os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.SetOutput(io.MultiWriter(os.Stderr, f))
}

// XPVersion 返回版本号，ArkTS 侧显示在关于页/日志里。
//
//export XPVersion
func XPVersion() *C.char {
	return C.CString(version)
}

// XPLastError 返回 XPStart 失败的原因（成功时是空串）。
//
//export XPLastError
func XPLastError() *C.char {
	return C.CString(ohosErr)
}

// XPFree 释放上面两个函数返回的 C 字符串。
//
//export XPFree
func XPFree(p *C.char) {
	C.free(unsafe.Pointer(p))
}
