package main

import (
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

var (
	version  = "1.0.0"
	buildNum = "dev"
	dataDir  string
)

func main() {
	listen := flag.String("listen", env("XPANEL_LISTEN", "0.0.0.0:8686"), "监听地址，默认 0.0.0.0:8686（面板自带登录鉴权）")
	sock := flag.String("sock", env("XPANEL_SOCK", ""), "unix socket 路径（可选）")
	flag.StringVar(&dataDir, "data", env("XPANEL_DATA_DIR", defaultDataDir()), "数据目录")
	flag.Parse()

	detectPlatform()
	initUpdateRepo()
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatalf("数据目录 %s 建不出来：%v（用 -data 指定一个可写目录，或 XPANEL_DATA_DIR）", dataDir, err)
	}
	loadAuth()

	loadSettings()
	loadPowerCfg()
	loadDkSet()
	loadDkOps()
	loadNotify()
	loadSecState()
	loadSshHosts()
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
	// 快捷桌面只存在于飞牛：普通 Linux 上跳过，别白跑一遍
	if plat.FnOS {
		go func() {
			time.Sleep(3 * time.Second)
			qdReconcile()
			qdRestoreIcons()
		}()
	}
	startupCheckup()
	// 预热：公网 IP 要串外网（最坏 7 秒），Docker 概览要跑 docker CLI（2~4 秒），
	// 都放到后台，用户点开首页时不用等冷启动。
	startDockerSampler()
	go func() {
		time.Sleep(800 * time.Millisecond)
		pubIPCached()
	}()
	go warmOverview()

	mux := http.NewServeMux()
	registerAuthRoutes(mux)
	registerAPI(mux)
	// 终端走 WebSocket，不能套 h() 那层 JSON 头，单独挂
	registerTermRoutes(mux)

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", spaHandler(static))

	errs := make(chan error, 2)
	// 反代前缀（可选）：自己挂 nginx 时若保留了子路径，用 XPANEL_PREFIX 告诉面板先剥掉
	prefix := env("XPANEL_PREFIX", "")
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if prefix != "" && strings.HasPrefix(r.URL.Path, prefix) {
			r.URL.Path = strings.TrimPrefix(r.URL.Path, prefix)
			if r.URL.Path == "" {
				r.URL.Path = "/"
			}
		}
		authGate(mux).ServeHTTP(w, r)
	})

	if *sock != "" {
		_ = os.Remove(*sock)
		ln, err := net.Listen("unix", *sock)
		if err != nil {
			log.Printf("unix socket %s: %v", *sock, err)
		} else {
			_ = os.Chmod(*sock, 0o666)
			log.Printf("listening unix:%s", *sock)
			go func() { errs <- (&http.Server{Handler: handler}).Serve(ln) }()
		}
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("listen %s: %v", *listen, err)
	}
	log.Printf("XPanel %s listening %s（飞牛环境=%v）", version, *listen, plat.FnOS)
	go func() { errs <- (&http.Server{Handler: handler}).Serve(ln) }()
	log.Fatal(<-errs)
}

// defaultDataDir 默认放 /var/lib/xpanel：面板以 root 跑时的标准位置。
// 普通用户直接跑（开发调试）时退回家目录，不要求 sudo 才能启动。
func defaultDataDir() string {
	const sysDir = "/var/lib/xpanel"
	if err := os.MkdirAll(sysDir, 0o700); err == nil {
		return sysDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".xpanel")
	}
	return "/tmp/xpanel"
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func registerAuthRoutes(mux *http.ServeMux) {
	j := func(path string, fn func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			fn(w, r)
		})
	}
	j("/api/auth/status", apiAuthStatus)
	j("/api/auth/setup", apiAuthSetup)
	j("/api/auth/login", apiAuthLogin)
	j("/api/auth/logout", apiAuthLogout)
	j("/api/auth/me", apiAuthMe)
	j("/api/auth/password", apiAuthPassword)
}

