package main

// 网络连接：把 ss 看到的连接按「端口 / 来源 / 可疑 / 威胁」四个视角重排
// 四页签的字段一套，前端照着渲染。

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ---------------- 数据结构 ---------------- */

type NCConn struct {
	Proto      string  `json:"proto"`
	State      string  `json:"state"`
	Direction  string  `json:"direction"`
	Local      string  `json:"local"`
	Remote     string  `json:"remote"`
	RemoteIP   string  `json:"remote_ip"`
	Port       int     `json:"port"`
	LPort      int     `json:"lport"`
	Process    string  `json:"process"`
	PID        int     `json:"pid"`
	Country    string  `json:"country"`
	Region     string  `json:"region"`
	City       string  `json:"city"`
	CC         string  `json:"cc"`
	ISP        string  `json:"isp"`
	Kind       string  `json:"kind"`
	RateUp     float64 `json:"rate_up"`
	RateDown   float64 `json:"rate_down"`
	Suspicious bool    `json:"suspicious"`
	SuspReason string  `json:"susp_reason,omitempty"`
	PCount     int     `json:"pcount"`
	IsNew      bool    `json:"is_new"`
	Self       bool    `json:"self"`
	App        string  `json:"app,omitempty"`
}

type NCListen struct {
	Proto   string `json:"proto"`
	Addr    string `json:"addr"`
	Port    int    `json:"port"`
	Process string `json:"process"`
	Reach   string `json:"reach"`
}

type NCPortGroup struct {
	Port       int      `json:"port"`
	Ports      []int    `json:"ports"`
	Process    string   `json:"process"`
	Kind       string   `json:"kind"`
	Active     int      `json:"active"`
	Total      int      `json:"total"`
	IPs        int      `json:"ips"`
	Countries  []string `json:"countries"`
	Suspicious int      `json:"suspicious"`
	Loopback   bool     `json:"loopback"`
	LastActive string   `json:"last_active"`
	Reach      string   `json:"reach"`
	PubInbound int      `json:"pub_inbound"`
	Risk       string   `json:"risk,omitempty"`
	RiskNote   string   `json:"risk_note,omitempty"`
}

type NCPoint struct {
	IP         string   `json:"ip"`
	Country    string   `json:"country"`
	CC         string   `json:"cc"`
	City       string   `json:"city"`
	Private    bool     `json:"private"`
	Count      int      `json:"count"`
	States     []string `json:"states"`
	Procs      []string `json:"procs"`
	Suspicious bool     `json:"suspicious"`
	IsNew      bool     `json:"is_new"`
	LocalPorts []int    `json:"local_ports"`
	InCount    int      `json:"in_count"`
	OutCount   int      `json:"out_count"`
	Self       bool     `json:"self"`
	SuspReason string   `json:"susp_reason,omitempty"`
	Region     string   `json:"region,omitempty"`
}

