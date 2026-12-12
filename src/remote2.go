package main

/* 远程访问三页（访问总览 / 公网直连 / 内网穿透）的数据源。
 *
 * 数据都来自本机真实位置，不编造：
 *   · 网关端口与协议  /usr/trim/etc/network_gateway_setting.conf
 *   · 证书            /usr/trim/etc/network_cert_all.conf（fnOS 自己的证书清单）
 *   · 反向代理规则    /usr/trim/nginx/conf/conf.d/*.conf（location + proxy_pass）
 *   · 今日访问量      /usr/trim/nginx/logs/access.log
 *   · 穿透组件        frpc / cloudflared / ddns-go 进程与可执行文件
 */

import (
	"bufio"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type GatewayConf struct {
	HTTP       int  `json:"http"`
	HTTPS      int  `json:"https"`
	ForceHTTPS bool `json:"force_https"`
	Redirect   bool `json:"redirect"`
}

/* fnosGateway 读 fnOS 网关监听与协议配置；读不到时按默认 5666/5667 兜底 */
func fnosGateway() GatewayConf {
	g := GatewayConf{HTTP: 5666, HTTPS: 5667}
	b, err := os.ReadFile("/usr/trim/etc/network_gateway_setting.conf")
	if err != nil {
		return g
	}
	var v struct {
		Schema struct {
			HTTP  struct{ Port int } `json:"http"`
			HTTPS struct{ Port int } `json:"https"`
		} `json:"schema"`
		ForceHTTPS bool `json:"force_https"`
		Redirect   bool `json:"redirect"`
	}
	if json.Unmarshal(b, &v) != nil {
		return g
	}
	if v.Schema.HTTP.Port > 0 {
		g.HTTP = v.Schema.HTTP.Port
	}
	if v.Schema.HTTPS.Port > 0 {
		g.HTTPS = v.Schema.HTTPS.Port
	}
	g.ForceHTTPS = v.ForceHTTPS
	g.Redirect = v.Redirect
	return g
}

// ---------------- 公网地址与网卡 ----------------

type WanIface struct {
	Name    string `json:"name"`
	V4      string `json:"v4"`
	V6      string `json:"v6"`
	Up      bool   `json:"up"`
	Primary bool   `json:"primary"`
	Public  bool   `json:"public"`
}

type WanInfo struct {
	V4      string     `json:"v4"`
	V4At    int64      `json:"v4_at"`
	V6      string     `json:"v6"`
	Ifaces  []WanIface `json:"ifaces"`
	OnIface bool       `json:"on_iface"`
}

/* wanInfo 汇总外网地址：IPv4 走公网探测（带缓存），IPv6 取网卡上的全局地址 */
func wanInfo() WanInfo {
	w := WanInfo{V4: pubIPCached(), V4At: pubIPAt()}
	ifs := interfaces()
	seen := map[string]bool{}
	for _, i := range ifs {
		if i.Name == "lo" || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") ||
			strings.HasPrefix(i.Name, "veth") || strings.HasPrefix(i.Name, "trim") {
			continue
		}
		ip := i.IP
		if j := strings.Index(ip, "/"); j > 0 {
			ip = ip[:j]
		}
		v6 := i.IP6
		if j := strings.Index(v6, "/"); j > 0 {
			v6 = v6[:j]
		}
		if seen[i.Name] {
			continue
		}
		seen[i.Name] = true
		up := strings.EqualFold(i.State, "up") || strings.EqualFold(i.State, "unknown")
		wi := WanIface{Name: i.Name, V4: ip, V6: v6, Up: up, Primary: w.V4 != "" && ip == w.V4}
		if wi.Primary {
			w.OnIface = true
		}
		if v6 != "" && !strings.HasPrefix(v6, "fe80") {
			if w.V6 == "" {
				w.V6 = v6
			}
		}
		if ip != "" || v6 != "" {
			w.Ifaces = append(w.Ifaces, wi)
		}
	}
	if w.Ifaces == nil {
		w.Ifaces = []WanIface{}
	}
	return w
}

// ---------------- 证书 ----------------

type RemoteCert struct {
	Domain   string   `json:"domain"`
	SAN      []string `json:"san"`
	Path     string   `json:"path"`
	Issuer   string   `json:"issuer"`
	Vendor   string   `json:"vendor"`
	NotAfter int64    `json:"not_after"`
	Days     int      `json:"days"`
	Level    string   `json:"level"`
	Used     bool     `json:"used"`
	State    string   `json:"state"`
	Sub      string   `json:"sub"`
	Scope    string   `json:"scope"`
}

func certIssuer(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return ""
		}
		if blk.Type != "CERTIFICATE" {
			continue
		}
		crt, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return ""
		}
		return crt.Issuer.CommonName
	}
}

