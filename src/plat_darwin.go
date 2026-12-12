//go:build darwin

package main

import "os"

// macOS 没有 O_DIRECT（要 F_NOCACHE，得打开后 fcntl），压测退化为普通读写。
func platOpenDirect(path string) (*os.File, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	return f, false
}