type NCGeo struct {
	Country string  `json:"country"`
	Region  string  `json:"region"`
	CC      string  `json:"cc"`
	City    string  `json:"city"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

type NCToday struct {
	Date      string         `json:"date"`
	UniqIPs   int            `json:"uniq_ips"`
	MaxConns  int            `json:"max_conns"`
	Kinds     map[string]int `json:"kinds"`
	Countries map[string]int `json:"countries"`
}

type NCOutboundRank struct {
	Name       string  `json:"name"`
	Kind       string  `json:"kind"`
	RateUp     float64 `json:"rate_up"`
	RateDown   float64 `json:"rate_down"`
	Conns      int     `json:"conns"`
	Suspicious int     `json:"suspicious"`
	Note       string  `json:"note,omitempty"`
	App        string  `json:"app,omitempty"`
}

type NCReport struct {
	Points      []NCPoint        `json:"points"`
	Conns       []NCConn         `json:"conns"`
	Listens     []NCListen       `json:"listens"`
	Outbound    int              `json:"outbound"`
	Today       NCToday          `json:"today"`
	OutRank     []NCOutboundRank `json:"outbound_rank"`
	Inbound     int              `json:"inbound"`
	LocalConns  int              `json:"local_conns"`
	TotalConns  int              `json:"total_conns"`
	ActiveConns int              `json:"active_conns"`
	PortGroups  []NCPortGroup    `json:"port_groups"`
	Countries   []string         `json:"countries"`
	Suspicious  int              `json:"suspicious"`
	LocalBase   NCGeo            `json:"local_base"`
	PubIP       string           `json:"public_ip"`
	At          string           `json:"at"`
}

type NCHistPoint struct {
	At     string `json:"at"`
	Active int    `json:"active"`
	In     int    `json:"in"`
	Out    int    `json:"out"`
	IPs    int    `json:"ips"`
	Susp   int    `json:"susp"`
}

type NCHist struct {
	Avg    int           `json:"avg"`
	Hours  int           `json:"hours"`
	Last   *NCHistPoint  `json:"last"`
	Max    int           `json:"max"`
	Now    string        `json:"now"`
	PeakAt string        `json:"peak_at"`
	Points []NCHistPoint `json:"points"`
}

type NCThreat struct {
	IP       string `json:"ip"`
	Country  string `json:"country"`
	Region   string `json:"region"`
	CC       string `json:"cc"`
	Reason   string `json:"reason"`
	Level    string `json:"level"`
	Hits     int    `json:"hits"`
	LastSeen string `json:"last_seen"`
	Self     bool   `json:"self"`
}

type NCBan struct {
	IP      string `json:"ip"`
	Country string `json:"country"`
	Reason  string `json:"reason"`
	At      string `json:"at"`
	Until   string `json:"until,omitempty"`
}

type NCWhite struct {
	IP     string `json:"ip"`
	Reason string `json:"reason"`
	At     string `json:"at"`
}

type netSecStore struct {
	Threats map[string]*NCThreat `json:"threats"`
	Bans    []NCBan              `json:"bans"`
	White   []NCWhite            `json:"white"`
	Seen    map[string]string    `json:"seen"`
	Day     string               `json:"day"`
}

/* ---------------- 缓存与状态 ---------------- */

var (
	ncMu         sync.Mutex
	ncCache      *NCReport
	ncCacheAt    time.Time
	ncSec        = netSecStore{Threats: map[string]*NCThreat{}, Seen: map[string]string{}}
	ncSecReady   bool
	ncHistMu     sync.Mutex
	ncFlowMu     sync.Mutex
	ncFlowPrev   = map[string]ncFlowSample{}
	ncFlowPrevAt time.Time
	ncFlowTop    []NCOutboundRank
	ncConnRate   = map[string][2]float64{}
	ncProcRate   = map[int][2]float64{}
	ncLastSeen   = map[int]time.Time{}
)

type ncFlowSample struct {
	Up   uint64
	Down uint64
	Proc string
	PID  int
	Port int
	Pub  bool
}

func ncLoadSec() {
	if ncSecReady {
		return
	}
	ncSecReady = true
	b, err := hostReadFile(dataPath("net_sec.json"))
	if err == nil {
		_ = json.Unmarshal(b, &ncSec)
	}
	if ncSec.Threats == nil {
		ncSec.Threats = map[string]*NCThreat{}
	}
	if ncSec.Seen == nil {
		ncSec.Seen = map[string]string{}
	}
	// 早期版本把 udp 通配行当成了来源（IP 会是 *），这类脏记录直接扔掉
	for ip := range ncSec.Threats {
		if net.ParseIP(ip) == nil {
			delete(ncSec.Threats, ip)
		}
	}
	for i := len(ncSec.Bans) - 1; i >= 0; i-- {
		if net.ParseIP(ncSec.Bans[i].IP) == nil {
			ncSec.Bans = append(ncSec.Bans[:i], ncSec.Bans[i+1:]...)
		}
	}
	// 换天就把「今天首见」清掉，不然「新」标签会一直挂着
	today := time.Now().Format("2006-01-02")
	if ncSec.Day != today {
		ncSec.Seen = map[string]string{}
		ncSec.Day = today
	}
	// 临时封禁到期要真的解掉，不能只从列表里消失
	now := time.Now()
	keep := ncSec.Bans[:0]
	for _, b := range ncSec.Bans {
		if b.Until != "" {
			if t, err := time.Parse("2006-01-02 15:04", b.Until); err == nil && t.Before(now) {
				ncIptables("-D", b.IP)
				continue
			}
		}
		keep = append(keep, b)
	}
	ncSec.Bans = keep
}

func ncSaveSec() {
	b, err := json.MarshalIndent(ncSec, "", "  ")
	if err == nil {
		_ = hostWriteFile(dataPath("net_sec.json"), b, 0644)
	}
}

/* ---------------- ss 解析 ---------------- */

var ncProcRe = regexp.MustCompile(`\("([^"]+)",pid=(\d+)`)

func ncSplitAddr(s string) (string, int) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", 0
	}
	// IPv6 带 zone：fe80::1%eth0:22
	if i := strings.LastIndex(s, ":"); i >= 0 {
		host, port := s[:i], s[i+1:]
		host = strings.TrimPrefix(host, "[")
		host = strings.TrimSuffix(host, "]")
		if j := strings.Index(host, "%"); j > 0 {
			host = host[:j]
		}
		p, _ := strconv.Atoi(strings.TrimSpace(port))
		return host, p
	}
	return s, 0
}

func ncIsPrivate(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	if p.IsLoopback() || p.IsPrivate() || p.IsLinkLocalUnicast() || p.IsLinkLocalMulticast() || p.IsUnspecified() {
		return true
	}
	// 100.64.0.0/10 运营商 NAT 段，也算内网
	if v4 := p.To4(); v4 != nil && v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return true
	}
	return false
}

func ncIsWildcard(host string) bool {
	return host == "" || host == "*" || host == "0.0.0.0" || host == "::" || host == "::*"
}

// 本机网卡地址集合，30 秒内复用。net.Interfaces() 在 Windows / macOS 上一次要几毫秒到几十毫秒，
// 而 ncConns 会对每一条公网连接都问一遍：上百条连接就是十几秒，网络页每 2 秒刷一次必卡死。
var (
	ncSelfMu sync.Mutex
	ncSelfIP map[string]bool
	ncSelfAt time.Time
)

func ncSelfAddrs() map[string]bool {
	ncSelfMu.Lock()
	if ncSelfIP != nil && time.Since(ncSelfAt) < 30*time.Second {
		m := ncSelfIP
		ncSelfMu.Unlock()
		return m
	}
	ncSelfMu.Unlock()

	ips := map[string]bool{}
	if ifs, err := net.Interfaces(); err == nil {
		for _, i := range ifs {
			addrs, err := i.Addrs()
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
				if ip != nil {
					ips[ip.String()] = true
				}
			}
		}
	}
	ncSelfMu.Lock()
	ncSelfIP, ncSelfAt = ips, time.Now()
	ncSelfMu.Unlock()
	return ips
}

