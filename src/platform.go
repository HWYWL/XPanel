package main

// 运行路径：各发行版 / NAS 的目录差异只收口在这里。
//
// 两个值都可以用环境变量覆盖，默认值就是通用 Linux 的标准位置：
//   XPANEL_VOL_ROOT     存储卷根，默认 /
//   XPANEL_DOCKER_DIR   Docker 数据目录，默认 /var/lib/docker
//
// 只在进程启动时读一次，结果放在 plat 里；运行时不再重复解析环境变量。

import (
	"os"
	"strings"
)

type Platform struct {
	VolRoot   string // 存储卷根（目录浏览器、清理范围的上界）
	DockerDir string // Docker 数据目录，用于把容器 overlay 从「磁盘」列表里排除
}

var plat = Platform{
	VolRoot:   "/",
	DockerDir: "/var/lib/docker",
}

func detectPlatform() {
	if v := strings.TrimSpace(os.Getenv("XPANEL_VOL_ROOT")); v != "" {
		plat.VolRoot = v
	}
	if v := strings.TrimSpace(os.Getenv("XPANEL_DOCKER_DIR")); v != "" {
		plat.DockerDir = v
	}
}
