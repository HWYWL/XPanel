package main

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"
)

var (
	// 本机有没有可监控的东西（localOK）。Linux 服务器/桌面为 true；鸿蒙客户端跑在手机上，
	// 没有 systemd、docker、磁盘这些，前端该走「控制台」形态（引导去连主机）。
	// ohos.go 在鸿蒙构建里把它置 false。
	localOK = runtime.GOOS == "linux"

	// 报给前端的平台名，用于「面板跑在 X 上 · 本机数据读不全」那句话
	platformName = runtime.GOOS
)

// bootCore 是进程级初始化：建数据目录、加载各模块的持久化状态、拉起后台采样器。
//
// 抽出来是为了让「桌面进程」和「鸿蒙原生库」走同一条路 —— 鸿蒙那边的 Go 代码是
// 被 ArkTS 以 c-archive 形式加载进同一个进程的（见 ohos.go），没有 main() 可用，
// 两边要是各写一份初始化，行为迟早会分叉。
func bootCore() error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("数据目录 %s 建不出来：%w", dataDir, err)
	}
	loadAuth()

	loadSettings()
	loadPowerCfg()
	loadDkSet()
	loadDkOps()
	loadNotify()
	loadSecState()
	loadSshHosts()
	loadSrc()
	initCheckCache()
	startSampler()
	startWatcher()
	startRealtimeWatcher()
	startTimelineCron()
	startNetSampler()
	startStorageSampler()
	startNDBackground()
	startSvcSampler()
	startHwSampler()
	startDkSampler()
	startSpaceCron()
	startNotifyCron()
	startupCheckup()
	// 预热：公网 IP 要串外网（最坏 7 秒），Docker 概览要跑 docker CLI（2~4 秒），
	// 都放到后台，用户点开首页时不用等冷启动。
	startDockerSampler()
	go func() {
		time.Sleep(800 * time.Millisecond)
		pubIPCached()
	}()
	go warmOverview()
	warmHostCards()
	return nil
}

// buildHandler 建整条 HTTP 链路：接口 + 终端 + SPA 静态资源，外面套反代前缀和鉴权。
// 局域网那道闸（lanGate）不在这里加，由调用方决定 —— 服务器形态不需要，
// 桌面/鸿蒙这种「客户端形态」才要。
func buildHandler() (http.Handler, error) {
	mux := http.NewServeMux()
	registerAuthRoutes(mux)
	registerAPI(mux)
	// 终端走 WebSocket，不能套 h() 那层 JSON 头，单独挂
	registerTermRoutes(mux)

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, err
	}
	mux.Handle("/", spaHandler(static))

	// 反代前缀（可选）：自己挂 nginx 时若保留了子路径，用 XPANEL_PREFIX 告诉面板先剥掉
	prefix := env("XPANEL_PREFIX", "")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if prefix != "" && strings.HasPrefix(r.URL.Path, prefix) {
			r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			if r.URL.Path == "" {
				r.URL.Path = "/"
			}
		}
		authGate(mux).ServeHTTP(w, r)
	}), nil
}
