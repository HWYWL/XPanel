package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* 局域网访问（桌面客户端专用）

   桌面版是「客户端」形态：进程跑在用户自己电脑上，同机的窗口/浏览器免登录。
   手机、平板要打开同一块面板，就得从局域网连进来，而这台电脑默认只监听回环。

   这里做两件事：
   1. 一个开关（设置 → 网络 → 允许手机访问）。打开时把监听从 127.0.0.1 换成
      0.0.0.0，关掉再换回来，不用重启程序；
   2. 一道闸：局域网来的请求必须登录（开关没开时直接拒绝），回环放行。
      开关没开的时候端口根本不存在，扫描器也看不到，比「绑着但回 403」干净。

   服务器形态（Linux、systemd）不走这里：那边本来就监听 0.0.0.0 且全局要求登录。 */

type lanCtxKey struct{}

// lanForcedAuth 这条请求来自局域网，必须走登录态。
// /api/auth/status 靠它把 no_auth 报成 false，前端才会弹登录页而不是直接进面板。
func lanForcedAuth(r *http.Request) bool {
	v, _ := r.Context().Value(lanCtxKey{}).(bool)
	return v
}

// authNoAuthReq 是 authNoAuth 的「按请求」版本：本机免登录，局域网不免。
func authNoAuthReq(r *http.Request) bool { return authNoAuth() && !lanForcedAuth(r) }

func withLanAuth(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), lanCtxKey{}, true))
}

func isLoopbackIP(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && p.IsLoopback()
}

// lanPublicPath 局域网未登录时也放行的路径：登录页自己要用到的资源和鉴权接口。
func lanPublicPath(p string) bool {
	switch p {
	case "/login.html", "/login.js", "/auth.css", "/style.css",
		"/api/auth/status", "/api/auth/login", "/api/auth/setup", "/api/auth/logout",
		"/api/ping", "/favicon.ico", "/favicon.svg", "/apple-touch-icon.png",
		"/assets/logo.svg":
		return true
	}
	return false
}

/* ---------------- 闸 ---------------- */

func lanGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isLoopbackIP(clientIP(r)) {
			next.ServeHTTP(w, r)
			return
		}
		if !getSettings().LanAccess {
			lanDeny(w, r, "这台电脑没有开放局域网访问",
				"在电脑上打开 XPanel → 软件设置 → 网络，把「允许手机访问」打开，再用这里显示的地址连。")
			return
		}
		if !authInitialized() {
			lanDeny(w, r, "还没有设置访问密码",
				"开放局域网访问前，先在电脑上设置一个登录密码：软件设置 → 通用 → 登录账号。")
			return
		}
		if lanPublicPath(r.URL.Path) {
			next.ServeHTTP(w, withLanAuth(r))
			return
		}
		if _, authed := sessionUser(r); authed {
			next.ServeHTTP(w, withLanAuth(r))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, 401, map[string]any{"ok": false, "error": "未登录", "login": true})
			return
		}
		http.Redirect(w, r, "/login.html", http.StatusFound)
	})
}

