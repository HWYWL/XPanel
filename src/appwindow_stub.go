//go:build !window

package main

import "errors"

// windowSupported 不带 window 标签时没有内嵌窗口：这是服务器形态的构建，
// 打开方式就是浏览器（-open 默认开，或用 systemd + 反代）。
func windowSupported() bool { return false }

func runAppWindow(url, title string) error {
	return errors.New("这个构建没有内嵌窗口（需要 -tags window 重新编译）")
}
