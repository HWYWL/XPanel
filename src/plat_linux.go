//go:build linux

package main

import (
	"os"
	"syscall"
)

// platOpenDirect 用 O_DIRECT 绕过页缓存，测出来才是盘的真实速度。
// 不支持（或不是 root）就退化成普通打开，功能照旧只是数字偏乐观。
func platOpenDirect(path string) (*os.File, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECT, 0)
	if err != nil {
		f, err2 := os.Open(path)
		if err2 != nil {
			return nil, false
		}
		return f, false
	}
	return os.NewFile(uintptr(fd), path), true
}