// ncAddrSelf 判断某个地址是不是本机自己的地址（回环或任一网卡地址）
func ncAddrSelf(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	if p.IsLoopback() || p.IsUnspecified() {
		return true
	}
	return ncSelfAddrs()[p.String()]
}

func ncKind(port int, proc string) string {
	switch port {
	case 22:
		return "SSH"
	case 80, 81, 8080, 8000, 3000, 5000:
		return "Web"
	case 443, 8443:
		return "Web"
	case 53:
		return "DNS"
	case 445, 139:
		return "SMB"
	case 3306:
		return "MySQL"
	case 5432:
		return "PostgreSQL"
	case 6379:
		return "Redis"
	case 5666:
		return "管理"
	case 3702, 1900, 5353:
		return "发现"
	case 9000:
		return "面板"
	}
	lp := strings.ToLower(proc)
	switch {
	case strings.Contains(lp, "ssh"):
		return "SSH"
	case strings.Contains(lp, "nginx"), strings.Contains(lp, "caddy"), strings.Contains(lp, "http"):
		return "Web"
	case strings.Contains(lp, "dnsmasq"), strings.Contains(lp, "coredns"):
		return "DNS"
	case strings.Contains(lp, "smbd"), strings.Contains(lp, "samba"):
		return "SMB"
	case strings.Contains(lp, "docker"), strings.Contains(lp, "containerd"):
		return "容器"
	}
	return ""
}

func ncStateActive(st string) bool {
	return st == "ESTAB" || st == "ESTABLISHED" || st == "SYN-SENT" || st == "SYN-RECV"
}

func ncStateHalfOpen(st string) bool {
	return st == "SYN-SENT" || st == "SYN-RECV"
}

/* ---------------- 监听端口 ---------------- */

// ncCapture 一次 ss 调用同时拿到监听端口和连接。
// 以前 ncListens 与 ncConns 各跑一次 ss：远端模式下是两条 SSH 往返，还要在目标机上
// 把 /proc 扫两遍；而 -tunapH 的输出本来就同时包含 LISTEN 与 UNCONN 行，拆一次就够。
func ncCapture() ([]NCListen, []NCConn) {
	listens := []NCListen{}
	conns := []NCConn{}
	out, err := ssRun("-tunapH")
	if err != nil {
		return listens, conns
	}
	type ssRow struct {
		proto, state, local, peer string
		proc                      string
		pid                       int
	}
	rows := []ssRow{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		proto := f[0]
		if proto != "tcp" && proto != "udp" {
			continue
		}
		r := ssRow{proto: proto, state: f[1], local: f[4], peer: f[5]}
		if m := ncProcRe.FindStringSubmatch(line); len(m) > 1 {
			r.proc = m[1]
			if len(m) > 2 {
				r.pid, _ = strconv.Atoi(m[2])
			}
		}
		rows = append(rows, r)
	}

	// 监听项：tcp 的 LISTEN、udp 没连对端的 UNCONN（对端是通配地址）。
	isListen := func(r ssRow) bool {
		if r.state != "LISTEN" && r.state != "UNCONN" {
			return false
		}
		ph, _ := ncSplitAddr(r.peer)
		return ncIsWildcard(ph)
	}

	reachByPort := map[int]string{}
	procByPort := map[int]string{}
	for _, r := range rows {
		if !isListen(r) {
			continue
		}
		host, port := ncSplitAddr(r.local)
		if port == 0 {
			continue
		}
		reach := "lan"
		if ncIsWildcard(host) {
			reach = "public"
		} else if strings.HasPrefix(host, "127.") || host == "::1" {
			reach = "local"
		}
		l := NCListen{Proto: r.proto, Addr: r.local, Port: port, Process: r.proc, Reach: reach}
		listens = append(listens, l)
		old, ok := reachByPort[l.Port]
		if !ok || (old == "lan" && l.Reach == "public") || (old == "local" && l.Reach != "local") {
			reachByPort[l.Port] = l.Reach
		}
		if l.Process != "" {
			procByPort[l.Port] = l.Process
		}
	}

	for _, r := range rows {
		if isListen(r) {
			continue
		}
		_, lport := ncSplitAddr(r.local)
		rhost, rport := ncSplitAddr(r.peer)
		// 监听项已经单独归到 listens；udp 没有对端的一律跳过
		if lport == 0 || rport == 0 || ncIsWildcard(rhost) {
			continue
		}
		proc := r.proc
		pid := r.pid
		if proc == "" {
			proc = procByPort[lport]
		}
		if proc == "" {
			proc = procByPort[rport]
		}
		// 方向：对端是内网 / 本机 → 内网；本机端口就是监听端口 → 入站；否则出站
		dir := "OUT"
		if ncIsPrivate(rhost) || rhost == "" {
			dir = "LOCAL"
		} else if _, ok := reachByPort[lport]; ok {
			dir = "IN"
		}
		c := NCConn{
			Proto: r.proto, State: r.state, Direction: dir,
			Local: r.local, Remote: r.peer, RemoteIP: rhost,
			Port: rport, LPort: lport, Process: proc, PID: pid,
			Kind: ncKind(lport, proc), PCount: 1,
		}
		if c.Kind == "" {
			c.Kind = ncKind(rport, proc)
		}
		// 归属地
		switch {
		case ncAddrSelf(rhost) || rhost == "127.0.0.1" || rhost == "::1":
			c.Country, c.City, c.Self = "本机", "本机", true
		case ncIsPrivate(rhost):
			c.Country, c.City = "局域网", "本地网络"
		default:
			c.Country = "公网"
		}
		conns = append(conns, c)
	}
	return listens, conns
}