// 平台能力：前端用它决定导航显示哪些页、以及给不可用的页面写什么空态
func apiPlatform(w http.ResponseWriter, r *http.Request) {
	caps := make([]map[string]any, 0, 4)
	for _, c := range capsAll() {
		caps = append(caps, map[string]any{
			"key": c.key, "name": c.name, "ok": capEnabled(c),
			"why": c.why, "instead": c.instead,
		})
	}
	ok(w, map[string]any{
		"fnos": plat.FnOS, "vol_root": plat.VolRoot,
		"app_id": plat.AppID, "version": version,
		"caps": caps,
	})
}

func registerAPI(mux *http.ServeMux) {
	h := func(path string, fn func(http.ResponseWriter, *http.Request)) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("panic %s: %v", path, rec)
					writeJSON(w, 500, map[string]any{"ok": false, "error": fmt.Sprint(rec)})
				}
			}()
			fn(w, r)
		})
	}

	// hFn 给「只有飞牛才有」的接口：环境不支持时直接回一句人话，不让它去读不存在的路径
	hFn := func(path string, c capability, fn func(http.ResponseWriter, *http.Request)) {
		h(path, func(w http.ResponseWriter, r *http.Request) {
			if err := requireFnOS(c); err != nil {
				fail(w, err)
				return
			}
			fn(w, r)
		})
	}

	h("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"ok": true, "app": "xpanel", "version": version, "build": buildNum, "time": time.Now().Unix()})
	})
	h("/api/overview", apiOverview)
	h("/api/screen", apiScreen)
	h("/api/checkup", apiCheckup)
	h("/api/checkup/run", apiCheckupRun)
	h("/api/hardware", apiHardware)
	h("/api/hardware/live", apiHwLive)
	h("/api/hardware/trend", apiHwTrend)
	h("/api/hardware/power", apiPower)
	h("/api/hardware/power/price", apiPowerPrice)
	h("/api/hardware/stress/status", apiStressStatus)
	h("/api/hardware/stress/start", apiStressStart)
	h("/api/hardware/stress/stop", apiStressStop)
	h("/api/hardware/stress/pause", apiStressPause)
	h("/api/hardware/stress/history", apiStressHistory)
	h("/api/hardware/usb", apiHwUSB)
	h("/api/hardware/usb/verify", apiHwUSBVerify)
	h("/api/hardware/usb/verify/status", apiHwUSBVerifyStatus)
	h("/api/hardware/usb/verify/stop", apiHwUSBVerifyStop)
	h("/api/hardware/klog", apiHwKlog)
	h("/api/hardware/journal", apiHwJournal)
	h("/api/disk", apiDisk)
	h("/api/st", apiStorage)
	h("/api/st/smart", apiStorageSmart)
	h("/api/st/scan", apiStScan)
	h("/api/st/speed", apiStSpeed)
	h("/api/st/scrub", apiStScrub)
	h("/api/st/snap/delete", apiStSnapDelete)
	h("/api/st/selftest", apiStSelfTest)
	h("/api/docker", apiDocker)
	h("/api/docker/action", apiDockerAction)

	// Docker 管理页（七页签）
	h("/api/docker/overview", apiDkOverview)
	h("/api/docker/containers", apiDkContainers)
	h("/api/docker/container", apiDkContainer)
	h("/api/docker/container/logs", apiDkContainerLogs)
	h("/api/docker/container/action", apiDkContainerAction)
	h("/api/docker/container/create", apiDkContainerCreate)
	h("/api/docker/container/auto", apiDkAutoCtr)
	h("/api/docker/images", apiDkImages)
	h("/api/docker/images/action", apiDkImageAction)
	h("/api/docker/images/pull", apiDkPull)
	h("/api/docker/jobs", apiDkJobs)
	h("/api/docker/networks", apiDkNetworks)
	h("/api/docker/projects", apiDkProjects)
	h("/api/docker/project/file", apiDkProjectFile)
	h("/api/docker/project/action", apiDkProjectAction)
	h("/api/docker/project/create", apiDkProjectCreate)
	h("/api/docker/ops", apiDkOps)
	h("/api/docker/ops/clear", apiDkOpsClear)
	h("/api/docker/settings", apiDkSettings)
	h("/api/docker/settings/save", apiDkSettingsSave)
	h("/api/docker/mirrors", apiDkMirrors)
	h("/api/docker/mirrors/save", apiDkMirrorsSave)
	h("/api/docker/mirrors/test", apiDkMirrorsTest)
	h("/api/docker/mirrors/sync", apiDkMirrorsSync)
	h("/api/docker/updates/check", apiDkUpdatesCheck)
	h("/api/docker/dirlist", apiDkDirList)

	// 快捷桌面（飞牛桌面图标）
	hFn("/api/docker/desktop", capQuickDesk, apiQdDesk)
	hFn("/api/docker/desktop/toggle", capQuickDesk, apiQdToggle)
	hFn("/api/docker/desktop/place", capQuickDesk, apiQdPlace)
	hFn("/api/docker/desktop/ports", capQuickDesk, apiQdPorts)
	hFn("/api/docker/desktop/icon", capQuickDesk, apiQdIcon)
	hFn("/api/docker/desktop/icon/auto", capQuickDesk, apiQdIconAuto)
	hFn("/api/docker/desktop/icon/path", capQuickDesk, apiQdIconPath)
	hFn("/api/docker/desktop/icon/data", capQuickDesk, apiQdIconData)
	hFn("/api/docker/desktop/dirlist", capQuickDesk, apiQdDirList)
	hFn("/api/docker/icon", capQuickDesk, apiQdCtrIcon)
	hFn("/api/docker/desktop/view", capQuickDesk, apiQdView)
	h("/api/services", apiServices)
	h("/api/services/act", apiSvcAct)
	h("/api/network", apiNetwork)
	h("/api/net/conns", apiNetConns)
	h("/api/net/hist", apiNetHist)
	h("/api/net/threats", apiNetThreats)
	h("/api/net/bans", apiNetBans)
	h("/api/net/dispose", apiNetDispose)
	h("/api/net/threats/clear", apiNetThreatClear)
	h("/api/netdiag", apiNetdiag)
	h("/api/nd/reach", apiNDReach)
	h("/api/nd/reach/fix", apiNDReachFix)
	h("/api/nd/speed", apiNDSpeed)
	h("/api/nd/speed/start", apiNDSpeedStart)
	h("/api/nd/speed/stop", apiNDSpeedStop)
	h("/api/nd/speed/set", apiNDSpeedSet)
	h("/api/nd/traffic", apiNDTraffic)
	h("/api/nd/traffic/ctl", apiNDTrafficCtl)
	h("/api/nd/trace", apiNDTrace)
	h("/api/nd/lan", apiNDLan)
	h("/api/nd/tool", apiNDTool)
	h("/api/nd/capture", apiNDCapture)
	h("/api/nd/capture/start", apiNDCaptureStart)
	h("/api/nd/capture/stop", apiNDCaptureStop)
	h("/api/nd/capture/del", apiNDCaptureDel)
	h("/api/nd/capture/dl", apiNDCaptureDownload)
	h("/api/security", apiSecurity)
	h("/api/sec/overview", apiSecOverview)
	h("/api/sec/ignore", apiSecIgnore)
	h("/api/sec/scan", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			apiSecScanRun(w, r)
			return
		}
		apiSecScanGet(w, r)
	})
	h("/api/sec/quarantine", apiSecQuarantine)
	h("/api/sec/realtime", apiSecRealtime)
	h("/api/sec/timeline", apiSecTimeline)
	h("/api/cleanup/scan", apiCleanScan)
	h("/api/cleanup/run", apiCleanRun)
	h("/api/cleanup/scope", apiCleanScope)
	h("/api/cleanup/history", apiCleanHistory)
	h("/api/space/overview", apiSpOverview)
	h("/api/space/summary", apiSpSummary)
	h("/api/space/scan", apiSpScan)
	h("/api/space/trash", apiSpTrash)
	h("/api/space/trash/restore", apiSpTrashRestore)
	h("/api/space/trash/purge", apiSpTrashPurge)
	h("/api/space/maint", apiSpMaint)
	hFn("/api/apps", capAppStore, apiApps)
	hFn("/api/appicon", capAppStore, apiAppIcon)

	// 应用商店（多软件源：默认 fnOS Apps，可增删改）
	hFn("/api/appstore/list", capAppStore, apiStList)
	h("/api/update/check", apiUpdateCheck)
	hFn("/api/appstore/installed", capAppStore, apiStInstalled)
	hFn("/api/appstore/config", capAppStore, apiStConfig)
	hFn("/api/appstore/install", capAppStore, apiStInstall)
	hFn("/api/appstore/upgrade", capAppStore, apiStUpgrade)
	hFn("/api/appstore/uninstall", capAppStore, apiStUninstall)
	hFn("/api/appstore/task", capAppStore, apiStTask)
	hFn("/api/appstore/icon", capAppStore, apiStIcon)
	h("/api/notify", apiNotify)
	h("/api/notify/read", apiNotifyRead)
	h("/api/notify/process", apiNotifyProcess)
	h("/api/notify/clear", apiNotifyClear)
	h("/api/settings", apiSettings)
	h("/api/settings/save", apiSettingsSave)
	// 软件设置（照牛管家四页签：通用 / 通知 / AI 助手 / 网络）
	h("/api/settings2", apiSettings2)
	h("/api/notify/channels", apiChList)
	h("/api/notify/channels/save", apiChSave)
	h("/api/notify/channels/delete", apiChDelete)
	h("/api/notify/channels/toggle", apiChToggle)
	h("/api/notify/channels/test", apiChTest)
	h("/api/notify/brief", apiNotifyBrief)
	h("/api/ai", apiAiGet)
	h("/api/ai/save", apiAiSave)
	h("/api/ai/test", apiAiTest)
	h("/api/ai/models", apiAiModels)
	h("/api/ai/ask", apiAiAsk)
	h("/api/proxy/test", apiProxyTest)
	h("/api/screen/state", apiScreenState)
	h("/api/screen/auth", apiScreenAuth)
	h("/api/diag/export", apiDiagExport)
	h("/api/migrate/export", apiMigrateExport)
	h("/api/migrate/import", apiMigrateImport)
	hFn("/api/remote", capGateway, apiRemote)
	hFn("/api/remote/overview", capGateway, apiRemoteOverview)
	hFn("/api/remote/tunnels", capGateway, apiRemoteTunnels)
	hFn("/api/remote/cert/export", capGateway, apiRemoteCertExport)
	hFn("/api/remote/ip/refresh", capGateway, apiRemoteIPRefresh)
	h("/api/ssh/hosts", apiSshHosts)
	h("/api/ssh/host/save", apiSshHostSave)
	h("/api/ssh/host/delete", apiSshHostDelete)
	h("/api/ssh/test", apiSshTest)
	h("/api/about", apiAbout)
	h("/api/platform", apiPlatform)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
}

func ok(w http.ResponseWriter, v any) {
	writeJSON(w, 200, map[string]any{"ok": true, "data": v})
}

func dataPath(name string) string { return filepath.Join(dataDir, name) }

// startupCheckup 启动后先跑一次体检，首页健康度不是空的；之后每 30 分钟刷新
func startupCheckup() {
	go func() {
		time.Sleep(2 * time.Second)
		for {
			res := checkupResult()
			checkMu.Lock()
			lastCheck = &res
			checkMu.Unlock()
			persistCheck(&res)
			time.Sleep(30 * time.Minute)
		}
	}()
}
