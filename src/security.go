package main

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
)

type SSHInfo struct {
	Enabled      bool   `json:"enabled"`
	Port         int    `json:"port"`
	RootLogin    bool   `json:"root_login"`
	PasswordAuth bool   `json:"password_auth"`
	KeyCount     int    `json:"key_count"`
	Label        string `json:"label"`
}

func sshConfig() SSHInfo {
	info := SSHInfo{Port: 22, PasswordAuth: true}
	b, err := hostReadFile("/etc/ssh/sshd_config")
	if err != nil {
		info.Label = "未安装"
		return info
	}
	info.Enabled = true
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		key := strings.ToLower(f[0])
		val := strings.ToLower(f[1])
		switch key {
		case "port":
			if v, err := strconv.Atoi(f[1]); err == nil {
				info.Port = v
			}
		case "permitrootlogin":
			info.RootLogin = val != "no" && val != "prohibit-password" && val != "forced-commands-only"
		case "passwordauthentication":
			info.PasswordAuth = val != "no"
		}
	}
	// 附加配置目录
	extra, _ := hostGlob("/etc/ssh/sshd_config.d/*.conf")
	for _, p := range extra {
		eb, err := hostReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(eb), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			switch strings.ToLower(f[0]) {
			case "permitrootlogin":
				info.RootLogin = strings.ToLower(f[1]) != "no"
			case "passwordauthentication":
				info.PasswordAuth = strings.ToLower(f[1]) != "no"
			}
		}
	}
	for _, p := range []string{"/root/.ssh/authorized_keys", "/home/*/.ssh/authorized_keys"} {
		ms, _ := hostGlob(p)
		for _, m := range ms {
			if kb, err := hostReadFile(m); err == nil {
				for _, l := range strings.Split(string(kb), "\n") {
					if strings.HasPrefix(strings.TrimSpace(l), "ssh-") {
						info.KeyCount++
					}
				}
			}
		}
	}
	info.Label = "端口 " + strconv.Itoa(info.Port)
	return info
}

func sshLevelText(s SSHInfo) string {
	if !s.Enabled {
		return "未启用"
	}
	var bits []string
	if s.RootLogin {
		bits = append(bits, "root 可登录")
	}
	if s.PasswordAuth {
		bits = append(bits, "密码认证")
	}
	if len(bits) == 0 {
		return "配置良好"
	}
	return strings.Join(bits, " · ")
}

type FirewallState struct {
	Active bool   `json:"active"`
	Rules  int    `json:"rules"`
	Engine string `json:"engine"`
	Label  string `json:"label"`
}

func firewallState() FirewallState {
	st := FirewallState{Label: "未启用"}
	// macOS 没有 iptables/nft，防火墙是 pf（pfctl 要 root，普通账号会直接报错）
	if hostPlatGet().isMac() {
		if out, err := runCmd("pfctl", "-s", "rules"); err == nil {
			n := 0
			for _, l := range strings.Split(out, "\n") {
				t := strings.TrimSpace(l)
				if strings.HasPrefix(t, "pass") || strings.HasPrefix(t, "block") || strings.HasPrefix(t, "anchor") {
					n++
				}
			}
			on := false
			if info, err := runCmd("pfctl", "-s", "info"); err == nil {
				on = strings.Contains(info, "Status: Enabled")
			}
			st.Active = on && n > 0
			st.Engine = "pf"
			st.Rules = n
			if n == 0 {
				st.Label = "pf 没有自定义规则"
			} else {
				st.Label = "pf " + strconv.Itoa(n) + " 条"
			}
			return st
		}
	}
	if hasCmd("nft") {
		out, err := runCmd("nft", "-j", "list", "ruleset")
		if err == nil && strings.Contains(out, "\"rule\"") {
			st.Active = true
			st.Engine = "nftables"
			st.Rules = strings.Count(out, "\"rule\"")
			st.Label = "nftables " + strconv.Itoa(st.Rules) + " 条"
			return st
		}
	}
	if hasCmd("iptables") {
		out, _ := runCmd("iptables", "-S")
		n := 0
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "-A") {
				n++
			}
		}
		if n > 0 {
			st.Active = true
			st.Engine = "iptables"
			st.Rules = n
			st.Label = "iptables " + strconv.Itoa(n) + " 条"
			return st
		}
	}
	return st
}

type Account struct {
	Name  string `json:"name"`
	UID   string `json:"uid"`
	Shell string `json:"shell"`
	Kind  string `json:"kind"`
}

func accounts() []Account {
	// macOS 的账号在 DirectoryService 里，/etc/passwd 只有系统账号，读它等于读空
	if hostPlatGet().isMac() {
		return accountsMac()
	}
	b, err := hostReadFile("/etc/passwd")
	if err != nil {
		return nil
	}
	var out []Account
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(line, ":")
		if len(f) < 7 {
			continue
		}
		uid, _ := strconv.Atoi(f[2])
		if uid < 1000 {
			continue
		}
		shell := f[6]
		if shell == "/usr/sbin/nologin" || shell == "/bin/false" || shell == "/sbin/nologin" {
			continue
		}
		out = append(out, Account{Name: f[0], UID: f[2], Shell: shell, Kind: "user"})
	}
	return out
}