// ncConnList 只要连接列表（流量采样按进程汇总用）
func ncConnList() []NCConn {
	_, conns := ncCapture()
	return conns
}

/* ---------------- 汇总 ---------------- */

func ncAggregate(conns []NCConn, listens []NCListen, pubIP string) *NCReport {
	r := &NCReport{
		Points: []NCPoint{}, Conns: conns, Listens: listens,
		PortGroups: []NCPortGroup{}, Countries: []string{}, OutRank: []NCOutboundRank{},
		Today: NCToday{Date: time.Now().Format("2006-01-02"), Kinds: map[string]int{}, Countries: map[string]int{}},
		At:    time.Now().Format("2006-01-02 15:04:05"),
	}
	reachByPort := map[int]string{}
	for _, l := range listens {
		if reachByPort[l.Port] == "" || l.Reach == "public" {
			reachByPort[l.Port] = l.Reach
		}
	}

	// 按来源 IP 聚合
	byIP := map[string]*NCPoint{}
	portSet := map[string]map[int]bool{}
	halfOpen := map[string]int{}
	for i := range conns {
		c := &conns[i]
		if c.RemoteIP == "" {
			continue
		}
		p := byIP[c.RemoteIP]
		if p == nil {
			p = &NCPoint{IP: c.RemoteIP, Country: c.Country, CC: c.CC, City: c.City,
				Private: ncIsPrivate(c.RemoteIP), Self: c.Self, States: []string{}, Procs: []string{}, LocalPorts: []int{}}
			byIP[c.RemoteIP] = p
			portSet[c.RemoteIP] = map[int]bool{}
		}
		p.Count++
		if c.Direction == "IN" {
			p.InCount++
		} else if c.Direction == "OUT" {
			p.OutCount++
		}
		if _, ok := portSet[c.RemoteIP][c.LPort]; !ok && c.LPort > 0 {
			portSet[c.RemoteIP][c.LPort] = true
			p.LocalPorts = append(p.LocalPorts, c.LPort)
		}
		if !ncContains(p.States, c.State) {
			p.States = append(p.States, c.State)
		}
		if c.Process != "" && !ncContains(p.Procs, c.Process) {
			p.Procs = append(p.Procs, c.Process)
		}
		if ncStateHalfOpen(c.State) {
			halfOpen[c.RemoteIP]++
		}
	}

	// 可疑判定：内网不参与
	for ip, p := range byIP {
		if p.Private || p.Self {
			continue
		}
		var reasons []string
		if len(p.LocalPorts) >= 5 {
			reasons = append(reasons, "摸了 "+strconv.Itoa(len(p.LocalPorts))+" 个端口")
		}
		if p.Count >= 10 {
			reasons = append(reasons, strconv.Itoa(p.Count)+" 条连接")
		}
		if halfOpen[ip] >= 3 {
			reasons = append(reasons, strconv.Itoa(halfOpen[ip])+" 条半开连接")
		}
		if len(reasons) > 0 {
			p.Suspicious = true
			p.SuspReason = strings.Join(reasons, " · ")
		}
	}

	// 端口分组
	groups := map[int]*NCPortGroup{}
	for i := range conns {
		c := &conns[i]
		// 只按「本机正在监听的端口」聚合：出站的临时端口不是服务
		if _, ok := reachByPort[c.LPort]; !ok {
			continue
		}
		g := groups[c.LPort]
		if g == nil {
			g = &NCPortGroup{Port: c.LPort, Ports: []int{c.LPort}, Process: c.Process,
				Kind: c.Kind, Countries: []string{}, Reach: reachByPort[c.LPort]}
			if g.Reach == "" {
				g.Reach = "lan"
			}
			groups[c.LPort] = g
		}
		if g.Process == "" {
			g.Process = c.Process
		}
		g.Total++
		if ncStateActive(c.State) {
			g.Active++
		}
		if c.Suspicious {
			g.Suspicious++
		}
		if !ncContains(g.Countries, c.Country) {
			g.Countries = append(g.Countries, c.Country)
		}
		if !c.Self && !ncIsPrivate(c.RemoteIP) && ncStateActive(c.State) {
			g.PubInbound++
		}
	}
	// IP 去重 + 最近活动 + 风险端口
	groupIPs := map[int]map[string]bool{}
	for i := range conns {
		c := &conns[i]
		if _, ok := groups[c.LPort]; !ok {
			continue
		}
		if groupIPs[c.LPort] == nil {
			groupIPs[c.LPort] = map[string]bool{}
		}
		groupIPs[c.LPort][c.RemoteIP] = true
	}
	now := time.Now()
	for port, g := range groups {
		g.IPs = len(groupIPs[port])
		g.Loopback = g.Reach == "local"
		if t, ok := ncLastSeen[port]; ok {
			d := now.Sub(t)
			switch {
			case d < time.Minute:
				g.LastActive = "刚刚"
			case d < time.Hour:
				g.LastActive = strconv.Itoa(int(d.Minutes())) + " 分钟前"
			default:
				g.LastActive = strconv.Itoa(int(d.Hours())) + " 小时前"
			}
		} else {
			g.LastActive = "刚刚"
		}
		ncLastSeen[port] = now
		if note, lv := ncPortRisk(port); lv != "" {
			g.Risk, g.RiskNote = lv, note
		}
		r.PortGroups = append(r.PortGroups, *g)
	}
	sort.Slice(r.PortGroups, func(i, j int) bool {
		if r.PortGroups[i].Active != r.PortGroups[j].Active {
			return r.PortGroups[i].Active > r.PortGroups[j].Active
		}
		return r.PortGroups[i].Port < r.PortGroups[j].Port
	})

	// 计数
	for i := range conns {
		c := &conns[i]
		if ncStateActive(c.State) {
			r.ActiveConns++
			switch c.Direction {
			case "IN":
				r.Inbound++
			case "OUT":
				r.Outbound++
			default:
				r.LocalConns++
			}
		}
		if c.Suspicious {
			r.Suspicious++
		}
	}
	r.TotalConns = len(conns)
	r.Points = []NCPoint{}
	for _, p := range byIP {
		r.Points = append(r.Points, *p)
	}
	sort.Slice(r.Points, func(i, j int) bool { return r.Points[i].Count > r.Points[j].Count })

	// 国家/地区（今天）
	for _, c := range conns {
		if c.Country != "" && c.Country != "本机" {
			r.Today.Countries[c.Country]++
		}
		if c.Kind != "" {
			r.Today.Kinds[c.Kind]++
		}
	}
	for k := range r.Today.Countries {
		r.Countries = append(r.Countries, k)
	}
	sort.Strings(r.Countries)
	r.Today.UniqIPs = len(byIP)
	r.Today.MaxConns = r.ActiveConns

	// 本机出口位置
	r.LocalBase = NCGeo{Country: "中国", Region: "", City: ""}
	if b := remoteLocalBase(); b != nil {
		r.LocalBase = *b
	}
	r.PubIP = pubIP
	ncFlowMu.Lock()
	rates := make(map[string][2]float64, len(ncConnRate))
	for k, v := range ncConnRate {
		rates[k] = v
	}
	ncFlowMu.Unlock()
	for i := range r.Conns {
		if v, ok := rates[r.Conns[i].Local+"|"+r.Conns[i].Remote]; ok {
			r.Conns[i].RateUp, r.Conns[i].RateDown = v[0], v[1]
		}
	}
	r.OutRank = ncFlowRank()
	return r
}

