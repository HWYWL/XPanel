//go:build window

package main

import (
	"io"
	"log"
	"os"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// windowSupported 带 window 标签构建的产物才有内嵌窗口。
// Linux 服务端那份（deb/rpm 里的二进制）不带这个标签，仍是纯 Go 静态二进制，
// 不依赖 GTK / WebKit，装到没有图形环境的 NAS、容器里也能直接跑。
//
// Linux 桌面版还要确认真有图形会话：`xpanel-desktop-*` 被拿去 SSH 里跑时没有 DISPLAY，
// GTK 初始化会直接失败退出，不如这里就让上层退回浏览器/服务器形态。
func windowSupported() bool {
	if runtime.GOOS == "linux" {
		return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
	return true
}

// runAppWindow 在本进程里开一个原生窗口，指向已经跑起来的本地 HTTP 服务。
// 三个平台共用这一份代码：Windows 走 WebView2、macOS 走 WKWebView、
// Linux 走 WebKitGTK（需要 -tags "window gtk3"，对应 Ubuntu 22.04 / Debian 12 起的 webkit2gtk-4.1）。
// 函数一直阻塞到窗口关闭，返回即代表用户要退出程序。
func runAppWindow(url, title string) error {
	// 窗口模式下 stderr 在 Windows 上可能没有控制台接收（-H windowsgui），
	// 顺手写一份到数据目录，出问题时能查到日志。
	if f, err := os.OpenFile(dataPath("xpanel.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		log.SetOutput(io.MultiWriter(os.Stderr, f))
	}

	app := application.New(application.Options{
		Name:        "XPanel",
		Description: "服务器面板客户端",
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  title,
		URL:    url,
		Width:  1360,
		Height: 880,
	})
	return app.Run()
}
