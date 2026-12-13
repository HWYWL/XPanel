//go:build windows

package main

import (
	"errors"
	"runtime"

	"github.com/jchv/go-webview2"
)

// windowSupported 这个平台能不能开内嵌窗口
func windowSupported() bool { return true }

// runAppWindow 用 WebView2 在本进程里开一个窗口，外面看不到浏览器。
// 库自带各架构的 WebView2Loader.dll（go:embed），所以 exe 仍是单文件；
// 运行时用的是系统里的 WebView2 Runtime（Win10 1803+ / Win11 自带）。
// 这个函数会一直阻塞到窗口被关掉，返回即代表用户要退出。
func runAppWindow(url, title string) error {
	// WebView2 要求创建窗口、跑消息循环都在同一个 UI 线程上
	runtime.LockOSThread()

	w := webview2.NewWithOptions(webview2.WebViewOptions{
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  1360,
			Height: 880,
			Center: true,
		},
	})
	if w == nil {
		return errors.New("WebView2 初始化失败：这台机器可能没装 WebView2 运行时")
	}
	defer w.Destroy()

	w.Navigate(url)
	w.Run()
	return nil
}