func ncContains(arr []string, s string) bool {
	for _, v := range arr {
		if v == s {
			return true
		}
	}
	return false
}

// 高危端口：只标真正有风险的，不去吓人
func ncPortRisk(port int) (string, string) {
	switch port {
	case 23:
		return "Telnet 明文传输口令，建议关掉改用 SSH", "danger"
	case 21:
		return "FTP 明文传输，口令和文件都能被中间人看到", "danger"
	case 3389:
		return "RDP 暴露在网络上极易被爆破，建议只在内网开", "danger"
	case 445, 139:
		return "SMB 暴露会被勒索软件扫描利用", "danger"
	case 6379, 27017, 9200, 11211:
		return "数据库/缓存端口无认证暴露，数据可被直接读写", "danger"
	case 3306, 5432:
		return "数据库端口对外开放，建议只监听本机", "warning"
	case 5900:
		return "VNC 多数无强口令，暴露风险高", "warning"
	case 8080, 8888:
		return "常见管理面板端口，建议加访问控制", "warning"
	}
	return "", ""
}

/* ---------------- 流量排行（ss -tin 字节差分） ---------------- */

func ncSampleFlow() {
	out, err := ssRun("-tunpH")
	if err != nil {
		return
	}
	now := time.Now()
	ncFlowMu.Lock()
	defer ncFlowMu.Unlock()
	if ncFlowPrevAt.IsZero() {
		ncFlowPrevAt = now
	}
	dt := now.Sub(ncFlowPrevAt).Seconds()
	if dt < 1 {
		dt = 1
	}
	// -t 的详细字节数在第二行（缩进行），所以自己按行扫
	detailOut, err2 := ssRun("-tinpH")
	_ = out
	if err2 != nil {
		return
	}
	cur := map[string]ncFlowSample{}
	lines := strings.Split(detailOut, "\n")
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.HasPrefix(line, "\t") || strings.HasPrefix(line, " ") {
			continue
		}
		f := strings.Fields(line)
		// ss -tinpH 不带 netid（State 打头），ss -tunapH 带（tcp/udp 打头），两种都要认
		base := 3
		if len(f) > 5 && (f[0] == "tcp" || f[0] == "udp") {
			base = 4
		}
		if len(f) < base+2 {
			continue
		}
		local, peer := f[base], f[base+1]
		key := local + "|" + peer
		proc := ""
		pid := 0
		if m := ncProcRe.FindStringSubmatch(line); len(m) > 2 {
			proc = m[1]
			pid, _ = strconv.Atoi(m[2])
		}
		rhost, rport := ncSplitAddr(peer)
		s := ncFlowSample{Proc: proc, PID: pid, Port: rport, Pub: !ncIsPrivate(rhost)}
		if i+1 < len(lines) && (strings.HasPrefix(lines[i+1], "\t") || strings.HasPrefix(lines[i+1], " ")) {
			info := lines[i+1]
			s.Up = ncFieldUint(info, "bytes_acked:")
			s.Down = ncFieldUint(info, "bytes_received:")
		}
		cur[key] = s
	}
	// 单连接速率：全部连接表的「流量」列直接用
	rates := map[string][2]float64{}
	for key, s := range cur {
		if prev, ok := ncFlowPrev[key]; ok {
			up, down := float64(0), float64(0)
			if s.Up >= prev.Up {
				up = float64(s.Up-prev.Up) / dt
			}
			if s.Down >= prev.Down {
				down = float64(s.Down-prev.Down) / dt
			}
			if up > 0 || down > 0 {
				rates[key] = [2]float64{up, down}
			}
		}
	}
	ncConnRate = rates
	// 按进程聚合差分
	type agg struct {
		up, down float64
		conns    int
	}
	sum := map[string]*agg{}
	for key, s := range cur {
		prev, ok := ncFlowPrev[key]
		if !ok || !s.Pub || s.Proc == "" {
			continue
		}
		up := float64(0)
		down := float64(0)
		if s.Up >= prev.Up {
			up = float64(s.Up-prev.Up) / dt
		}
		if s.Down >= prev.Down {
			down = float64(s.Down-prev.Down) / dt
		}
		if up <= 0 && down <= 0 {
			continue
		}
		a := sum[s.Proc]
		if a == nil {
			a = &agg{}
			sum[s.Proc] = a
		}
		a.up += up
		a.down += down
		a.conns++
	}
	rank := []NCOutboundRank{}
	for name, a := range sum {
		rank = append(rank, NCOutboundRank{Name: name, Kind: ncKindName(name),
			RateUp: a.up, RateDown: a.down, Conns: a.conns})
	}
	sort.Slice(rank, func(i, j int) bool {
		return rank[i].RateUp+rank[i].RateDown > rank[j].RateUp+rank[j].RateDown
	})
	if len(rank) > 6 {
		rank = rank[:6]
	}
	ncFlowTop = rank
	// 服务进程页要的是「每个 PID 的上下行」，这里顺手按 pid 再聚合一份
	// （上面的 sum 按进程名聚合且只算公网连接，服务进程页要连内网一起算）
	pidSum := map[int][2]float64{}
	for key, s := range cur {
		prev, ok := ncFlowPrev[key]
		if !ok || s.PID == 0 {
			continue
		}
		up := float64(0)
		down := float64(0)
		if s.Up >= prev.Up {
			up = float64(s.Up-prev.Up) / dt
		}
		if s.Down >= prev.Down {
			down = float64(s.Down-prev.Down) / dt
		}
		if up <= 0 && down <= 0 {
			continue
		}
		v := pidSum[s.PID]
		pidSum[s.PID] = [2]float64{v[0] + up, v[1] + down}
	}
	ncProcRate = pidSum
	ncFlowPrev = cur
	ncFlowPrevAt = now
}

