package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Iface struct {
	Name     string   `json:"name"`
	IP       string   `json:"ip"`
	IP6      string   `json:"ip6"`
	MAC      string   `json:"mac"`
	State    string   `json:"state"`
	Speed    string   `json:"speed"`
	Kind     string   `json:"kind"`
	RxBytes  uint64   `json:"rx_bytes"`
	TxBytes  uint64   `json:"tx_bytes"`
	RxRate   float64  `json:"rx_rate"`
	TxRate   float64  `json:"tx_rate"`
	Aliases  []string `json:"aliases"`
	Master   string   `json:"master"`
	HasV4    bool     `json:"has_v4"`
	IsWan    bool     `json:"is_wan"`
	RxErrors uint64   `json:"rx_errors"`
}

var (
	rateMu    sync.Mutex
	lastRate  map[string]netCounters
	lastRateT = time.Now()
	rateOut   = map[string][2]float64{}
)

// 网卡清单（名字 / MAC / 状态 / 速率档位 / 地址）很少变，远端模式下每次读都要
// 一次 readdir + 一次批量 cat（首页重建、网络页各来一遍就是几百毫秒），缓存 15 秒；
// 字节计数与实时速率仍然每次现读，不跟着缓存。
var (
	ifaceMetaMu  sync.Mutex
	ifaceMetaGen int64
	ifaceMetaAt  time.Time
	ifaceMetaVal []Iface
)

func interfaces() []Iface {
	meta := ifaceMetaGet()
	counters := readNetCounters()

	rateMu.Lock()
	if lastRate == nil {
		lastRate = counters
		lastRateT = time.Now()
	}
	dt := time.Since(lastRateT).Seconds()
	if dt > 0.4 {
		for name, c := range counters {
			p, okp := lastRate[name]
			if !okp || dt <= 0 {
				continue
			}
			rx, tx := 0.0, 0.0
			if c.rx >= p.rx {
				rx = float64(c.rx-p.rx) / dt
			}
			if c.tx >= p.tx {
				tx = float64(c.tx-p.tx) / dt
			}
			rateOut[name] = [2]float64{rx, tx}
		}
		lastRate = counters
		lastRateT = time.Now()
	}
	rates := make(map[string][2]float64, len(rateOut))
	for k, v := range rateOut {
		rates[k] = v
	}
	rateMu.Unlock()

	out := make([]Iface, 0, len(meta))
	for _, m := range meta {
		ifi := m
		if c, okp := counters[ifi.Name]; okp {
			ifi.RxBytes = c.rx
			ifi.TxBytes = c.tx
		}
		if r, okp := rates[ifi.Name]; okp {
			ifi.RxRate = round2(r[0])
			ifi.TxRate = round2(r[1])
		}
		out = append(out, ifi)
	}
	return out
}

func ifaceMetaGet() []Iface {
	gen := srcGen()
	ifaceMetaMu.Lock()
	if ifaceMetaVal != nil && ifaceMetaGen == gen && time.Since(ifaceMetaAt) < 15*time.Second {
		v := ifaceMetaVal
		ifaceMetaMu.Unlock()
		return v
	}
	ifaceMetaMu.Unlock()

	v := ifaceMetaRead()
	ifaceMetaMu.Lock()
	ifaceMetaVal, ifaceMetaGen, ifaceMetaAt = v, gen, time.Now()
	ifaceMetaMu.Unlock()
	return v
}

