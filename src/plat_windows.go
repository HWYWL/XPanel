//go:build windows

package main

/* Windows 上能跑，但本机采集是残缺的：面板的读数是照着 /proc、/sys 写的。
   这个平台的角色是「控制台」——用 SSH 连到 Linux 主机去看那台机器的数据。 */

import (
	"os"

	"golang.org/x/sys/windows"
)

func platKill(pid int) error {
	p, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return p.Kill()
}

func platFSStat(path string) (hostFSStat, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return hostFSStat{}, false
	}
	var freeAvail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &total, &totalFree); err != nil || total == 0 {
		return hostFSStat{}, false
	}
	return hostFSStat{Total: total, Used: total - totalFree, Avail: freeAvail}, true
}

// Windows 没有便宜的 (dev,inode) 取法，硬链接去重直接跳过。
func platFileKey(fi os.FileInfo) (uint64, uint64, bool) { return 0, 0, false }

func platIsEXDEV(err error) bool { return false }

func platOpenDirect(path string) (*os.File, bool) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	return f, false
}
