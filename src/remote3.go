package main

/* 远程访问补充数据：公网直连与内网穿透两页要用到的「真实细节」
 *
 *   · 证书导出         /api/remote/cert/export?domain=   把 cert+key 拼成 .pem 下载
 *   · 公网 IP 立即探测 /api/remote/ip/refresh            手动触发一次，不等 10 分钟缓存
 *   · 穿透详情         /api/remote/tunnels               frpc / cloudflared 的单元、配置、映射、日志
 *
 * 原则：能读到就读，读不到就如实说「没有」，不编造状态。
 */

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------------- 证书导出 ----------------

type fnosCertRaw struct {
	Domain      string   `json:"domain"`
	SAN         []string `json:"san"`
	Certificate string   `json:"certificate"`
	Fullchain   string   `json:"fullchain"`
	PrivateKey  string   `json:"privateKey"`
	Used        bool     `json:"used"`
}

func readFnosCerts() []fnosCertRaw {
	var raw []fnosCertRaw
	b, err := os.ReadFile("/usr/trim/etc/network_cert_all.conf")
	if err != nil {
		return raw
	}
	_ = json.Unmarshal(b, &raw)
	return raw
}

func apiRemoteCertExport(w http.ResponseWriter, r *http.Request) {
	domain := strings.TrimSpace(r.URL.Query().Get("domain"))
	if domain == "" {
		fail(w, fmt.Errorf("缺少域名"))
		return
	}
	var hit *fnosCertRaw
	list := readFnosCerts()
	for i := range list {
		if list[i].Domain == domain {
			hit = &list[i]
			break
		}
	}
	if hit == nil {
		for i := range list {
			for _, s := range list[i].SAN {
				if s == domain {
					hit = &list[i]
					break
				}
			}
			if hit != nil {
				break
			}
		}
	}
	if hit == nil {
		fail(w, fmt.Errorf("没找到 %s 的证书", domain))
		return
	}
	certPath := hit.Certificate
	if hit.Fullchain != "" {
		if _, err := os.Stat(hit.Fullchain); err == nil {
			certPath = hit.Fullchain
		}
	}
	cert, err := os.ReadFile(certPath)
	if err != nil || len(cert) == 0 {
		fail(w, fmt.Errorf("读不到证书文件：%s", certPath))
		return
	}
	buf := strings.TrimSpace(string(cert)) + "\n"
	if hit.PrivateKey != "" {
		if key, err := os.ReadFile(hit.PrivateKey); err == nil && len(key) > 0 {
			buf += strings.TrimSpace(string(key)) + "\n"
		}
	}
	name := strings.ReplaceAll(domain, "*", "wildcard")
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == '"' || r == ':' || r < 32 {
			return '-'
		}
		return r
	}, name)
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.pem"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(buf))
}

// ---------------- 公网 IP 立即探测 ----------------

func publicIPForce() string {
	publicIPMu.Lock()
	publicIPT = time.Time{}
	publicIPMu.Unlock()
	return publicIP()
}

func apiRemoteIPRefresh(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		fail(w, fmt.Errorf("只支持 POST"))
		return
	}
	v4 := publicIPForce()
	ok(w, map[string]any{"v4": v4, "at": pubIPAt()})
}

// ---------------- 域名解析记录 ----------------

type DDNSRecord struct {
	Domain   string `json:"domain"`
	Provider string `json:"provider"`
	Kind     string `json:"kind"`   // connect / ddns-go
	Target   string `json:"target"` // 现在指向哪
	Status   string `json:"status"` // 托管中 / 未在跑 / 中转
}

/* ddnsRecords 把「现在有哪些域名在指向这台机器」整理出来：
 *   · fnOS Connect 的 *.fnos.net（走飞牛中转，不是公网直连）
 *   · ddns-go 配置里的域名（真 DDNS；服务商名也一起读）
 * 没有配置就返回空数组，页面走空状态。 */
func ddnsRecords(certs []RemoteCert, running bool, ip string) []DDNSRecord {
	out := []DDNSRecord{}
	seen := map[string]bool{}
	for _, c := range certs {
		for _, d := range append([]string{c.Domain}, c.SAN...) {
			if !strings.HasSuffix(d, ".fnos.net") || strings.HasPrefix(d, "*.") || seen[d] {
				continue
			}
			seen[d] = true
			out = append(out, DDNSRecord{Domain: d, Provider: "飞牛 Connect", Kind: "connect",
				Target: "飞牛中转", Status: "中转"})
		}
	}
	cfg := ""
	for _, p := range []string{"/vol1/@appdata/ddns-go/.ddns_go_config.yaml", "/root/.ddns_go_config.yaml"} {
		if _, err := os.Stat(p); err == nil {
			cfg = p
			break
		}
	}
	if cfg != "" {
		if b, err := os.ReadFile(cfg); err == nil {
			provider := ""
			inDomains := false
			for _, line := range strings.Split(string(b), "\n") {
				t := strings.TrimSpace(line)
				if t == "" || strings.HasPrefix(t, "#") {
					continue
				}
				if strings.HasPrefix(t, "name:") && provider == "" {
					provider = strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "name:")), `"'`)
				}
				if t == "domains:" {
					inDomains = true
					continue
				}
				if inDomains {
					if strings.HasPrefix(t, "- ") {
						d := strings.Trim(strings.TrimSpace(strings.TrimPrefix(t, "- ")), `"'`)
						d = strings.TrimPrefix(d, "*.")
						if strings.Contains(d, ".") && !seen[d] {
							seen[d] = true
							st := "未在跑"
							if running {
								st = "已托管"
							}
							pv := provider
							if pv == "" {
								pv = "ddns-go"
							}
							out = append(out, DDNSRecord{Domain: d, Provider: pv, Kind: "ddns-go", Target: ip, Status: st})
						}
						continue
					}
					inDomains = false
				}
			}
		}
	}
	return out
}

