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
	"runtime"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

var (
	version  = "1.1.0"
	buildNum = "dev"
	dataDir  string
)

func main() {
	// 桌面版（Windows / macOS）是「客户端」：只服务本机浏览器，所以默认绑回环、
	// 启动后自动开浏览器、也不需要登录。Linux 保持服务器形态（0.0.0.0 + 鉴权）。
	desktop := runtime.GOOS != "linux"
	defListen := "0.0.0.0:8686"
	if desktop {
		defListen = "127.0.0.1:8686"
	}
	listen := flag.String("listen", env("XPANEL_LISTEN", defListen),
		"监听地址：桌面版默认 127.0.0.1:8686，服务器默认 0.0.0.0:8686")
	sock := flag.String("sock", env("XPANEL_SOCK", ""), "unix socket 路径（可选）")
	open := flag.Bool("open", true, "启动后自动打开浏览器（有内嵌窗口时不生效）")
	window := flag.Bool("window", true, "用自己的窗口打开（需带 -tags window 构建；起不来自动退回浏览器）")
	flag.StringVar(&dataDir, "data", env("XPANEL_DATA_DIR", defaultDataDir()), "数据目录")
	flag.Parse()

	// 只有回环监听才谈得上「客户端形态」。Linux 还要求有图形会话，
	// 否则服务器上（systemd、无 DISPLAY）绑 127.0.0.1 做反代时会被误判成免登录。
	hasGraph := os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	clientMode = env("XPANEL_CLIENT", "") == "1" ||
		(isLoopbackListen(*listen) && (desktop || hasGraph))

	// 服务器上默认不去开浏览器：systemd 里没有图形会话，试了也只是往日志里塞一句失败。
	openSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "open" {
			openSet = true
		}
	})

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
	// 桌面客户端：设置里开了「允许手机访问」就绑 0.0.0.0（局域网要登录），
	// 否则仍然只绑回环。服务器形态原样使用 -listen。
	var serve http.Handler = handler
	if clientMode {
		// 局域网来的请求先过一道闸：开关没开直接拒，开了要求登录；回环照旧免登录
		serve = lanGate(handler)
	}
	addr := initLanAccess(*listen)
	rootHandler = serve
	if err := serveSwitch(addr, serve); err != nil {
		log.Fatalf("listen %s: %v", addr, err)
	}
	log.Printf("XPanel %s listening %s", version, addr)
	if clientMode {
		if lanListening {
			log.Printf("客户端模式：本机免登录；局域网已开放，访问面板需要登录密码")
		} else {
			log.Printf("客户端模式：只监听本机、无需登录；手机访问请在「软件设置 → 网络」里打开")
		}
	}

	// 桌面版默认用自己的窗口，不甩一个浏览器标签页给用户。
	// 窗口机制是 Wails v3（Windows/macOS 默认产物就带 window 标签，Linux 桌面另有
	// xpanel-desktop-* 变体）。窗口一关就等于退出程序——不然服务还在后台跑，
	// 用户会以为没关掉。
	if *window && windowSupported() {
		if err := runAppWindow(browserURL(addr), "XPanel"); err == nil {
			log.Printf("窗口已关闭，退出")
			os.Exit(0)
		} else {
			log.Printf("内嵌窗口起不来（%v），改用浏览器", err)
		}
	}
	if *open && (clientMode || desktop || openSet) {
		go openUILater(browserURL(addr))
	}
	// 监听已经交给 serveSwitch 管（开关局域网访问时会整体换一次），
	// 这里只需要把进程挂住；unix socket 那条如果真的出错就退出。
	if len(errs) > 0 {
		log.Fatal(<-errs)
	}
	select {}
}

