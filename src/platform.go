package main

// 平台能力层：把「面板跑在什么系统上」这件事收口到一处。
//
// 原始版本是给飞牛 fnOS 的应用包写的，很多功能直接读飞牛自己的东西：
// 应用中心走 appcenter 的 postgres、快捷桌面操作飞牛桌面、公网直连/内网穿透
// 读 /usr/trim/nginx 的配置、存储卷固定在 /vol1。
//
// 剥离成通用 Linux 面板后，这些能力不是「删掉」而是「按环境降级」：
//   - 通用 Linux 上仍能用的：系统总览、体检、硬件、硬盘、Docker、网络、
//     服务、清理、空间分析、威胁防护、通知、设置、SSH 终端
//   - 只有飞牛才有的：应用商店、快捷桌面、公网直连/内网穿透（依赖飞牛网关）
//
// 探测只做一次（进程启动），结果放在 plat 里；路径允许用环境变量覆盖，
// 方便在非标准发行版上把面板接到自己的目录结构。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type Platform struct {
	FnOS      bool   // 是否飞牛 fnOS
	VolRoot   string // 存储卷根：飞牛 /vol1，其它发行版 /
	DockerDir string // Docker 数据目录，用于「哪些 mount 属于容器卷」的判断
	AppsDir   string // 飞牛的应用安装目录 /var/apps
	TrimEtc   string // 飞牛系统配置 /usr/trim/etc
	NginxConf string // 飞牛网关的 nginx conf.d
	NginxLog  string // 飞牛网关的 access.log
	AppID     string // 本应用在飞牛里的包名（快捷桌面/自升级要用）
	Version   string
}

var plat = Platform{
	VolRoot:   "/",
	DockerDir: "/var/lib/docker",
	AppsDir:   "/var/apps",
	TrimEtc:   "/usr/trim/etc",
	NginxConf: "/usr/trim/nginx/conf/conf.d",
	NginxLog:  "/usr/trim/nginx/logs/access.log",
	AppID:     "xpanel",
}

func detectPlatform() {
	// 判据取「飞牛一定有、普通发行版一定没有」的文件：
	// 网关配置文件在飞牛上必然存在，且不依赖应用中心是否装了东西。
	if _, err := os.Stat("/usr/trim/etc/network_gateway_setting.conf"); err == nil {
		plat.FnOS = true
	} else if _, err := os.Stat("/usr/trim"); err == nil {
		// 兜底：trim 目录在但网关配置被删（用户改过配置）也算飞牛
		plat.FnOS = true
	}
	// 显式覆盖：XPANEL_PLATFORM=generic 可在飞牛上模拟「普通 Linux」，
	// 用来验证降级逻辑；=fnos 则相反（例如飞牛装在非标准路径）。
	switch strings.ToLower(strings.TrimSpace(os.Getenv("XPANEL_PLATFORM"))) {
	case "generic", "linux":
		plat.FnOS = false
	case "fnos", "trim":
		plat.FnOS = true
	}
	if v := strings.TrimSpace(os.Getenv("XPANEL_VOL_ROOT")); v != "" {
		plat.VolRoot = v
	} else if plat.FnOS {
		if _, err := os.Stat("/vol1"); err == nil {
			plat.VolRoot = "/vol1"
		}
	}
	if v := strings.TrimSpace(os.Getenv("XPANEL_DOCKER_DIR")); v != "" {
		plat.DockerDir = v
	}
	if v := strings.TrimSpace(os.Getenv("XPANEL_APPS_DIR")); v != "" {
		plat.AppsDir = v
	}
	plat.Version = version
}

// 归一化路径：飞牛上 /vol1/@appdata/x 与普通 Linux 上 /var/lib/x 不是一回事，
// 所以只在「飞牛路径确实存在」时才用，否则让调用方拿到空串去走通用逻辑。
func volPath(rel string) string {
	p := filepath.Join(plat.VolRoot, rel)
	if plat.VolRoot == "/" {
		return strings.TrimPrefix(p, "//")
	}
	return p
}

// 判断某个飞牛专有能力在当前环境是否可用；不可用时给出人话原因和替代做法。
type capability struct {
	key     string // 给前端做导航用的稳定标识
	name    string
	why     string // 为什么不可用
	instead string // 在当前环境里该怎么办
}

var (
	capAppStore = capability{
		key: "appstore", name: "应用商店",
		why:     "应用商店的数据来自飞牛应用中心（appcenter 的数据库与安装目录），普通 Linux 上没有这套东西",
		instead: "用系统的包管理器安装软件（apt / dnf / pacman），或直接用 Docker 页部署容器",
	}
	capQuickDesk = capability{
		key: "quickdesk", name: "快捷桌面",
		why:     "快捷桌面写的是飞牛桌面的图标条目，需要飞牛的文件服务在运行",
		instead: "这块不需要替代：容器在「Docker」页管理、开机自启在「服务」页设置，普通 Linux 没有桌面图标这一层",
	}
	capGateway = capability{
		key: "gateway", name: "公网直连 / 内网穿透",
		why:     "这两个页读的是飞牛统一网关的 nginx 配置、证书清单与访问日志",
		instead: "自己配 Nginx / Caddy 做反代，或用 frp / Cloudflare Tunnel 之类的外网穿透",
	}
)

func capsAll() []capability { return []capability{capAppStore, capQuickDesk, capGateway} }

func capEnabled(c capability) bool {
	switch c.key {
	case "appstore", "quickdesk", "gateway":
		return plat.FnOS
	}
	return true
}

// capErr 返回给接口用：404 太模糊、500 太吓人，用 200 + ok:false 让前端能原样展示原因
func capErr(c capability) error {
	return &capabilityError{c: c}
}

type capabilityError struct{ c capability }

func (e *capabilityError) Error() string {
	return "当前环境不支持「" + e.c.name + "」：" + e.c.why + "；可以改用：" + e.c.instead
}

func isCapErr(err error) (*capabilityError, bool) {
	var ce *capabilityError
	if errors.As(err, &ce) {
		return ce, true
	}
	return nil, false
}

// requireFnOS 给那些「整体依赖飞牛」的 handler 用，进函数第一行就挡掉
func requireFnOS(c capability) error {
	if !capEnabled(c) {
		return capErr(c)
	}
	return nil
}