func ifaceMetaRead() []Iface {
	entries, _ := hostReadDir("/sys/class/net")
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	// 每块网卡要读 address / operstate / speed 三个文件：远端逐个读是 3×网卡数跳，
	// 一台带无线和几个 eth 的 OpenWrt 就是三十多跳，一次 cat 全拿回来
	pf := make([]string, 0, len(names)*3)
	for _, name := range names {
		base := "/sys/class/net/" + name
		pf = append(pf, base+"/address", base+"/operstate", base+"/speed")
	}
	hostPrefetch(pf...)

	var out []Iface
	for _, name := range names {
		if name == "lo" {
			continue
		}
		ifi := Iface{Name: name, Kind: ifaceKind(name)}
		base := "/sys/class/net/" + name
		if b, err := hostReadFile(base + "/address"); err == nil {
			ifi.MAC = strings.TrimSpace(string(b))
		}
		if b, err := hostReadFile(base + "/operstate"); err == nil {
			ifi.State = strings.TrimSpace(string(b))
		}
		if b, err := hostReadFile(base + "/speed"); err == nil {
			if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 {
				ifi.Speed = strconv.FormatInt(v, 10) + " Mb/s"
			}
		}
		if link, err := os.Readlink(base + "/master"); err == nil {
			ifi.Master = link[strings.LastIndex(link, "/")+1:]
		}
		if nic, err := net.InterfaceByName(name); err == nil {
			for _, a := range addrsOf(nic) {
				ip, _, err := net.ParseCIDR(a.String())
				if err != nil {
					continue
				}
				if ip.To4() != nil {
					if ifi.IP == "" {
						ifi.IP = ip.String()
					} else {
						ifi.Aliases = append(ifi.Aliases, ip.String())
					}
					ifi.HasV4 = true
				} else if ifi.IP6 == "" && !strings.HasPrefix(ip.String(), "fe80") {
					ifi.IP6 = ip.String()
				}
			}
		}
		out = append(out, ifi)
	}
	return out
}

func ifaceKind(name string) string {
	switch {
	case strings.HasPrefix(name, "br-") || name == "docker0":
		return "bridge"
	case strings.HasPrefix(name, "veth"):
		return "veth"
	case name == "eth0-ovs" || name == "ovs-system":
		return "ovs"
	case strings.HasPrefix(name, "wlan") || strings.HasPrefix(name, "wl"):
		return "wifi"
	case strings.HasPrefix(name, "eth") || strings.HasPrefix(name, "en"):
		return "eth"
	case strings.HasPrefix(name, "tailscale"):
		return "vpn"
	default:
		return "other"
	}
}

type Port struct {
	Proto   string `json:"proto"`
	Addr    string `json:"addr"`
	Port    string `json:"port"`
	Process string `json:"process"`
	PID     string `json:"pid"`
}

// 端口与连接列表在短时间窗口内多处复用（首页、网络页、安全页、体检各自都要问一次），
// 以前每处都单跑一次 ss；3 秒内共用一份，切数据源时在 resetSamplesForSource 里清掉。
var (
	portsTTL = &ttlSlice[Port]{ttl: 3 * time.Second, fn: listeningPortsRaw}
	connsTTL = &ttlSlice[Conn]{ttl: 3 * time.Second, fn: establishedConnsRaw}
)

func listeningPorts() []Port   { return portsTTL.get() }
func establishedConns() []Conn { return connsTTL.get() }

func listeningPortsRaw() []Port {
	s, err := ssRun("-lntupH")
	if err != nil || s == "" {
		s, err = ssRun("-lntuH") // 没有 -p 权限时退一步，至少把端口列出来
		if err != nil {
			return nil
		}
	}
	out := []byte(s)
	var rows []Port
	// 双栈监听（0.0.0.0:p 与 [::]:p）会被 ss 列成两行，按 proto+port 合并，
	// 否则端口统计与风险计数都会翻倍；绑定具体 IP 的条目仍然分别保留。
	dual := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		p := Port{Proto: f[0]}
		local := f[4]
		if i := strings.LastIndex(local, ":"); i > 0 {
			p.Addr = strings.Trim(local[:i], "[]*")
			p.Port = local[i+1:]
		}
		if len(f) >= 7 && strings.Contains(f[5], "users:") {
			proc := f[6]
			proc = strings.Trim(proc, "\"")
			if i := strings.Index(proc, "\""); i > 0 {
				proc = proc[:i]
			}
			p.Process = proc
		} else if len(f) >= 6 {
			users := f[len(f)-1]
			if strings.Contains(users, "users:") {
				s := strings.TrimPrefix(users, "users:")
				s = strings.Trim(s, "()\"")
				parts := strings.Split(s, ",")
				if len(parts) > 0 {
					p.Process = strings.Trim(parts[0], "\"")
				}
			}
		}
		if p.Addr == "0.0.0.0" || p.Addr == "::" || p.Addr == "*" {
			k := p.Proto + "|" + p.Port
			if dual[k] {
				continue
			}
			dual[k] = true
		}
		rows = append(rows, p)
	}
	return rows
}

