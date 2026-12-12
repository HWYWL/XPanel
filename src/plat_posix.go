//go:build linux || darwin

package main

/* 依赖内核接口的几处收在这里，好让 Windows / macOS 也能编译。
   Linux 与 macOS 的 statfs 字段名一致，差异只有 O_DIRECT（见 plat_linux.go）。 */

import (
	"errors"
	"os"
	"syscall"
)

// platKill 结束本机进程。远端进程走 hostKill 的 SSH 分支，不会到这里。
func platKill(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}

// platFSStat 本机挂载点的容量与 inode。
func platFSStat(path string) (hostFSStat, bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil || st.Blocks == 0 {
		return hostFSStat{}, false
	}
	return hostFSStat{
		Total: st.Blocks * uint64(st.Bsize),
		Avail: st.Bavail * uint64(st.Bsize),
		Used:  (st.Blocks - st.Bfree) * uint64(st.Bsize),
		Files: st.Files, FilesFree: st.Ffree,
	}, true
}

// platFileKey 硬链接去重需要的 (设备+inode) 与链接数。
func platFileKey(fi os.FileInfo) (uint64, uint64, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return uint64(st.Dev)<<32 ^ st.Ino, uint64(st.Nlink), true
}

// platIsEXDEV rename 是否因为跨设备失败。
func platIsEXDEV(err error) bool {
	var le *os.LinkError
	return errors.As(err, &le) && errors.Is(le.Err, syscall.EXDEV)
}