// ncProcRates 取某个进程的实时上下行（B/s），采样间隔 10 秒，取不到就是 0
func ncProcRates(pid int) (up, down float64) {
	ncFlowMu.Lock()
	defer ncFlowMu.Unlock()
	if v, ok := ncProcRate[pid]; ok {
		return v[0], v[1]
	}
	return 0, 0
}

func ncKindName(proc string) string {
	return ncKind(0, proc)
}

func ncFieldUint(s, key string) uint64 {
	i := strings.Index(s, key)
	if i < 0 {
		return 0
	}
	rest := s[i+len(key):]
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	v, _ := strconv.ParseUint(rest[:j], 10, 64)
	return v
}

func ncFlowRank() []NCOutboundRank {
	ncFlowMu.Lock()
	defer ncFlowMu.Unlock()
	out := make([]NCOutboundRank, len(ncFlowTop))
	copy(out, ncFlowTop)
	return out
}

/* ---------------- 趋势历史 ---------------- */

func ncLoadHist() []NCHistPoint {
	b, err := hostReadFile(dataPath("net_hist.json"))
	if err != nil {
		return []NCHistPoint{}
	}
	var pts []NCHistPoint
	_ = json.Unmarshal(b, &pts)
	return pts
}

func ncSaveHist(pts []NCHistPoint) {
	b, err := json.Marshal(pts)
	if err == nil {
		_ = hostWriteFile(dataPath("net_hist.json"), b, 0644)
	}
}

func ncSampleHist() {
	r := ncReport()
	if r == nil {
		return
	}
	ncHistMu.Lock()
	defer ncHistMu.Unlock()
	pts := ncLoadHist()
	p := NCHistPoint{At: time.Now().Format("2006-01-02 15:04"),
		Active: r.Outbound, In: r.Inbound, Out: r.Outbound,
		IPs: len(r.Points), Susp: r.Suspicious}
	if n := len(pts); n > 0 && pts[n-1].At == p.At {
		pts[n-1] = p
	} else {
		pts = append(pts, p)
	}
	cut := time.Now().Add(-24 * time.Hour)
	keep := pts[:0]
	for _, x := range pts {
		if t, err := time.Parse("2006-01-02 15:04", x.At); err == nil && t.After(cut) {
			keep = append(keep, x)
		}
	}
	ncSaveHist(keep)
}

func ncHist() NCHist {
	ncHistMu.Lock()
	pts := ncLoadHist()
	ncHistMu.Unlock()
	h := NCHist{Hours: 24, Points: pts, Now: time.Now().Format("2006-01-02 15:04")}
	if len(pts) == 0 {
		return h
	}
	sum := 0
	for _, p := range pts {
		sum += p.Active
		if p.Active > h.Max {
			h.Max = p.Active
			h.PeakAt = p.At
		}
	}
	h.Avg = sum / len(pts)
	last := pts[len(pts)-1]
	h.Last = &last
	return h
}