// isLoopbackListen 判断监听地址是不是只有本机能访问
func isLoopbackListen(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	switch host {
	case "localhost":
		return true
	case "", "0.0.0.0", "::":
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// browserURL 把 0.0.0.0 这类「所有地址」换成回环，否则浏览器打不开
func browserURL(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

// openUILater 等监听真正就绪再开浏览器，否则会撞上一个「连接被拒绝」的页面
func openUILater(u string) {
	time.Sleep(500 * time.Millisecond)
	if err := openBrowser(u); err != nil {
		log.Printf("没能自动打开浏览器（%v），手动访问 %s", err, u)
		return
	}
	log.Printf("已在浏览器打开 %s", u)
}

// defaultDataDir 默认放 /var/lib/xpanel：面板以 root 跑时的标准位置。
// 普通用户直接跑（开发调试）时退回家目录，不要求 sudo 才能启动。
func defaultDataDir() string {
	// Windows 没有 /var/lib 这种系统目录：那个绝对路径会被当成「当前盘符下的 var\lib」，
	// 提权跑的时候还真能建成功，于是数据散落在 C:\var\lib\xpanel，换个权限跑又变成
	// 另一个目录——装给别人的客户端不能这样。桌面应用按惯例用 %LOCALAPPDATA%\XPanel。
	if runtime.GOOS == "windows" {
		if la := os.Getenv("LOCALAPPDATA"); la != "" {
			cur := filepath.Join(la, "XPanel")
			if pathIsDir(cur) {
				return cur
			}
			// 老版本可能已经写在 <用户目录>\.xpanel 或 <系统盘>\var\lib\xpanel，
			// 那里有数据就继续用，别让升级上来的用户以为配置丢了。
			for _, old := range windowsLegacyDataDirs() {
				if pathIsDir(old) {
					return old
				}
			}
			return cur
		}
	}

	// macOS 上 /var/lib 要 root，普通用户跑不起来；桌面应用的惯例是 ~/Library
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dir := filepath.Join(home, "Library", "Application Support", "XPanel")
			if pathIsDir(dir) {
				return dir
			}
			if old := filepath.Join(home, ".xpanel"); pathIsDir(old) {
				return old // 之前跑过命令行版就沿用，别丢配置
			}
			if err := os.MkdirAll(dir, 0o700); err == nil {
				return dir
			}
			return filepath.Join(home, ".xpanel")
		}
	}

	// OpenWrt 的 /var 是 /tmp 的软链（tmpfs），重启就没了：装在那里等于每次开机都要重填主机。
	// 它的 overlay 里能持久写的只有 /etc 与 /root，按惯例放 /etc/xpanel。
	if pathIsFile("/etc/openwrt_release") {
		dir := "/etc/xpanel"
		if pathIsDir(dir) {
			return dir
		}
		if err := os.MkdirAll(dir, 0o700); err == nil {
			return dir
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, ".xpanel")
		}
	}

	const sysDir = "/var/lib/xpanel"
	if err := os.MkdirAll(sysDir, 0o700); err == nil {
		return sysDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".xpanel")
	}
	return filepath.Join(os.TempDir(), "xpanel")
}

// pathIsFile 判一个文件在不在（不跟软链深究，够用）
func pathIsFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

// windowsLegacyDataDirs 是 Windows 上老版本可能用过的数据目录，只用于兼容读取。
func windowsLegacyDataDirs() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".xpanel"))
	}
	if sd := os.Getenv("SystemDrive"); sd != "" {
		out = append(out, filepath.Join(sd+string(os.PathSeparator), "var", "lib", "xpanel"))
	}
	return out
}

func pathIsDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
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
	h("/api/docker/updates/state", apiDkUpdatesState)
	h("/api/docker/dirlist", apiDkDirList)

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
	h("/api/update/check", apiUpdateCheck)
	h("/api/notify", apiNotify)
	h("/api/notify/read", apiNotifyRead)
	h("/api/notify/process", apiNotifyProcess)
	h("/api/notify/clear", apiNotifyClear)
	h("/api/settings", apiSettings)
	h("/api/settings/save", apiSettingsSave)
	// 软件设置（通用 / 通知 / AI 助手 / 网络 四页签）
	h("/api/settings2", apiSettings2)
	// 局域网访问开关（桌面客户端给手机开的口子）
	h("/api/lan", apiLan)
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
	h("/api/ssh/hosts", apiSshHosts)
	h("/api/ssh/host/save", apiSshHostSave)
	h("/api/ssh/host/delete", apiSshHostDelete)
	h("/api/ssh/test", apiSshTest)

	// 数据源：看本机，还是 SSH 连到另一台机器上看它
	h("/api/host", apiHostState)
	h("/api/host/select", apiHostSelect)
	h("/api/host/reconnect", apiHostReconnect)
	// 客户端首页的「我的主机」：一次拿回每台的实时概况，不切换当前数据源
	h("/api/hosts/overview", apiHostsOverview)

	h("/api/about", apiAbout)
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
