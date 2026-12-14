//go:build !ohos

package main

// 进程入口：解析命令行、起 HTTP 服务、开窗口或浏览器。
//
// 鸿蒙客户端没有「命令行」这一层 —— 服务是被 ArkTS 通过 NAPI 拉起来的，
// 入口在 ohos.go 的 XPStart，main() 是个空实现（main_ohos.go）。

import (
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
)

func main() {
	// 桌面版（Windows / macOS）是「客户端」：只服务本机浏览器，所以默认绑回环、
	// 启动后自动开浏览器、也不需要登录。Linux 保持服务器形态（0.0.0.0 + 鉴权）。
	desktop := runtime.GOOS != "linux"
	defListen := "0.0.0.0:8686"
	if desktop {
		defListen = "127.0.0.1:8686"
	}
	listen := flag.String("listen", env("XPANEL_LISTEN", defListen),
		"监听地址：桌面版默认 127.0.0.1:8686，服务器默认 0.0.0.0:8686")
	sock := flag.String("sock", env("XPANEL_SOCK", ""), "unix socket 路径（可选）")
	open := flag.Bool("open", true, "启动后自动打开浏览器（有内嵌窗口时不生效）")
	window := flag.Bool("window", true, "用自己的窗口打开（需带 -tags window 构建；起不来自动退回浏览器）")
	flag.StringVar(&dataDir, "data", env("XPANEL_DATA_DIR", defaultDataDir()), "数据目录")
	flag.Parse()

	// 只有回环监听才谈得上「客户端形态」。Linux 还要求有图形会话，
	// 否则服务器上（systemd、无 DISPLAY）绑 127.0.0.1 做反代时会被误判成免登录。
	hasGraph := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	clientMode = env("XPANEL_CLIENT", "") == "1" ||
		(isLoopbackListen(*listen) && (desktop || hasGraph))

	// 服务器上默认不去开浏览器：systemd 里没有图形会话，试了也只是往日志里塞一句失败。
	openSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "open" {
			openSet = true
		}
	})

	detectPlatform()
	initUpdateRepo()
	if err := bootCore(); err != nil {
		log.Fatalf("%v", err)
	}
	handler, err := buildHandler()
	if err != nil {
		log.Fatal(err)
	}

	errs := make(chan error, 2)

	if *sock != "" {
		_ = os.Remove(*sock)
		ln, err := net.Listen("unix", *sock)
		if err != nil {
			log.Printf("unix socket %s: %v", *sock, err)
		} else {
			_ = os.Chmod(*sock, 0o666)
			log.Printf("listening unix:%s", *sock)
			go func() { errs <- (&http.Server{Handler: handler}).Serve(ln) }()
		}
	}
	// 桌面客户端：设置里开了「允许手机访问」就绑 0.0.0.0（局域网要登录），
	// 否则仍然只绑回环。服务器形态原样使用 -listen。
	var serve http.Handler = handler
	if clientMode {
		// 局域网来的请求先过一道闸：开关没开直接拒，开了要求登录；回环照旧免登录
		serve = lanGate(handler)
	}
	addr := initLanAccess(*listen)
	rootHandler = serve
	if err := serveSwitch(addr, serve); err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	log.Printf("XPanel %s listening %s", version, addr)
	if clientMode {
		if lanListening {
			log.Printf("客户端模式：本机免登录；局域网已开放，访问面板需要登录密码")
		} else {
			log.Printf("客户端模式：只监听本机、无需登录；手机访问请在「软件设置 → 网络」里打开")
		}
	}

	// 桌面版默认用自己的窗口，不甩一个浏览器标签页给用户。
	// 窗口机制是 Wails v3（Windows/macOS 默认产物就带 window 标签，Linux 桌面另有
	// xpanel-desktop-* 变体）。窗口一关就等于退出程序——不然服务还在后台跑，
	// 用户会以为没关掉。
	if *window && windowSupported() {
		if err := runAppWindow(browserURL(addr), "XPanel"); err == nil {
			log.Printf("窗口已关闭，退出")
			os.Exit(0)
		} else {
			log.Printf("内嵌窗口起不来（%v），改用浏览器", err)
		}
	}
	if *open && (clientMode || desktop || openSet) {
		go openUILater(browserURL(addr))
	}
	// 监听已经交给 serveSwitch 管（开关局域网访问时会整体换一次），
	// 这里只需要把进程挂住；unix socket 那条如果真的出错就退出。
	if len(errs) > 0 {
		log.Fatal(<-errs)
	}
	select {}
}