/* ---------------- 威胁 / 封禁 ---------------- */

func ncUpsertThreats(r *NCReport) {
	ncMu.Lock()
	ncLoadSec()
	changed := false
	for _, p := range r.Points {
		if !p.Suspicious || p.Private || p.Self || net.ParseIP(p.IP) == nil {
			continue
		}
		t := ncSec.Threats[p.IP]
		if t == nil {
			t = &NCThreat{IP: p.IP, Country: p.Country, CC: p.CC, Region: p.Region,
				Level: "warn", Self: p.Self}
			ncSec.Threats[p.IP] = t
		}
		t.Hits++
		t.Reason = p.SuspReason
		t.LastSeen = time.Now().Format("01-02 15:04")
		if len(p.LocalPorts) >= 5 {
			t.Level = "danger"
		}
		changed = true
	}
	if changed {
		ncSaveSec()
	}
	ncMu.Unlock()
}

func ncThreatList(sub string) ([]NCThreat, map[string]int) {
	ncMu.Lock()
	ncLoadSec()
	banned := map[string]bool{}
	for _, b := range ncSec.Bans {
		banned[b.IP] = true
	}
	out := []NCThreat{}
	counts := map[string]int{"pending": 0, "banned": 0}
	now := time.Now().Format("01-02 15:04")
	for _, t := range ncSec.Threats {
		t.Self = ncAddrSelf(t.IP)
		if banned[t.IP] {
			counts["banned"]++
			if sub == "banned" {
				out = append(out, *t)
			}
			continue
		}
		counts["pending"]++
		if sub == "pending" {
			out = append(out, *t)
		}
	}
	_ = now
	ncMu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Hits > out[j].Hits })
	return out, counts
}

func ncIptables(action, ip string) error {
	p := net.ParseIP(ip)
	if p == nil {
		return nil
	}
	// 先把同 IP 的旧规则清掉，避免重复 -I 把 INPUT 链撑爆
	for i := 0; i < 6; i++ {
		if err := hostCommand("iptables", "-D", "INPUT", "-s", ip, "-j", "DROP").Run(); err != nil {
			break
		}
	}
	if action == "-D" {
		return nil
	}
	return hostCommand("iptables", "-I", "INPUT", "-s", ip, "-j", "DROP").Run()
}

func ncBan(ip, country, reason, action string) {
	ncMu.Lock()
	ncLoadSec()
	switch action {
	case "unban":
		_ = ncIptables("-D", ip)
		keep := ncSec.Bans[:0]
		for _, b := range ncSec.Bans {
			if b.IP != ip {
				keep = append(keep, b)
			}
		}
		ncSec.Bans = keep
	case "ignore":
		delete(ncSec.Threats, ip)
	case "white":
		found := false
		for _, w := range ncSec.White {
			if w.IP == ip {
				found = true
			}
		}
		if !found {
			ncSec.White = append(ncSec.White, NCWhite{IP: ip, Reason: reason, At: time.Now().Format("01-02 15:04")})
		}
		delete(ncSec.Threats, ip)
	default:
		b := NCBan{IP: ip, Country: country, Reason: reason, At: time.Now().Format("01-02 15:04")}
		if action == "ban1h" {
			b.Until = time.Now().Add(time.Hour).Format("2006-01-02 15:04")
		}
		// 已在封禁列表里就更新时间
		replaced := false
		for i := range ncSec.Bans {
			if ncSec.Bans[i].IP == ip {
				ncSec.Bans[i] = b
				replaced = true
			}
		}
		if !replaced {
			ncSec.Bans = append(ncSec.Bans, b)
		}
		_ = ncIptables("-I", ip)
	}
	ncSaveSec()
	ncMu.Unlock()
}

/* ---------------- 报表缓存 ---------------- */

func ncBuild() *NCReport {
	ncMu.Lock()
	ncLoadSec()
	ncMu.Unlock()
	listens, conns := ncCapture()
	r := ncAggregate(conns, listens, pubIPCached())
	// 标记今日首见 + 可疑
	ncMu.Lock()
	ncLoadSec()
	today := time.Now().Format("2006-01-02")
	for i := range r.Points {
		p := &r.Points[i]
		if _, ok := ncSec.Seen[p.IP]; !ok {
			ncSec.Seen[p.IP] = today
			p.IsNew = true
		}
	}
	for i := range r.Conns {
		if _, ok := ncSec.Seen[r.Conns[i].RemoteIP]; ok {
			r.Conns[i].IsNew = false
		}
	}
	ncSec.Day = today
	ncSaveSec()
	ncMu.Unlock()
	ncUpsertThreats(r)
	return r
}

// ncFlight 合并并发的重建：页面轮询与后台采样常在同一瞬间撞上来，
// 不合并就会同时跑两遍 ss 采集。
var ncFlight struct {
	mu sync.Mutex
	ch chan struct{}
}

func ncReport() *NCReport {
	for {
		ncMu.Lock()
		c, at := ncCache, ncCacheAt
		ncMu.Unlock()
		if c != nil && time.Since(at) < 2*time.Second {
			return c
		}
		ncFlight.mu.Lock()
		if ch := ncFlight.ch; ch != nil {
			ncFlight.mu.Unlock()
			<-ch
			continue
		}
		ch := make(chan struct{})
		ncFlight.ch = ch
		ncFlight.mu.Unlock()

		r := ncBuild()
		ncMu.Lock()
		ncCache, ncCacheAt = r, time.Now()
		ncMu.Unlock()

		ncFlight.mu.Lock()
		ncFlight.ch = nil
		ncFlight.mu.Unlock()
		close(ch)
		return r
	}
}