type SecPort struct {
	Port   string `json:"port"`
	Proto  string `json:"proto"`
	Proc   string `json:"proc"`
	Expose string `json:"expose"`
	Risk   string `json:"risk"`
}

func apiSecurity(w http.ResponseWriter, r *http.Request) {
	// 这一屏七项采集互不依赖（SSH 配置、防火墙、监听端口、账号、可升级包数、
	// 僵尸进程、fail2ban），远端模式下串起来就是七次往返，并发取最慢那项决定耗时
	var (
		wg       sync.WaitGroup
		ssh      SSHInfo
		fw       FirewallState
		ports    []Port
		accts    []Account
		upd      int
		zombies  int
		fail2ban bool
		host     string
	)
	wg.Add(7)
	go func() { defer wg.Done(); ssh = sshConfig() }()
	go func() { defer wg.Done(); fw = firewallState() }()
	go func() { defer wg.Done(); ports = listeningPorts() }()
	go func() { defer wg.Done(); accts = accounts() }()
	go func() { defer wg.Done(); upd = upgradableCount() }()
	go func() { defer wg.Done(); zombies = zombieCount() }()
	go func() { defer wg.Done(); fail2ban = hasCmd("fail2ban-client"); host = hostname() }()
	wg.Wait()
	sec := make([]SecPort, 0, len(ports))
	for _, p := range ports {
		expose := "仅本机"
		if p.Addr == "0.0.0.0" || p.Addr == "::" || p.Addr == "*" {
			expose = "全部网卡"
		} else if p.Addr != "127.0.0.1" && p.Addr != "::1" {
			expose = p.Addr
		}
		risk := "ok"
		switch p.Port {
		case "23", "21", "445", "3389", "5900":
			risk = "danger"
		case "22", "3306", "5432", "6379", "27017", "9200":
			if expose == "全部网卡" {
				risk = "warn"
			}
		}
		sec = append(sec, SecPort{Port: p.Port, Proto: p.Proto, Proc: p.Process, Expose: expose, Risk: risk})
	}
	ok(w, map[string]any{
		"ssh":       ssh,
		"firewall":  fw,
		"ports":     sec,
		"accounts":  accts,
		"updates":   upd,
		"zombies":   zombies,
		"fail2ban":  fail2ban,
		"audit":     auditSummary(ssh, fw, sec),
		"hostname":  host,
		"public_ip": pubIPCached(),
	})
}

func auditSummary(ssh SSHInfo, fw FirewallState, ports []SecPort) []CheckItem {
	var items []CheckItem
	items = append(items, CheckItem{ID: "ssh", Name: "SSH 远程登录", Level: pick(ssh.RootLogin || ssh.PasswordAuth, "warn", "ok"),
		Value: sshLevelText(ssh), Title: "SSH 配置", Desc: "端口 " + strconv.Itoa(ssh.Port) + " · " + sshLevelText(ssh) + " · 已配置 " + strconv.Itoa(ssh.KeyCount) + " 把公钥", Page: "security"})
	items = append(items, CheckItem{ID: "fw", Name: "防火墙", Level: pick(!fw.Active, "warn", "ok"),
		Value: fw.Label, Title: "防火墙状态", Desc: "引擎 " + orDash(fw.Engine) + " · 规则 " + strconv.Itoa(fw.Rules) + " 条", Page: "security"})
	danger := 0
	for _, p := range ports {
		if p.Risk == "danger" {
			danger++
		}
	}
	items = append(items, CheckItem{ID: "ports", Name: "高危端口", Level: pick(danger > 0, "danger", "ok"),
		Value: strconv.Itoa(danger) + " 个", Title: "高危端口扫描", Desc: "检测 21/23/445/3389/5900 等常见高危端口，当前发现 " + strconv.Itoa(danger) + " 个。", Page: "security"})
	return items
}

func pick(cond bool, a, b string) string {
	if cond {
		return a
	}
	return b
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// accountsMac macOS 用 dscl 列账号：一行一个名字，UID 再单独查一次太慢，
// 所以一次要「名字 UID shell」三列。
func accountsMac() []Account {
	out, err := runCmd("sh", "-c", `dscl . -list /Users UniqueID 2>/dev/null | while read n u; do
  sh=$(dscl . -read /Users/"$n" UserShell 2>/dev/null | sed 's/^UserShell: //')
  echo "$n|$u|$sh"
done`)
	if err != nil {
		return nil
	}
	var res []Account
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) < 3 {
			continue
		}
		uid, _ := strconv.Atoi(f[1])
		if uid < 500 { // macOS 把 500 以下留给系统账号
			continue
		}
		if strings.Contains(f[2], "false") || strings.Contains(f[2], "nologin") {
			continue
		}
		res = append(res, Account{Name: f[0], UID: f[1], Shell: f[2], Kind: "user"})
	}
	return res
}