/* remoteCerts 读 fnOS 自己的证书清单（比扫目录准：能拿到域名、用途、是否在用） */
func remoteCerts() []RemoteCert {
	var raw []struct {
		Domain      string   `json:"domain"`
		SAN         []string `json:"san"`
		Certificate string   `json:"certificate"`
		ValidTo     int64    `json:"validTo"`
		Used        bool     `json:"used"`
	}
	b, err := os.ReadFile("/usr/trim/etc/network_cert_all.conf")
	out := []RemoteCert{}
	if err == nil && json.Unmarshal(b, &raw) == nil {
		for _, r := range raw {
			c := RemoteCert{Domain: r.Domain, SAN: r.SAN, Path: r.Certificate, Used: r.Used}
			if c.SAN == nil {
				c.SAN = []string{}
			}
			c.NotAfter = r.ValidTo / 1000
			c.Days = int(time.Until(time.Unix(c.NotAfter, 0)).Hours() / 24)
			c.Level = "ok"
			if c.Days < 0 {
				c.Level = "danger"
			} else if c.Days < 15 {
				c.Level = "warn"
			}
			c.Issuer = certIssuer(r.Certificate)
			c.Vendor = "第三方签发"
			switch {
			case r.Domain == "fnOS":
				c.Vendor = "fnOS 自签"
			case strings.HasSuffix(r.Domain, ".fnos.net"):
				c.Vendor = "fnOS Connect"
			case c.Issuer != "":
				c.Vendor = c.Issuer
			}
			if len(c.SAN) > 1 {
				c.Scope = c.SAN[0] + " 等 " + strconv.Itoa(len(c.SAN)) + " 个域名"
			} else if len(c.SAN) == 1 {
				c.Scope = c.SAN[0]
			} else {
				c.Scope = c.Domain
			}
			if c.Used {
				c.State = "在用"
				c.Sub = "网关 HTTPS 正在用它"
			} else {
				c.State = "备用"
				c.Sub = "没有绑定到网关"
			}
			if c.Days < 0 {
				c.State = "已过期"
			}
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		for _, c := range scanCerts() {
			out = append(out, RemoteCert{Domain: c.Subject, SAN: []string{}, Path: c.Path, Issuer: c.Issuer,
				NotAfter: c.NotAfter, Days: c.Days, Level: c.Level, Vendor: c.Issuer, State: "备用", Sub: "目录里找到的证书文件", Scope: c.Subject})
		}
	}
	return out
}

// ---------------- 反向代理规则 ----------------

type ProxyRule struct {
	File     string `json:"file"`
	Loc      string `json:"loc"`
	Upstream string `json:"upstream"`
	Proto    string `json:"proto"`
	Source   string `json:"source"`
	Snippet  string `json:"snippet"`
}

/* proxyRules 扫 fnOS 网关的 conf.d：每个 location + 它的 proxy_pass 算一条转发规则 */
func proxyRules() []ProxyRule {
	files, _ := filepath.Glob("/usr/trim/nginx/conf/conf.d/*.conf")
	out := []ProxyRule{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		loc := ""
		block := []string{}
		for _, line := range strings.Split(string(b), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "location") {
				parts := strings.Fields(l)
				if len(parts) >= 2 {
					loc = strings.Trim(parts[1], "{ ")
					block = []string{strings.TrimSpace(line)}
				}
				continue
			}
			if loc != "" && len(block) < 14 {
				block = append(block, strings.TrimSpace(line))
			}
			if strings.HasPrefix(l, "proxy_pass") && loc != "" {
				v := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(l, "proxy_pass"), ";"))
				// 行尾可能跟着注释（proxy_pass http://x;   # 说明），先切掉
				if i := strings.Index(v, "#"); i > 0 {
					v = strings.TrimSpace(v[:i])
				}
				v = strings.TrimSpace(strings.TrimSuffix(v, ";"))
				// nginx 的 unix socket 写法是 http://unix:/path:，结尾那个冒号是语法，不是地址
				if strings.HasPrefix(v, "http://unix:") || strings.HasPrefix(v, "https://unix:") {
					v = strings.TrimSuffix(v, ":")
				}
				proto := "HTTP"
				if strings.HasPrefix(v, "https://") {
					proto = "HTTPS"
				}
				snippet := strings.Join(block, "\n")
				if len(snippet) > 600 {
					snippet = snippet[:600] + "…"
				}
				out = append(out, ProxyRule{File: filepath.Base(f), Loc: loc, Upstream: v, Proto: proto, Source: "fnOS 内置", Snippet: snippet})
				loc = ""
				block = nil
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Loc < out[j].Loc })
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

