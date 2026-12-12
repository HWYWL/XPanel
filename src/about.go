package main

// 关于产品：只报构建信息与本机事实，不依赖任何外部环境。

import (
	"net/http"
	"os"
	"runtime"
)

func apiAbout(w http.ResponseWriter, r *http.Request) {
	// 二进制 mtime 就是这次部署的时间：不用额外落一份「安装时间」状态
	compiled := ""
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			compiled = fi.ModTime().Format("2006-01-02 15:04")
		}
	}
	ok(w, map[string]any{
		"version":  version,
		"build":    buildNum,
		"compiled": compiled,
		"go":       runtime.Version(),
		"host":     hostname(),
		"os":       osPrettyName(),
		"kernel":   kernelRelease(),
		"arch":     archName(),
		"uptime":   uptimeText(),
		"cores":    cpuCores(),
		"mem":      fmtBytes(readMemInfo().Total),
		"data_dir": dataDir,
	})
}