type Conn struct {
	Local  string `json:"local"`
	Remote string `json:"remote"`
	State  string `json:"state"`
	Proc   string `json:"proc"`
}

func establishedConnsRaw() []Conn {
	s, err := ssRun("-tnpH", "state", "established")
	if err != nil {
		return nil
	}
	out := []byte(s)
	var rows []Conn
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		// ss 在 established 状态下不打印 State 列：f[0]/f[1] 是 Recv-Q/Send-Q，
		// 进程名在行尾的 users:(("nginx",pid=1,fd=3)) 里，之前整段被丢掉了
		proc := ""
		if i := strings.Index(line, "users:(("); i >= 0 {
			if j := strings.Index(line[i:], "\""); j > 0 {
				rest := line[i+j+1:]
				if k := strings.Index(rest, "\""); k > 0 {
					proc = rest[:k]
				}
			}
		}
		local, peer := ssLocalPeer(f)
		if local == "" || peer == "" {
			continue
		}
		rows = append(rows, Conn{State: "ESTABLISHED", Local: local, Remote: peer, Proc: proc})
	}
	return rows
}

func defaultGateway() string {
	b, err := hostReadFile("/proc/net/route")
	if err != nil {
		return "—"
	}
	for _, line := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		if f[1] == "00000000" {
			v, err := strconv.ParseUint(f[2], 16, 32)
			if err != nil {
				continue
			}
			return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String()
		}
	}
	return "—"
}

func dnsServers() []string {
	b, err := hostReadFile("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			out = append(out, f[1])
		}
	}
	return out
}

var (
	publicIPMu   sync.Mutex
	publicIPVal  string
	publicIPT    time.Time
	publicIPBusy bool
)

func publicIP() string {
	publicIPMu.Lock()
	if time.Since(publicIPT) < 10*time.Minute && publicIPVal != "" {
		v := publicIPVal
		publicIPMu.Unlock()
		return v
	}
	publicIPMu.Unlock()

	// 注意：查外网这几秒不能持锁，否则 pubIPCached() 会被堵在这里，
	// 首页接口跟着卡住（实测首屏白屏 7 秒就是这么来的）。
	// 系统 resolv.conf 里可能有一条不可达的 DNS（本机就这样），Go 解析器会把
	// 5 秒预算全耗在它身上，导致查 IP 永远超时。这里直接问公共 DNS。
	client := &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 3 * time.Second, Resolver: fastResolver}).DialContext,
			Proxy:       http.ProxyFromEnvironment,
		},
	}
	for _, u := range []string{"https://myip.ipip.net", "http://ip.3322.net", "https://api.ipify.org"} {
		resp, err := client.Get(u)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		resp.Body.Close()
		s := strings.TrimSpace(string(body))
		got := ""
		if ip := net.ParseIP(s); ip != nil {
			got = s
		} else if i := strings.Index(s, "当前 IP："); i >= 0 {
			if f := strings.Fields(s[i+len("当前 IP："):]); len(f) > 0 {
				got = f[0]
			}
		}
		if got != "" {
			publicIPMu.Lock()
			publicIPVal, publicIPT = got, time.Now()
			publicIPMu.Unlock()
			return got
		}
	}
	publicIPMu.Lock()
	publicIPT = time.Now()
	publicIPMu.Unlock()
	return ""
}

// fastResolver 跳过系统 resolv.conf 里不可达的 DNS，直接问公共 DNS。
// 只给"出网探测"这类内部请求用，不改系统配置。
var fastResolver = &net.Resolver{
	PreferGo: true,
	Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		d := &net.Dialer{Timeout: 2500 * time.Millisecond}
		var lastErr error
		for _, s := range []string{"114.114.114.114:53", "223.5.5.5:53", address} {
			if s == "" {
				continue
			}
			c, err := d.DialContext(ctx, "udp", s)
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		return nil, lastErr
	},
}