// ---------------- 今日访问量 ----------------

type TopIP struct {
	IP      string `json:"ip"`
	Req     int    `json:"req"`
	Blocked int    `json:"blocked"`
	Last    int64  `json:"last"`
	Lan     bool   `json:"lan"`
}

type KV struct {
	K string `json:"k"`
	V int    `json:"v"`
}

type RemoteTraffic struct {
	Req      int     `json:"req"`
	Blocked  int     `json:"blocked"`
	Visitors int     `json:"visitors"`
	Lan      int     `json:"lan"`
	Wan      int     `json:"wan"`
	Bytes    uint64  `json:"bytes"`
	Hours    []int   `json:"hours"`
	Codes    []KV    `json:"codes"`
	TopIPs   []TopIP `json:"top_ips"`
	TopPaths []KV    `json:"top_paths"`
}

func isPrivateIP(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	return p.IsPrivate() || p.IsLoopback() || p.IsLinkLocalUnicast()
}

/* remoteTraffic 解析网关 access.log 中今天的记录 */
func remoteTraffic() RemoteTraffic {
	t := RemoteTraffic{Hours: make([]int, 24), Codes: []KV{}, TopIPs: []TopIP{}, TopPaths: []KV{}}
	f, err := os.Open("/usr/trim/nginx/logs/access.log")
	if err != nil {
		return t
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return t
	}
	// 大日志只读尾部 64MB：今天的数据基本都在末尾
	const tailMax = 64 << 20
	if st.Size() > tailMax {
		_, _ = f.Seek(st.Size()-tailMax, 0)
	}
	now := time.Now()
	day := now.Format("02/Jan/2006")
	ips := map[string]*TopIP{}
	paths := map[string]int{}
	codes := map[string]int{}
	uniq := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, day) {
			continue
		}
		// IP - - [08/Dec/2026:17:44:26 +0800] "GET /path HTTP/1.1" 200 988 ...
		sp := strings.Index(line, " ")
		if sp <= 0 {
			continue
		}
		ip := line[:sp]
		lb := strings.Index(line, "[")
		rb := strings.Index(line, "]")
		if lb < 0 || rb <= lb {
			continue
		}
		ts, err := time.Parse("02/Jan/2006:15:04:05 -0700", line[lb+1:rb])
		if err != nil {
			continue
		}
		if ts.Format("02/Jan/2006") != day {
			continue
		}
		q1 := strings.Index(line, "\"")
		q2 := -1
		if q1 >= 0 {
			q2 = strings.Index(line[q1+1:], "\"")
		}
		if q2 < 0 {
			continue
		}
		reqLine := line[q1+1 : q1+1+q2]
		rest := strings.Fields(line[q1+1+q2+1:])
		status := ""
		size := ""
		if len(rest) >= 1 {
			status = rest[0]
		}
		if len(rest) >= 2 {
			size = rest[1]
		}
		path := ""
		if ps := strings.Fields(reqLine); len(ps) >= 2 {
			path = ps[1]
		}
		if i := strings.Index(path, "?"); i > 0 {
			path = path[:i]
		}
		t.Req++
		t.Hours[ts.Hour()]++
		codes[status]++
		blk := status == "403" || status == "444" || status == "429"
		if blk {
			t.Blocked++
		}
		if n, err := strconv.ParseUint(size, 10, 64); err == nil {
			t.Bytes += n
		}
		ti := ips[ip]
		if ti == nil {
			ti = &TopIP{IP: ip, Lan: isPrivateIP(ip)}
			ips[ip] = ti
		}
		ti.Req++
		if blk {
			ti.Blocked++
		}
		if ts.Unix() > ti.Last {
			ti.Last = ts.Unix()
		}
		uniq[ip] = true
		if path != "" && path != "/" {
			paths[path]++
		}
	}
	t.Visitors = len(uniq)
	for _, ti := range ips {
		if ti.Lan {
			t.Lan++
		} else {
			t.Wan++
		}
	}
	for k, v := range codes {
		t.Codes = append(t.Codes, KV{K: k, V: v})
	}
	sort.Slice(t.Codes, func(i, j int) bool { return t.Codes[i].V > t.Codes[j].V })
	if len(t.Codes) > 5 {
		t.Codes = t.Codes[:5]
	}
	for _, ti := range ips {
		t.TopIPs = append(t.TopIPs, *ti)
	}
	sort.Slice(t.TopIPs, func(i, j int) bool { return t.TopIPs[i].Req > t.TopIPs[j].Req })
	if len(t.TopIPs) > 8 {
		t.TopIPs = t.TopIPs[:8]
	}
	for k, v := range paths {
		t.TopPaths = append(t.TopPaths, KV{K: k, V: v})
	}
	sort.Slice(t.TopPaths, func(i, j int) bool { return t.TopPaths[i].V > t.TopPaths[j].V })
	if len(t.TopPaths) > 8 {
		t.TopPaths = t.TopPaths[:8]
	}
	return t
}