// ---------------- 内网穿透详情 ----------------

type TunnelProxy struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	LocalPort  int    `json:"local_port"`
	RemotePort int    `json:"remote_port"`
	Domains    string `json:"domains"`
	Enabled    bool   `json:"enabled"`
}

type TunnelInfo struct {
	Key          string        `json:"key"`
	Name         string        `json:"name"`
	Installed    bool          `json:"installed"`
	Bin          string        `json:"bin"`
	Running      bool          `json:"running"`
	Unit         string        `json:"unit"`
	State        string        `json:"state"`
	Since        int64         `json:"since"`
	Version      string        `json:"version"`
	Config       string        `json:"config"`
	ConfigExists bool          `json:"config_exists"`
	ServerAddr   string        `json:"server_addr"`
	ServerPort   int           `json:"server_port"`
	TokenSet     bool          `json:"token_set"`
	User         string        `json:"user"`
	Mode         string        `json:"mode"`
	TunnelID     string        `json:"tunnel_id"`
	Proxies      []TunnelProxy `json:"proxies"`
	QuickURLs    []string      `json:"quick_urls"`
	Hosts        []string      `json:"hosts"`
	Logs         []string      `json:"logs"`
	LogErr       string        `json:"log_err"`
	Note         string        `json:"note"`
	Cmd          string        `json:"cmd"`
}

var quickURLRe = regexp.MustCompile(`https://[a-z0-9][a-z0-9-]*\.trycloudflare\.com`)

func firstUnit(cands ...string) string {
	for _, u := range cands {
		if out, err := runCmd("systemctl", "show", "-p", "LoadState", "--value", u); err == nil && strings.TrimSpace(out) == "loaded" {
			return u
		}
	}
	return ""
}

func unitInfo(unit string) (state string, since int64, restarts int) {
	if unit == "" {
		return "", 0, 0
	}
	out, err := runCmd("systemctl", "show", "-p", "ActiveState", "-p", "SubState", "-p", "ExecMainStartTimestampMonotonic", "-p", "NRestarts", unit)
	if err != nil {
		return "", 0, 0
	}
	state = "inactive"
	restarts = 0
	for _, line := range strings.Split(out, "\n") {
		kv := strings.SplitN(line, "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch kv[0] {
		case "ActiveState":
			state = strings.TrimSpace(kv[1])
		case "SubState":
			if state == "active" {
				state = "active"
			}
		case "NRestarts":
			restarts, _ = strconv.Atoi(strings.TrimSpace(kv[1]))
		}
	}
	if st, err := runCmd("systemctl", "show", "-p", "ActiveEnterTimestamp", "--value", unit); err == nil {
		if t, err := time.Parse("Mon 2006-01-02 15:04:05 MST", strings.TrimSpace(st)); err == nil {
			since = t.Unix()
		}
	}
	return state, since, restarts
}

func tunnelLogs(unit string, n int) ([]string, string) {
	if unit == "" {
		return []string{}, ""
	}
	out, err := runCmd("journalctl", "-u", unit, "-n", strconv.Itoa(n), "--no-pager", "-o", "cat")
	if err != nil && strings.TrimSpace(out) == "" {
		return []string{}, "读不到日志：可能没有 journald 权限"
	}
	lines := []string{}
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines, ""
}

