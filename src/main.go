package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

//go:embed web
var webFS embed.FS

var (
	version  = "1.2.5"
	buildNum = "dev"
	dataDir  string
)

// main() 在 main_desktop.go（桌面/服务器进程入口）。鸿蒙构建里没有命令行参数这回事，
// 入口是 ohos.go 里的 XPStart，见 main_ohos.go。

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
	h("/api/st/live", apiStLive)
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
