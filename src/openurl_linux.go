//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
)

// openBrowser 只在有图形会话时才尝试：服务器上（systemd 启动、无 DISPLAY）
// 调 xdg-open 必然失败，不如直接说清楚，别在日志里刷一堆无用的报错。
func openBrowser(u string) error {
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("没有图形会话")
	}
	return exec.Command("xdg-open", u).Start()
}
