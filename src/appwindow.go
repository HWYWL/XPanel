//go:build window

package main

import (
	_ "embed"
	"io"
	"log"
	"os"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// 窗口图标兜底：正常情况下图标已经编进 exe 的资源里（src/rsrc_windows_*.syso，
// 组 ID 3 —— Wails 就是按这个 ID 去读的），开发时 `go run` 没有资源，就用这张。
//
//go:embed web/assets/logo.png
var appIconPNG []byte

// 标题栏跟面板同一套颜色：白底 + 深灰字 + 极浅描边。
// 系统默认那条灰白跟应用里的白侧栏、白卡片拼在一起像贴了两块纸，所以用 DWM 的
// caption / 文字 / 边框三个属性盖掉。值按 Windows 的 COLORREF 排：#RRGGBB → 0x00BBGGRR。
var (
	winCapBg   = uint32(0x00FFFFFF) // #ffffff：与侧栏、卡片同色
	winCapInk  = uint32(0x001F1814) // #14181f：与正文同色
	winCapLine = uint32(0x00ECE5E2) // #e2e5ec：与分隔线同色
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
		Icon:        appIconPNG,
	})
	// 四个状态给同一套颜色：Wails 只在建窗和系统主题变化时重算一次，
	// 建窗那一刻窗口还没在前台，若给它「失焦」那套，标题会一直是灰的。
	chrome := &application.WindowTheme{
		TitleBarColour:  &winCapBg,
		TitleTextColour: &winCapInk,
		BorderColour:    &winCapLine,
	}
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:  title,
		URL:    url,
		Width:  1360,
		Height: 880,
		// 打开就最大化：面板是密集的表格/图表页，1360×880 只是「小到能用」的兜底，
		// 每次都要手动点一下最大化太烦。Wails 的 StartState 在窗口创建时生效，
		// 不会先闪一下小窗口再放大。
		StartState: application.WindowStateMaximised,
		Windows: application.WindowsWindow{
			// 面板只有浅色一套，别跟着系统深色把标题栏和边框弄成黑的
			Theme: application.Light,
			CustomTheme: application.ThemeSettings{
				LightModeActive:   chrome,
				LightModeInactive: chrome,
				DarkModeActive:    chrome,
				DarkModeInactive:  chrome,
			},
		},
	})
	return app.Run()
}