func binVersion(bin string, args ...string) string {
	if bin == "" {
		return ""
	}
	out, err := runCmd(bin, args...)
	if err != nil && out == "" {
		return ""
	}
	s := strings.TrimSpace(strings.Split(out, "\n")[0])
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

/* parseFrpcToml 只认 frpc.toml 里我们关心的那几个键，够用且不怕格式花 */
func parseFrpcToml(path string) (addr string, port int, token bool, user string, proxies []TunnelProxy) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	proxies = []TunnelProxy{}
	var cur *TunnelProxy
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[[proxies]]") {
			proxies = append(proxies, TunnelProxy{Enabled: true})
			cur = &proxies[len(proxies)-1]
			continue
		}
		if strings.HasPrefix(t, "[") && !strings.HasPrefix(t, "[[proxies]]") {
			// 别的段：auth / transport 里的键单独处理
			if t == "[auth]" {
				cur = nil
			}
			continue
		}
		kv := strings.SplitN(t, "=", 2)
		if len(kv) != 2 {
			continue
		}
		k := strings.TrimSpace(kv[0])
		v := strings.Trim(strings.TrimSpace(kv[1]), `"'`)
		switch k {
		case "serverAddr":
			addr = v
		case "serverPort":
			port, _ = strconv.Atoi(v)
		case "auth.token", "token":
			if v != "" {
				token = true
			}
		case "user":
			user = v
		}
		if cur != nil {
			switch k {
			case "name":
				cur.Name = v
			case "type":
				cur.Type = v
			case "localPort":
				cur.LocalPort, _ = strconv.Atoi(v)
			case "remotePort":
				cur.RemotePort, _ = strconv.Atoi(v)
			case "customDomains":
				cur.Domains = strings.ReplaceAll(strings.Trim(v, "[]"), `"`, "")
			case "enabled":
				cur.Enabled = v != "false"
			}
		}
	}
	return
}

func parseCloudflaredConfig(path string) (mode, tunnel string, hosts []string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", "", nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "tunnel:") {
			tunnel = strings.TrimSpace(strings.TrimPrefix(t, "tunnel:"))
		}
		if strings.HasPrefix(t, "- hostname:") {
			h := strings.TrimSpace(strings.TrimPrefix(t, "- hostname:"))
			if h != "" {
				hosts = append(hosts, h)
			}
		}
	}
	if tunnel != "" {
		return "token", tunnel, hosts
	}
	return "", "", hosts
}

func collectTunnel(key string) TunnelInfo {
	t := TunnelInfo{Key: key, Proxies: []TunnelProxy{}, QuickURLs: []string{}, Hosts: []string{}, Logs: []string{}}
	switch key {
	case "frp":
		t.Name = "FRP 内网穿透"
		t.Cmd = "frpc"
		t.Note = "自己有一台公网 VPS：VPS 跑 frps，NAS 跑 frpc 连过去，端口映射由你定。"
		t.Bin = whichBin("frpc")
		t.Config = "/etc/frp/frpc.toml"
		t.Unit = firstUnit("frpc.service", "frp.service", "frpc-client.service")
		t.Installed = t.Bin != "" || t.Unit != ""
		t.ServerPort = 7000
		if _, err := os.Stat(t.Config); err == nil {
			t.ConfigExists = true
			t.ServerAddr, t.ServerPort, t.TokenSet, t.User, t.Proxies = parseFrpcToml(t.Config)
		}
		t.Version = binVersion(t.Bin, "-v")
	case "cloudflare":
		t.Name = "Cloudflared 穿透"
		t.Cmd = "cloudflared"
		t.Note = "没有公网 IP 也能用：NAS 主动连到 Cloudflare 边缘，外面从 Cloudflare 进来。"
		t.Bin = whichBin("cloudflared")
		t.Config = "/etc/cloudflared/config.yml"
		t.Unit = firstUnit("cloudflared.service", "cloudflared-tunnel.service", "cfd.service")
		t.Installed = t.Bin != "" || t.Unit != ""
		if _, err := os.Stat(t.Config); err == nil {
			t.ConfigExists = true
			t.Mode, t.TunnelID, t.Hosts = parseCloudflaredConfig(t.Config)
		}
		t.Version = binVersion(t.Bin, "--version")
	}
	if t.Proxies == nil {
		t.Proxies = []TunnelProxy{}
	}
	if t.Unit != "" {
		t.State, t.Since, _ = unitInfo(t.Unit)
		t.Running = t.State == "active"
		t.Logs, t.LogErr = tunnelLogs(t.Unit, 30)
	} else if p, _ := procExists(t.Cmd); p {
		t.Running = true
		t.State = "active"
	}
	for _, l := range t.Logs {
		for _, m := range quickURLRe.FindAllString(l, -1) {
			dup := false
			for _, q := range t.QuickURLs {
				if q == m {
					dup = true
				}
			}
			if !dup {
				t.QuickURLs = append(t.QuickURLs, m)
			}
		}
	}
	if key == "cloudflare" && t.Mode == "" && len(t.QuickURLs) > 0 {
		t.Mode = "quick"
	}
	return t
}

func apiRemoteTunnels(w http.ResponseWriter, r *http.Request) {
	ddnsRun, _ := procExists("ddns-go")
	ok(w, map[string]any{
		"arch":       archName(),
		"systemd":    hasCmd("systemctl"),
		"frp":        collectTunnel("frp"),
		"cloudflared": collectTunnel("cloudflare"),
		"ddns": map[string]any{
			"installed": whichBin("ddns-go") != "",
			"running":   ddnsRun,
		},
	})
}