func apiNetwork(w http.ResponseWriter, r *http.Request) {
	// 这一屏要读的固定文件先合成一跳：远端模式下少 3 次往返
	hostPrefetch("/proc/net/dev", "/proc/net/route", "/etc/resolv.conf")
	ifs := interfaces()
	dns := dnsServers()
	gw := defaultGateway()
	// 监听端口与连接互不依赖，各跑一次 ss，并发取
	var (
		wg    sync.WaitGroup
		ports []Port
		conns []Conn
	)
	wg.Add(2)
	go func() { defer wg.Done(); ports = listeningPorts() }()
	go func() { defer wg.Done(); conns = establishedConns() }()
	wg.Wait()
	var rx, tx float64
	var trx, ttx uint64
	for _, i := range ifs {
		rx += i.RxRate
		tx += i.TxRate
		trx += i.RxBytes
		ttx += i.TxBytes
	}
	ok(w, map[string]any{
		"ifaces":     ifs,
		"gateway":    gw,
		"dns":        dns,
		"ports":      ports,
		"conns":      conns,
		"rx":         round2(rx),
		"tx":         round2(tx),
		"total_rx":   trx,
		"total_tx":   ttx,
		"public_ip":  pubIPCached(),
		"hostname":   hostname(),
		"history":    history(),
		"listen_cnt": len(ports),
		"conn_cnt":   len(conns),
	})
}

type DiagResult struct {
	OK      bool     `json:"ok"`
	Title   string   `json:"title"`
	Lines   []string `json:"lines"`
	Elapsed string   `json:"elapsed"`
	Error   string   `json:"error,omitempty"`
}

func apiNetdiag(w http.ResponseWriter, r *http.Request) {
	target := strings.TrimSpace(r.URL.Query().Get("target"))
	kind := r.URL.Query().Get("kind")
	if target == "" {
		ok(w, map[string]any{"dns": dnsServers(), "gateway": defaultGateway(), "public_ip": pubIPCached(), "hostname": hostname()})
		return
	}
	start := time.Now()
	var args []string
	switch kind {
	case "ping":
		args = []string{"-c", "4", "-W", "2", target}
	case "dns":
		args = []string{target}
	case "trace":
		args = []string{"-m", "8", "-w", "1", target}
	case "port":
		host, port := target, "80"
		if i := strings.LastIndex(target, ":"); i > 0 {
			host, port = target[:i], target[i+1:]
		}
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
		el := time.Since(start).Round(time.Millisecond).String()
		if err != nil {
			ok(w, DiagResult{OK: false, Title: "端口探测", Lines: []string{"连接 " + target + " 失败", err.Error()}, Elapsed: el})
			return
		}
		conn.Close()
		ok(w, DiagResult{OK: true, Title: "端口探测", Lines: []string{"TCP " + target + " 连接成功"}, Elapsed: el})
		return
	default:
		args = []string{"-c", "4", target}
	}
	cmdName := "ping"
	if kind == "dns" {
		cmdName = "nslookup"
		if _, err := exec.LookPath(cmdName); err != nil {
			cmdName = "getent"
			args = []string{"hosts", target}
		}
	}
	if kind == "trace" {
		cmdName = "traceroute"
	}
	if _, err := exec.LookPath(cmdName); err != nil {
		ok(w, DiagResult{OK: false, Title: "网络工具", Error: "系统缺少命令：" + cmdName})
		return
	}
	ctx, cancel := contextWithTimeout(20 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, cmdName, args...).CombinedOutput()
	el := time.Since(start).Round(time.Millisecond).String()
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	res := DiagResult{OK: err == nil, Title: cmdName + " " + target, Lines: lines, Elapsed: el}
	if err != nil {
		res.Error = err.Error()
	}
	ok(w, res)
}

func addrsOf(nic *net.Interface) []net.Addr {
	addrs, err := nic.Addrs()
	if err != nil {
		return nil
	}
	return addrs
}

// ssLocalPeer 从 ss 的一行里挑出「本端地址 / 对端地址」。
// 各版本的 ss 打不打印 State 列不一样（按 state 过滤时会省掉），
// 所以不能按固定下标取：第一个带冒号的字段就是本端地址，下一个是对端。
func ssLocalPeer(f []string) (local, peer string) {
	for i := 0; i+1 < len(f); i++ {
		if !strings.Contains(f[i], ":") || strings.HasPrefix(f[i], "users:") {
			continue
		}
		if strings.Contains(f[i+1], ":") && !strings.HasPrefix(f[i+1], "users:") {
			return f[i], f[i+1]
		}
	}
	return "", ""
}
