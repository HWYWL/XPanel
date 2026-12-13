//go:build !windows

package main

import "errors"

// windowSupported 内嵌窗口目前只有 Windows 做了（WebView2 是系统自带、单文件就能用）。
// macOS 的 WKWebView、Linux 的 WebKitGTK 都要 CGO 加系统库，会让交叉编译和 CI 变复杂，
// 暂时继续用浏览器，界面完全一样。
func windowSupported() bool { return false }

func runAppWindow(url, title string) error {
	return errors.New("这个平台没有内嵌窗口")
}