// lanDeny 拒绝一页说明：API 回 JSON，页面回一张极简的说明卡。
// 手机第一次连错地址时看到的就是这一页，所以文字要说清「下一步去电脑上做什么」。
func lanDeny(w http.ResponseWriter, r *http.Request, title, body string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeJSON(w, 403, map[string]any{"ok": false, "error": title, "hint": body})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="zh-CN"><head><meta charset="UTF-8">
<meta name="viewport" content="width=device-width,initial-scale=1,viewport-fit=cover">
<title>XPanel · %s</title><style>
:root{color-scheme:light}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;
  background:#f6f7f9;color:#14181f;font:14px/1.6 -apple-system,"Segoe UI","PingFang SC","Microsoft YaHei",sans-serif}
.card{max-width:380px;margin:24px;padding:26px 24px;background:#fff;border:1px solid #e2e5ec;border-radius:14px;
  box-shadow:0 12px 30px -22px rgba(20,24,31,.5)}
.b{display:flex;align-items:center;gap:10px;margin-bottom:14px}
.b img{width:30px;height:30px}
.b b{font-size:15px;letter-spacing:.2px}
h1{font-size:16px;margin:0 0 8px}
p{margin:0;color:#5b6472;font-size:13px}
</style></head><body><div class="card">
<div class="b"><img src="/assets/logo.svg" alt=""><b>XPanel</b></div>
<h1>%s</h1><p>%s</p></div></body></html>`, escHTML(title), escHTML(title), escHTML(body))
}

/* ---------------- 监听切换 ---------------- */

// rootHandler 当前对外服务的整条链路（含 lanGate），开关局域网访问时整体换监听要用到它
var rootHandler http.Handler

var (
	listenMu   sync.Mutex
	listenSrv  *http.Server
	listenAddr string
	listenPort int
	// 桌面客户端当前是不是已经开到局域网上了
	lanListening bool
)

func escHTML(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}

// serveSwitch 关掉旧监听、在新地址上起一个，中间那一瞬间的请求会失败一次，
// 前端下一次轮询就恢复了；换监听本来就是个低频操作，不为此再引一套优雅退出。
//
// 注意：同一个端口上「127.0.0.1」和「0.0.0.0」在 Linux/macOS 上不能同时占着，
// 所以直接绑可能 EADDRINUSE，那就先松开旧的再绑；还是不行就把原地址绑回去，
// 免得一次失败的切换把面板弄成彻底连不上。
func serveSwitch(addr string, h http.Handler) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		prev := dropListener()
		ln, err = net.Listen("tcp", addr)
		if err != nil {
			if prev != "" {
				if ln2, e2 := net.Listen("tcp", prev); e2 == nil {
					startServing(ln2, h)
				}
			}
			return err
		}
	}
	startServing(ln, h)
	return nil
}

// startServing 接管新监听，并把上一个（如果还在）优雅关掉：
// 触发切换的那条请求还在旧监听上处理，Close 会把它的响应掐掉，Shutdown 会等它写完。
func startServing(ln net.Listener, h http.Handler) {
	srv := &http.Server{Handler: h}
	listenMu.Lock()
	old := listenSrv
	listenSrv = srv
	listenAddr = ln.Addr().String()
	listenMu.Unlock()
	go func() { _ = srv.Serve(ln) }()
	if old != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = old.Shutdown(ctx)
		}()
	}
}

// dropListener 立刻松开当前监听并返回它原来的地址（失败重试用）。
func dropListener() string {
	listenMu.Lock()
	old := listenSrv
	addr := listenAddr
	listenSrv = nil
	listenMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return addr
}

// applyLanAccess 按设置把监听换成 0.0.0.0 或 127.0.0.1。
// 只有桌面客户端形态需要切；服务器形态本来就监听所有网卡。
func applyLanAccess(on bool, h http.Handler) error {
	if !clientMode || listenPort == 0 {
		return nil
	}
	if on == lanListening {
		return nil
	}
	host := "127.0.0.1"
	if on {
		host = "0.0.0.0"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(listenPort))
	if err := serveSwitch(addr, h); err != nil {
		return errors.New("端口 " + strconv.Itoa(listenPort) + " 被占用或没有权限：" + err.Error())
	}
	lanListening = on
	log.Printf("局域网访问：%s", map[bool]string{true: "已开放（" + addr + "，需要登录）", false: "已关闭（仅本机）"}[on])
	return nil
}

// virtualIface 虚拟网卡：WSL、Hyper-V、VMware、Docker 这些地址手机根本连不上，
// 列在「手机打开这个地址」里只会误导人。
func virtualIface(name string) bool {
	n := strings.ToLower(name)
	for _, k := range []string{"vethernet", "vmware", "virtualbox", "hyper-v", "wsl",
		"loopback", "tap-", "tailscale", "zerotier", "docker", "br-", "veth", "utun",
		"awdl", "llw", "bridge", "vboxnet", "ham"} {
		if strings.Contains(n, k) {
			return true
		}
	}
	return false
}

// lanURLs 这台电脑上可供手机访问的地址（只列内网 IPv4，回环和 IPv6 链路本地没意义）。
// 真实网卡排前面，全是虚拟网卡时再退回去全列，免得一个都不显示。
func lanURLs() []string {
	real, virt := []string{}, []string{}
	ifs, err := net.Interfaces()
	if err != nil {
		return real
	}
	for _, it := range ifs {
		if it.Flags&net.FlagUp == 0 || it.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := it.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.To4() == nil || !ip.IsPrivate() {
				continue
			}
			u := "http://" + net.JoinHostPort(ip.String(), strconv.Itoa(listenPort))
			if virtualIface(it.Name) {
				virt = append(virt, u)
			} else {
				real = append(real, u)
			}
		}
	}
	// 虚拟网卡的地址手机连不上，只在内网地址一个都没有时才退回去显示
	if len(real) == 0 {
		real = virt
	}
	out := real
	// 出口网卡的地址放第一位：UDP「连」一下公网地址就能问到默认路由走哪块网卡，
	// 不会真的发包。有它就不至于把 VPN / 虚拟网卡的地址摆在最前面让人抄错。
	if p := primaryIP(); p != "" {
		for i, u := range out {
			if strings.Contains(u, "//"+p+":") {
				out = append([]string{u}, append(out[:i:i], out[i+1:]...)...)
				break
			}
		}
	}
	return out
}

// primaryIP 默认路由用的本机地址；问不到就返回空串（离线、只有回环）。
func primaryIP() string {
	c, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return ""
	}
	defer c.Close()
	if a, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return a.IP.String()
	}
	return ""
}

// lanInfo 设置页要显示的那点东西
func lanInfo() map[string]any {
	s := getSettings()
	port := listenPort
	urls := []string{}
	if port > 0 {
		urls = lanURLs()
	}
	return map[string]any{
		"enabled":   s.LanAccess,
		"active":    lanListening,
		"port":      port,
		"urls":      urls,
		"has_pass":  authInitialized(),
		"supported": clientMode && port > 0,
	}
}

// apiLan 开关局域网访问。要求先有密码——否则等于把整块面板白送给同一个 Wi-Fi 里的所有人。
func apiLan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if !clientMode {
		fail(w, errors.New("服务器形态默认就对局域网开放，这个开关只在桌面客户端里生效"))
		return
	}
	if in.Enabled && !authInitialized() {
		writeJSON(w, 409, map[string]any{
			"ok": false, "need_pass": true,
			"error": "先设置一个登录密码，否则同一网络里的任何人都能打开这块面板",
		})
		return
	}
	h := rootHandler
	if h == nil {
		fail(w, errors.New("服务还没准备好，稍后再试"))
		return
	}
	if err := applyLanAccess(in.Enabled, h); err != nil {
		fail(w, err)
		return
	}
	settingsMu.Lock()
	settings.LanAccess = in.Enabled
	settingsMu.Unlock()
	saveSettings()
	ok(w, lanInfo())
}

// initLanAccess 启动时按设置决定监听地址：开着就 0.0.0.0，否则回环。
// 返回真正的监听地址，main 里拿它起服务。
func initLanAccess(defaultAddr string) string {
	_, portStr, err := net.SplitHostPort(defaultAddr)
	if err != nil {
		return defaultAddr
	}
	if p, err := strconv.Atoi(portStr); err == nil {
		listenPort = p
	}
	if !clientMode {
		return defaultAddr
	}
	if getSettings().LanAccess {
		lanListening = true
		return net.JoinHostPort("0.0.0.0", portStr)
	}
	return net.JoinHostPort("127.0.0.1", portStr)
}