/* ---------------- HTTP ---------------- */

func apiNetConns(w http.ResponseWriter, r *http.Request) {
	rep := ncReport()
	ok(w, rep)
}

func apiNetHist(w http.ResponseWriter, r *http.Request) {
	ok(w, ncHist())
}

func apiNetThreats(w http.ResponseWriter, r *http.Request) {
	sub := r.URL.Query().Get("sub")
	if sub == "" {
		sub = "pending"
	}
	list, counts := ncThreatList(sub)
	if list == nil {
		list = []NCThreat{}
	}
	ok(w, map[string]any{"threats": list, "counts": counts})
}

func apiNetBans(w http.ResponseWriter, r *http.Request) {
	ncMu.Lock()
	ncLoadSec()
	bans := append([]NCBan{}, ncSec.Bans...)
	white := append([]NCWhite{}, ncSec.White...)
	ncMu.Unlock()
	if bans == nil {
		bans = []NCBan{}
	}
	if white == nil {
		white = []NCWhite{}
	}
	ok(w, map[string]any{"bans": bans, "white": white, "now": time.Now().Format("2006-01-02 15:04")})
}

func apiNetDispose(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IP      string `json:"ip"`
		Action  string `json:"action"`
		Country string `json:"country"`
		Reason  string `json:"reason"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.IP == "" || net.ParseIP(body.IP) == nil {
		fail(w, errors.New("IP 不合法"))
		return
	}
	ncBan(body.IP, body.Country, body.Reason, body.Action)
	ncInvalidate()
	ok(w, map[string]any{"ip": body.IP, "action": body.Action})
}

func apiNetUnban(w http.ResponseWriter, r *http.Request) {
	apiNetDispose(w, r)
}

func apiNetThreatClear(w http.ResponseWriter, r *http.Request) {
	ncMu.Lock()
	ncLoadSec()
	banned := map[string]bool{}
	for _, b := range ncSec.Bans {
		banned[b.IP] = true
	}
	for ip := range ncSec.Threats {
		if !banned[ip] {
			delete(ncSec.Threats, ip)
		}
	}
	ncSaveSec()
	ncMu.Unlock()
	ok(w, map[string]any{"cleared": true})
}

func ncInvalidate() {
	ncMu.Lock()
	ncCache, ncCacheAt = nil, time.Time{}
	ncMu.Unlock()
}

func startNetSampler() {
	go func() {
		// 先采一个基准，10 秒后才有速率；趋势也要先落一个点，页面才不会空着
		ncSafe(ncSampleFlow)
		ncSafe(ncSampleHist)
		fp := time.NewTicker(10 * time.Second)
		hp := time.NewTicker(5 * time.Minute)
		defer fp.Stop()
		defer hp.Stop()
		for {
			select {
			case <-fp.C:
				ncSafe(ncSampleFlow)
			case <-hp.C:
				ncSafe(ncSampleHist)
			}
		}
	}()
}

/* ---------------- 本机出口归属地 ---------------- */

var (
	rlbMu   sync.Mutex
	rlbVal  *NCGeo
	rlbAt   time.Time
	rlbBusy bool
)

// remoteLocalBase 拿本机出口的省市，给页面右上角「中国·广东·广州市」用。
// 只查一次，缓存一小时；查不到就返回 nil，页面不显示这一段。
func remoteLocalBase() *NCGeo {
	rlbMu.Lock()
	// 失败也按一小时缓存（rlbAt 照样更新）：之前只缓存成功的结果，
	// 出口查不到时每次重建都要同步重查两遍（各 5 秒超时），网络页直接卡死在「正在采集」。
	if !rlbAt.IsZero() && time.Since(rlbAt) < time.Hour {
		v := rlbVal
		rlbMu.Unlock()
		if v == nil {
			return nil
		}
		c := *v
		return &c
	}
	if !rlbBusy {
		rlbBusy = true
		go func() {
			geo := ncQueryLocalBase()
			rlbMu.Lock()
			rlbVal, rlbAt, rlbBusy = geo, time.Now(), false
			rlbMu.Unlock()
		}()
	}
	v := rlbVal
	rlbMu.Unlock()
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func ncQueryLocalBase() *NCGeo {
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 4 * time.Second, Resolver: fastResolver}).DialContext,
			Proxy:       http.ProxyFromEnvironment,
		},
	}
	for _, u := range []string{"https://myip.ipip.net", "http://ip.3322.net"} {
		resp, err := client.Get(u)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 400))
		resp.Body.Close()
		s := strings.TrimSpace(string(body))
		i := strings.Index(s, "来自于：")
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+len("来自于："):])
		if len(f) == 0 {
			continue
		}
		g := &NCGeo{Country: f[0]}
		if len(f) > 1 {
			g.Region = f[1]
		}
		if len(f) > 2 {
			g.City = ncCityName(f[2])
		}
		return g
	}
	return nil
}

func ncCityName(s string) string {
	if s == "" || strings.HasSuffix(s, "市") || strings.HasSuffix(s, "区") || strings.HasSuffix(s, "县") {
		return s
	}
	return s + "市"
}

// ncSafe 采样出错不能把整个面板带崩（ss 的输出格式在个别系统上会有差异）
func ncSafe(fn func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("net sampler: %v", r)
		}
	}()
	fn()
}