// ---------------- 穿透组件 ----------------

type RemoteTool struct {
	Key       string `json:"key"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Detail    string `json:"detail"`
	Config    string `json:"config"`
	Cmd       string `json:"cmd"`
	Note      string `json:"note"`
}

/* whichBin 在常见路径里找可执行文件（不依赖 PATH，root 与非 root 都能用） */
func whichBin(name string) string {
	paths := []string{"/usr/bin/", "/usr/local/bin/", "/usr/sbin/", "/bin/", "/vol1/@appdata/*/bin/"}
	for _, p := range paths {
		if strings.Contains(p, "*") {
			ms, _ := filepath.Glob(p + name)
			for _, m := range ms {
				return m
			}
			continue
		}
		if st, err := os.Stat(p + name); err == nil && !st.IsDir() {
			return p + name
		}
	}
	return ""
}

func remoteTools() []RemoteTool {
	out := []RemoteTool{}
	for _, d := range []struct{ key, name, bin, cfg, note, app string }{
		{"frp", "FRP 客户端", "frpc", "/etc/frp/frpc.toml", "自建服务端时用，适合有公网 VPS 的情况", "frps / frpc"},
		{"cloudflare", "Cloudflared 隧道", "cloudflared", "/etc/cloudflared/config.yml", "不用公网 IP，走 Cloudflare 边缘，免费额度够个人用", "cloudflared"},
		{"ddns", "DDNS 客户端", "ddns-go", "/vol1/@appdata/ddns-go/.ddns_go_config.yaml", "把变化的公网 IP 绑到固定域名上", "ddns-go"},
	} {
		bin := whichBin(d.bin)
		run, comm := procExists(d.bin)
		t := RemoteTool{Key: d.key, Name: d.name, Installed: bin != "" || run, Running: run, Cmd: d.bin, Note: d.note, Config: d.cfg}
		if run {
			t.Detail = "进程 " + comm
		} else if bin != "" {
			t.Detail = "已安装，没在跑（" + bin + "）"
		} else {
			t.Detail = "没有安装"
		}
		if _, err := os.Stat(d.cfg); err == nil {
			t.Config = d.cfg
		} else {
			t.Config = ""
		}
		out = append(out, t)
	}
	return out
}

// ---------------- 汇总接口 ----------------

type RemoteDoor struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Ico    string `json:"ico"`
	Pill   string `json:"pill"`
	Status string `json:"status"`
	Value  string `json:"value"`
	Unit   string `json:"unit"`
	S1     string `json:"s1"`
	S2     string `json:"s2"`
	GoT    string `json:"go_t"`
	Go     string `json:"go"`
}

var (
	remoteMu   sync.Mutex
	remoteAt   time.Time
	remoteData map[string]any
)

func remoteOverviewData() map[string]any {
	remoteMu.Lock()
	if time.Since(remoteAt) < 30*time.Second && remoteData != nil {
		d := remoteData
		// 公网 IP 是后台探测的，首屏可能还没回来：缓存里补一次，别让页面一直停在「未获取」
		if w, okw := d["wan"].(WanInfo); okw && w.V4 == "" {
			if v4 := pubIPCached(); v4 != "" {
				w.V4 = v4
				w.V4At = pubIPAt()
				w.OnIface = false
				for i := range w.Ifaces {
					if w.Ifaces[i].V4 == v4 {
						w.Ifaces[i].Primary = true
						w.OnIface = true
					}
				}
				d["wan"] = w
			}
		}
		remoteMu.Unlock()
		return d
	}
	remoteMu.Unlock()

	gw := fnosGateway()
	wan := wanInfo()
	certs := remoteCerts()
	rules := proxyRules()
	traf := remoteTraffic()
	tools := remoteTools()

	proxyRun, _ := procExists("nginx", "caddy", "traefik")
	var soon int
	var usedCert *RemoteCert
	for i := range certs {
		if certs[i].Level != "ok" {
			soon++
		}
		if certs[i].Used {
			usedCert = &certs[i]
		}
	}
	var domain string
	tunnelOn := false
	ddnsOn := false
	for _, t := range tools {
		if t.Key == "ddns" && t.Running {
			ddnsOn = true
		}
		if (t.Key == "frp" || t.Key == "cloudflare") && t.Running {
			tunnelOn = true
		}
	}
	for _, c := range certs {
		if strings.HasSuffix(c.Domain, ".fnos.net") {
			domain = c.Domain
			break
		}
	}

	doors := []RemoteDoor{
		{Key: "ip", Name: "公网 IPv4", Ico: "globe", Go: "remote", GoT: "看线路"},
		{Key: "ddns", Name: "域名解析", Ico: "link", Go: "cert", GoT: "去配置"},
		{Key: "cert", Name: "证书", Ico: "key", Go: "cert", GoT: "管理证书"},
		{Key: "proxy", Name: "反向代理", Ico: "layers", Go: "cert", GoT: "看规则"},
		{Key: "tunnel", Name: "内网穿透", Ico: "tunnel", Go: "proxy", GoT: "去配置"},
	}
	if wan.V4 != "" {
		doors[0].Pill, doors[0].Status = "已探到", "ok"
		doors[0].Value, doors[0].Unit = wan.V4, ""
		doors[0].S1 = "出口公网地址"
		if wan.OnIface {
			doors[0].S2 = "就在本机网卡上"
		} else {
			doors[0].S2 = "在路由器后面（NAT）"
		}
	} else {
		doors[0].Pill, doors[0].Status = "探测中", "plain"
		doors[0].Value = "正在探测…"
		doors[0].S1 = "公网地址在后台查，几秒后刷新"
		doors[0].S2 = "查不到多半是外网不通"
	}
	if domain != "" || ddnsOn {
		doors[1].Pill, doors[1].Status = "已启用", "ok"
		if domain == "" {
			domain = "DDNS 客户端在跑"
		}
		doors[1].Value = domain
		doors[1].S1 = "外部用这个域名访问"
		doors[1].S2 = "证书跟着域名走"
	} else {
		doors[1].Pill, doors[1].Status = "未配置", "plain"
		doors[1].Value = "0 个域名"
		doors[1].S1 = "没有 DDNS 客户端在跑"
		doors[1].S2 = "IP 变了就得重新记地址"
	}
	if len(certs) > 0 {
		doors[2].Value = strconv.Itoa(len(certs)) + " 张"
		if soon > 0 {
			doors[2].Pill, doors[2].Status = strconv.Itoa(soon)+" 张要处理", "warn"
			doors[2].S1 = "有证书快到期或已过期"
		} else {
			doors[2].Pill, doors[2].Status = "都可用", "ok"
			doors[2].S1 = "没有临期证书"
		}
		if usedCert != nil {
			doors[2].S2 = "网关在用 " + usedCert.Domain
		} else {
			doors[2].S2 = "没有证书绑到网关"
		}
	} else {
		doors[2].Pill, doors[2].Status = "没有证书", "warn"
		doors[2].Value = "0 张"
		doors[2].S1 = "只能用 HTTP"
		doors[2].S2 = "浏览器会提示不安全"
	}
	if proxyRun {
		doors[3].Pill, doors[3].Status = "在跑", "ok"
		doors[3].Value = strconv.Itoa(len(rules)) + " 条转发"
		doors[3].S1 = "nginx 网关正常"
		doors[3].S2 = "对外 " + strconv.Itoa(gw.HTTP) + " / " + strconv.Itoa(gw.HTTPS)
	} else {
		doors[3].Pill, doors[3].Status = "未运行", "warn"
		doors[3].Value = "0 条转发"
		doors[3].S1 = "没有反代进程"
		doors[3].S2 = "外网进来没有入口"
	}
	if tunnelOn {
		doors[4].Pill, doors[4].Status = "在跑", "ok"
		doors[4].Value = "已启用"
		doors[4].S1 = "隧道把内网服务带出去了"
		doors[4].S2 = "注意别把管理端口暴露出去"
	} else {
		doors[4].Pill, doors[4].Status = "未启用", "plain"
		doors[4].Value = "未启用"
		doors[4].S1 = "没有 frpc / cloudflared 在跑"
		doors[4].S2 = "没有公网 IP 时用这条路"
	}

	type todo struct {
		T  string `json:"t"`
		Go string `json:"go"`
	}
	tds := []todo{}

	if domain == "" && !ddnsOn {
		tds = append(tds, todo{"还没配域名解析，IP 一变地址就失效", "cert"})
	}
	if soon > 0 {
		tds = append(tds, todo{strconv.Itoa(soon) + " 张证书快到期", "cert"})
	}
	if !gw.ForceHTTPS {
		tds = append(tds, todo{"网关没强制 HTTPS，明文登录有风险", "cert"})
	}
	if !tunnelOn {
		tds = append(tds, todo{"没启用内网穿透，出门在外只能靠公网", "proxy"})
	}

	sum := "没有对外域名的反向代理"
	if proxyRun {
		sum = "网关在跑，" + strconv.Itoa(len(rules)) + " 条转发规则"
	}
	if domain != "" {
		sum += " · 域名 " + domain
	}
	if usedCert != nil {
		sum += " · 证书 " + strconv.Itoa(usedCert.Days) + " 天后到期"
	}

	d := map[string]any{
		"ts":       time.Now().Unix(),
		"gateway":  gw,
		"wan":      wan,
		"doors":    doors,
		"todos":    tds,
		"summary":  sum,
		"certs":    certs,
		"proxy":    map[string]any{"running": proxyRun, "rules": rules, "engine": "nginx（fnOS 网关）"},
		"ddns_records": ddnsRecords(certs, ddnsOn, wan.V4),
		"traffic":  traf,
		"tools":    tools,
		"hostname": hostname(),
	}
	remoteMu.Lock()
	remoteData, remoteAt = d, time.Now()
	remoteMu.Unlock()
	return d
}

/* pubIPAt 公网 IP 的探测时间（0 = 还没探到过） */
func pubIPAt() int64 {
	publicIPMu.Lock()
	defer publicIPMu.Unlock()
	if publicIPVal == "" {
		return 0
	}
	return publicIPT.Unix()
}

func apiRemoteOverview(w http.ResponseWriter, r *http.Request) {
	ok(w, remoteOverviewData())
}

/* remoteLightDoors 给首页那排五格信号灯用：走同一份缓存，不额外读日志 */
func remoteLightDoors() []RemoteDoor {
	d := remoteOverviewData()
	if ds, ok := d["doors"].([]RemoteDoor); ok {
		return ds
	}
	return []RemoteDoor{}
}
