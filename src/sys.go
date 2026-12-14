package main

import (
	"bufio"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Sample struct {
	T    int64   `json:"t"`
	CPU  float64 `json:"cpu"`
	Mem  float64 `json:"mem"`
	Rx   float64 `json:"rx"`
	Tx   float64 `json:"tx"`
	Load float64 `json:"load"`
	Temp float64 `json:"temp"`
	// 大屏六张指标卡要的历史：连接数、外部连接数、体检分
	Conns  int `json:"conns"`
	Ext    int `json:"ext"`
	Health int `json:"health"`
}

var (
	histMu   sync.RWMutex
	hist     []Sample
	prevStat cpuStat
	prevNet  map[string]netCounters

	// 进程 CPU 占比不自己在请求里取样：借后台采样器的两帧差值算，
	// 这样 /api/overview 不用为了 220ms 的窗口把请求挂住。
	procRateMu   sync.RWMutex
	procRate     map[int]float64
	procRateAt   time.Time
	procSnapPrev map[int]uint64
	procSnapTot  uint64
)

type cpuStat struct{ total, idle uint64 }

type netCounters struct{ rx, tx uint64 }

func startSampler() {
	prevStat = readCPUStat()
	prevNet = readNetCounters()
	go func() {
		tick := time.NewTicker(2 * time.Second)
		for range tick.C {
			s := Sample{T: time.Now().Unix()}
			cur := readCPUStat()
			s.CPU = cpuPercent(prevStat, cur)
			prevStat = cur

			// 顺带把进程 jiffies 也采一帧，供 topProcs 算占比（不阻塞任何请求）
			snap := readProcJiffies()
			procRateMu.Lock()
			if procSnapPrev != nil && cur.total > procSnapTot {
				dtotal := float64(cur.total - procSnapTot)
				rates := make(map[int]float64, len(snap))
				for pid, j := range snap {
					if j0, okp := procSnapPrev[pid]; okp && j >= j0 {
						v := float64(j-j0) / dtotal * 100
						if v > 100 {
							v = 100
						}
						rates[pid] = round2(v)
					}
				}
				procRate = rates
				procRateAt = time.Now()
			}
			procSnapPrev = snap
			procSnapTot = cur.total
			procRateMu.Unlock()

			mi := readMemInfo()
			if mi.Total > 0 {
				s.Mem = round2(float64(mi.Used) / float64(mi.Total) * 100)
			}
			nets := readNetCounters()
			var rx, tx float64
			for name, c := range nets {
				if p, okp := prevNet[name]; okp {
					if c.rx >= p.rx {
						rx += float64(c.rx - p.rx)
					}
					if c.tx >= p.tx {
						tx += float64(c.tx - p.tx)
					}
				}
			}
			prevNet = nets
			s.Rx = rx / 2
			s.Tx = tx / 2
			s.Load = loadAvg1()
			s.Temp = maxTemp()
			s.Conns, s.Ext = tcpEstablished()
			checkMu.RLock()
			if lastCheck != nil {
				s.Health = lastCheck.Score
			}
			checkMu.RUnlock()
			histMu.Lock()
			hist = append(hist, s)
			if len(hist) > 90 {
				hist = hist[len(hist)-90:]
			}
			histMu.Unlock()
		}
	}()
}

func history() []Sample {
	histMu.RLock()
	defer histMu.RUnlock()
	out := make([]Sample, len(hist))
	copy(out, hist)
	return out
}

func lastSample() Sample {
	h := history()
	if len(h) == 0 {
		return Sample{}
	}
	return h[len(h)-1]
}

func readCPUStat() cpuStat {
	if hostPlatGet().isMac() {
		return bsdCPUStat() // macOS 没有 /proc/stat，读 kern.cp_time
	}
	b, err := hostReadFile("/proc/stat")
	if err != nil {
		return cpuStat{}
	}
	line := strings.SplitN(string(b), "\n", 2)[0]
	f := strings.Fields(line)
	var st cpuStat
	for i := 1; i < len(f) && i <= 8; i++ {
		v, _ := strconv.ParseUint(f[i], 10, 64)
		st.total += v
		if i == 4 || i == 5 {
			st.idle += v
		}
	}
	return st
}

func cpuPercent(a, b cpuStat) float64 {
	if b.total <= a.total {
		return 0
	}
	dt := float64(b.total - a.total)
	di := float64(b.idle - a.idle)
	return round2((dt - di) / dt * 100)
}

func readNetCounters() map[string]netCounters {
	out := map[string]netCounters{}
	f, err := hostOpen("/proc/net/dev")
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		fld := strings.Fields(parts[1])
		if len(fld) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fld[0], 10, 64)
		tx, _ := strconv.ParseUint(fld[8], 10, 64)
		out[name] = netCounters{rx: rx, tx: tx}
	}
	return out
}

type MemInfo struct {
	Total     uint64  `json:"total"`
	Used      uint64  `json:"used"`
	Free      uint64  `json:"free"`
	Available uint64  `json:"available"`
	Buffers   uint64  `json:"buffers"`
	Cached    uint64  `json:"cached"`
	SwapTotal uint64  `json:"swap_total"`
	SwapUsed  uint64  `json:"swap_used"`
	Percent   float64 `json:"percent"`
}

func readMemInfo() MemInfo {
	if hostPlatGet().isMac() {
		return bsdMemInfo()
	}
	var m MemInfo
	f, err := hostOpen("/proc/meminfo")
	if err != nil {
		return m
	}
	defer f.Close()
	vals := map[string]uint64{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fld := strings.Fields(sc.Text())
		if len(fld) < 2 {
			continue
		}
		k := strings.TrimSuffix(fld[0], ":")
		v, _ := strconv.ParseUint(fld[1], 10, 64)
		vals[k] = v * 1024
	}
	m.Total = vals["MemTotal"]
	m.Free = vals["MemFree"]
	m.Available = vals["MemAvailable"]
	m.Buffers = vals["Buffers"]
	m.Cached = vals["Cached"]
	m.SwapTotal = vals["SwapTotal"]
	m.SwapUsed = m.SwapTotal - vals["SwapFree"]
	if m.Total > 0 {
		m.Used = m.Total - m.Available
		if m.Used > m.Total {
			m.Used = m.Total
		}
		m.Percent = round2(float64(m.Used) / float64(m.Total) * 100)
	}
	return m
}

func loadAvg1() float64 {
	if hostPlatGet().isMac() {
		// vm.loadavg 是 "{ 1.23 1.00 0.90 }"
		if out, err := runCmd("sysctl", "-n", "vm.loadavg"); err == nil {
			f := strings.Fields(strings.Trim(out, "{} "))
			if len(f) > 0 {
				if v, e := strconv.ParseFloat(f[0], 64); e == nil {
					return round2(v)
				}
			}
		}
		return 0
	}
	b, err := hostReadFile("/proc/loadavg")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return round2(v)
}

func maxTemp() float64 {
	var max float64
	zones, _ := hostGlob("/sys/class/thermal/thermal_zone*/temp")
	for _, z := range zones {
		b, err := hostReadFile(z)
		if err != nil {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if err != nil {
			continue
		}
		v /= 1000
		if v > max && v < 150 {
			max = v
		}
	}
	return round2(max)
}

func uptimeText() string {
	b, err := hostReadFile("/proc/uptime")
	if err != nil {
		return "—"
	}
	f := strings.Fields(string(b))
	sec, _ := strconv.ParseFloat(f[0], 64)
	return durationText(time.Duration(sec) * time.Second)
}

func uptimeSeconds() int64 {
	b, err := hostReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	sec, _ := strconv.ParseFloat(f[0], 64)
	return int64(sec)
}

func durationText(d time.Duration) string {
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	var sb strings.Builder
	if days > 0 {
		sb.WriteString(strconv.Itoa(days) + " 天 ")
	}
	if days > 0 || hours > 0 {
		sb.WriteString(strconv.Itoa(hours) + " 小时 ")
	}
	sb.WriteString(strconv.Itoa(mins) + " 分")
	return sb.String()
}

func hostname() string { return srcHostname() }

func osPrettyName() string {
	b, err := hostReadFile("/etc/os-release")
	if err != nil {
		// 非 Linux 平台没有 /etc/os-release。面板在这两个系统上只当控制台，
		// 报个准确的系统名就够了，不要假装自己是 Linux。
		switch runtime.GOOS {
		case "windows":
			return "Windows"
		case "darwin":
			return "macOS"
		default:
			return runtime.GOOS
		}
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			return strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), "\"")
		}
	}
	return "Linux"
}

func kernelRelease() string {
	b, err := hostReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return "—"
	}
	return strings.TrimSpace(string(b))
}

func cpuModel() string {
	if hostPlatGet().isMac() {
		return bsdCPUModel()
	}
	b, err := hostReadFile("/proc/cpuinfo")
	if err != nil {
		return "—"
	}
	for _, line := range strings.Split(string(b), "\n") {
		k := strings.SplitN(line, ":", 2)
		if len(k) != 2 {
			continue
		}
		key := strings.TrimSpace(k[0])
		if key == "model name" || key == "Model" || key == "Hardware" {
			return strings.TrimSpace(k[1])
		}
	}
	if m := cpuModelFromParts(); m != "" {
		return m
	}
	return "—"
}

func cpuCores() int {
	if hostPlatGet().isMac() {
		return bsdCores()
	}
	b, err := hostReadFile("/proc/cpuinfo")
	if err != nil {
		return 0
	}
	n := 0
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "processor") {
			n++
		}
	}
	if n == 0 {
		return 1
	}
	return n
}

type ProcRow struct {
	PID     int     `json:"pid"`
	PPID    int     `json:"ppid"`
	Comm    string  `json:"comm"`
	Args    string  `json:"args"`
	CPU     float64 `json:"cpu"`
	MemPct  float64 `json:"mem_pct"`
	MemRSS  uint64  `json:"mem_rss"`
	State   string  `json:"state"`
	User    string  `json:"user"`
	App     string  `json:"app"`
	AppKind string  `json:"app_kind"`
	Threads int     `json:"threads"`
	CPUTick uint64  `json:"cpu_tick"`
	Start   uint64  `json:"start_tick"`
}

// procRates 取后台采样器算好的进程 CPU 占比（两帧 /proc 差值），缓存新鲜才用
func procRates() (map[int]float64, bool) {
	procRateMu.RLock()
	defer procRateMu.RUnlock()
	if procRate == nil || time.Since(procRateAt) > 12*time.Second {
		return nil, false
	}
	return procRate, true
}

// topProcs 算进程 CPU 占比（近似 top 口径）：正常情况下直接用采样器那一帧，
// 采样器还没跑起来时才退化成自己取一个短窗口。
func topProcs(limit int) []ProcRow {
	if hostPlatGet().isMac() {
		return bsdProcs(limit) // ps 一把梭，Mac 上没有 /proc 可读
	}
	rates, okRate := procRates()
	if !okRate {
		total1 := readCPUStat().total
		snap1 := readProcJiffies()
		time.Sleep(120 * time.Millisecond)
		total2 := readCPUStat().total
		snap2 := readProcJiffies()
		dtotal := float64(total2 - total1)
		rates = make(map[int]float64, len(snap1))
		if dtotal > 0 {
			for pid, j1 := range snap1 {
				if j2, ok2 := snap2[pid]; ok2 && j2 >= j1 {
					v := float64(j2-j1) / dtotal * 100
					if v > 100 {
						v = 100
					}
					rates[pid] = round2(v)
				}
			}
		}
	}
	mem := readMemInfo()
	rows := make([]ProcRow, 0, 64)
	for pid, r := range procDump() {
		p := ProcRow{
			PID: pid, Comm: r.Name, State: r.State, Args: r.Args, User: r.User,
			PPID: r.PPID, CPUTick: r.CPUTick, Threads: r.Threads, Start: r.Start,
			MemRSS: r.RSSKB * 1024,
		}
		if v, okp := rates[pid]; okp {
			p.CPU = v
		}
		if mem.Total > 0 {
			p.MemPct = round2(float64(p.MemRSS) / float64(mem.Total) * 100)
		}
		if len(p.Args) > 300 {
			p.Args = p.Args[:300] + "…"
		}
		if p.State == "Z" {
			continue
		}
		rows = append(rows, p)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CPU != rows[j].CPU {
			return rows[i].CPU > rows[j].CPU
		}
		return rows[i].MemRSS > rows[j].MemRSS
	})
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// readProcJiffies 读所有进程的 CPU 累计时间。
// 本机是几百次读文件，远端若是逐个文件走 SFTP，光采样就要好几秒，
// 所以远端合并成一条命令（cat /proc/[0-9]*/stat），一次取回。
func readProcJiffies() map[int]uint64 {
	return parseProcJiffies(procStatDump())
}

// procStatDump 一堆 /proc/<pid>/stat 的拼接，每行一条
func procStatDump() string {
	if !srcIsRemote() {
		return readLocalProcJiffies()
	}
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	out, _, err := srcExec(ctx, remotePathPrefix+`cat /proc/[0-9]*/stat 2>/dev/null`)
	if err != nil && out == "" {
		return ""
	}
	return out
}

func parseProcJiffies(dump string) map[int]uint64 {
	out := map[int]uint64{}
	for _, s := range strings.Split(dump, "\n") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		sp := strings.IndexByte(s, ' ')
		if sp <= 0 {
			continue
		}
		pid, err := strconv.Atoi(s[:sp])
		if err != nil {
			continue
		}
		i := strings.LastIndex(s, ")")
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) < 13 {
			continue
		}
		utime, _ := strconv.ParseUint(f[11], 10, 64)
		stime, _ := strconv.ParseUint(f[12], 10, 64)
		out[pid] = utime + stime
	}
	return out
}

var userCache = map[string]string{}
var userMu sync.Mutex

func userName(uid string) string {
	userMu.Lock()
	defer userMu.Unlock()
	if v, okp := userCache[uid]; okp {
		return v
	}
	b, err := hostReadFile("/etc/passwd")
	name := uid
	if err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Split(line, ":")
			if len(f) > 2 && f[2] == uid {
				name = f[0]
				break
			}
		}
	}
	userCache[uid] = name
	return name
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// ---------------- overview ----------------

type OverviewResp struct {
	Host     HostInfo       `json:"host"`
	CPU      CPULive        `json:"cpu"`
	Mem      MemInfo        `json:"mem"`
	Load     []float64      `json:"load"`
	Temp     float64        `json:"temp"`
	Net      NetLive        `json:"net"`
	Disks    []DiskUsage    `json:"disks"`
	Procs    []ProcRow      `json:"procs"`
	Docker   DockerSummary  `json:"docker"`
	Notify   int            `json:"notify_unread"`
	History  []Sample       `json:"history"`
	Checks   CheckupSummary `json:"checkup"`
	PublicIP string         `json:"public_ip"`
	Conns    []Conn         `json:"conns"`
	Ports    []Port         `json:"ports"`
	Uptime   string         `json:"uptime_text"`
	TimeUnix int64          `json:"time"`
}

type HostInfo struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Kernel   string `json:"kernel"`
	Arch     string `json:"arch"`
	Uptime   string `json:"uptime"`
	Board    string `json:"board"`
}

type CPULive struct {
	Model   string  `json:"model"`
	Cores   int     `json:"cores"`
	Percent float64 `json:"percent"`
	FreqMHz float64 `json:"freq"`
}

type NetLive struct {
	Rx     float64   `json:"rx"`
	Tx     float64   `json:"tx"`
	Ifaces []Iface   `json:"ifaces"`
	Total  NetTotal  `json:"total"`
	Extras []KVExtra `json:"extras"`
}

type NetTotal struct {
	Rx uint64 `json:"rx"`
	Tx uint64 `json:"tx"`
}

type KVExtra struct {
	Label string `json:"label"`
	Value string `json:"value"`
	State string `json:"state"`
}

// 首页总览一次组装要读 /proc、跑 ss、翻证书与转发配置，几百毫秒量级；
// 前端每几秒刷一次，所以在服务端留一份「先给旧的、后台重建」的缓存。
var (
	ovMu   sync.Mutex
	ovVal  *OverviewResp
	ovAt   time.Time
	ovBusy bool
)

var ovTTL = 4 * time.Second

func apiOverview(w http.ResponseWriter, r *http.Request) {
	ok(w, overviewGet())
}

func overviewGet() OverviewResp {
	ovMu.Lock()
	if ovVal != nil && time.Since(ovAt) < ovTTL {
		v := *ovVal
		ovMu.Unlock()
		return v
	}
	if ovVal != nil {
		v := *ovVal
		if !ovBusy {
			ovBusy = true
			go func() {
				resp := buildOverview()
				ovMu.Lock()
				ovVal, ovAt, ovBusy = &resp, time.Now(), false
				ovMu.Unlock()
			}()
		}
		ovMu.Unlock()
		return v
	}
	ovMu.Unlock()
	resp := buildOverview()
	ovMu.Lock()
	ovVal, ovAt = &resp, time.Now()
	ovMu.Unlock()
	return resp
}

// warmOverview 启动后先把总览组装一遍，用户点开首页时不用等冷启动
func warmOverview() {
	time.Sleep(2500 * time.Millisecond)
	resp := buildOverview()
	ovMu.Lock()
	if ovVal == nil {
		ovVal, ovAt = &resp, time.Now()
	}
	ovMu.Unlock()
}

// 总览里三块采集是几百毫秒量级（ss 两次 + 扫 /proc），
// 用短 TTL 摊到多次重建上；其它页面各自取实时数据，不受影响。
var (
	// TTL 要比总览缓存的 4 秒长，否则每次重建都刚好过期、等于没缓存
	ovPorts = &ttlSlice[Port]{ttl: 15 * time.Second, fn: listeningPorts}
	ovConns = &ttlSlice[Conn]{ttl: 15 * time.Second, fn: establishedConns}
	ovProcs = &ttlSlice[ProcRow]{ttl: 8 * time.Second, fn: func() []ProcRow { return topProcs(10) }}
)

func buildOverview() OverviewResp {
	t0 := time.Now()
	// 远端模式：先把这一屏要用的小文件一次读回来，省掉十几次往返（内网几毫秒，
	// 走穿透一跳 50-200ms，十几跳就是一秒以上）
	hostPrefetch(
		"/proc/stat", "/proc/meminfo", "/proc/loadavg", "/proc/uptime",
		"/proc/cpuinfo", "/proc/net/dev",
		"/proc/sys/kernel/hostname", "/proc/sys/kernel/osrelease", "/proc/version",
		"/etc/os-release",
	)
	cur := readCPUStat()
	tM := time.Now()
	cpu := CPULive{Model: cpuModel(), Cores: cpuCores(), Percent: lastSample().CPU, FreqMHz: cpuFreq()}
	timingLog("ov.basic.model", tM)
	_ = cur
	tMem := time.Now()
	mem := readMemInfo()
	timingLog("ov.basic.mem", tMem)
	tIf := time.Now()
	ifs := interfaces()
	timingLog("ov.basic.net", tIf)
	var trx, ttx uint64
	for _, i := range ifs {
		trx += i.RxBytes
		ttx += i.TxBytes
	}
	ls := loadAvgSlice()
	timingLog("ov.basic", t0)

	// 剩下的几块彼此独立，串起来是 4 秒 + 14 秒 + 12 秒 + 1 秒；并发跑就只等最慢的那块。
	// ports 与 conns 都会扫 /proc/*/fd，socketProcMap 内部有 12 秒缓存，实际只扫一次。
	var (
		wg    sync.WaitGroup
		dk    DockerSummary
		ports []Port
		conns []Conn
		procs []ProcRow
		chk   CheckupSummary
		pip   string
		his   []Sample
		temp  float64
		disks []DiskUsage
	)
	tD := time.Now()
	wg.Add(1)
	go func() { defer wg.Done(); dk = dockerSummary(); timingLog("ov.docker", tD) }()
	tPo := time.Now()
	wg.Add(1)
	go func() { defer wg.Done(); ports = ovPorts.get(); timingLog("ov.ports", tPo) }()
	tCo := time.Now()
	wg.Add(1)
	go func() { defer wg.Done(); conns = ovConns.get(); timingLog("ov.conns", tCo) }()
	tPr := time.Now()
	wg.Add(1)
	go func() { defer wg.Done(); procs = ovProcs.get(); timingLog("ov.procs", tPr) }()
	wg.Add(1)
	go func() { defer wg.Done(); chk = checkupSummary() }()
	wg.Add(1)
	go func() { defer wg.Done(); pip = pubIPCached() }()
	wg.Add(1)
	go func() { defer wg.Done(); his = history() }()
	wg.Add(1)
	go func() { defer wg.Done(); temp = maxTemp() }()
	wg.Add(1)
	go func() { defer wg.Done(); disks = diskUsages() }()
	wg.Wait()
	timingLog("ov.rest", t0)

	resp := OverviewResp{
		Host: HostInfo{
			Hostname: hostname(),
			OS:       osPrettyName(),
			Kernel:   kernelRelease(),
			Arch:     archName(),
			Uptime:   uptimeText(),
			Board:    boardName(),
		},
		CPU:      cpu,
		Mem:      mem,
		Load:     ls,
		Temp:     temp,
		Net:      NetLive{Rx: lastSample().Rx, Tx: lastSample().Tx, Ifaces: ifs, Total: NetTotal{Rx: trx, Tx: ttx}},
		Disks:    disks,
		Procs:    firstProcs(procs, 6),
		Docker:   dk,
		Notify:   unreadCount(),
		History:  his,
		Checks:   chk,
		PublicIP: pip,
		Ports:    ports,
		Conns:    firstConns(conns, 6),
		Uptime:   uptimeText(),
		TimeUnix: time.Now().Unix(),
	}
	timingLog("ov.assemble", t0)
	return resp
}

func loadAvgSlice() []float64 {
	if hostPlatGet().isMac() {
		// macOS 的 vm.loadavg 是 "{ 1.23 1.00 0.90 }"，三个值一次拿全
		if out, err := runCmd("sysctl", "-n", "vm.loadavg"); err == nil {
			f := strings.Fields(strings.Trim(out, "{} "))
			res := make([]float64, 0, 3)
			for i := 0; i < 3 && i < len(f); i++ {
				v, _ := strconv.ParseFloat(f[i], 64)
				res = append(res, round2(v))
			}
			if len(res) == 3 {
				return res
			}
		}
		return []float64{0, 0, 0}
	}
	b, err := hostReadFile("/proc/loadavg")
	if err != nil {
		return []float64{0, 0, 0}
	}
	f := strings.Fields(string(b))
	out := make([]float64, 0, 3)
	for i := 0; i < 3 && i < len(f); i++ {
		v, _ := strconv.ParseFloat(f[i], 64)
		out = append(out, v)
	}
	return out
}

func cpuFreq() float64 {
	paths, _ := hostGlob("/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq")
	hostPrefetch(paths...) // 8 核就是 8 跳，合成一条
	var max float64
	for _, p := range paths {
		b, err := hostReadFile(p)
		if err != nil {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if err == nil && v/1000 > max {
			max = v / 1000
		}
	}
	return round2(max)
}

func archName() string {
	if srcIsRemote() {
		return srcArch()
	}
	switch runtime.GOARCH {
	case "arm64":
		return "aarch64"
	case "amd64":
		return "x86_64"
	case "arm":
		return "arm"
	}
	return runtime.GOARCH
}

var armParts = map[string]string{
	"0xd03": "Cortex-A53", "0xd04": "Cortex-A35", "0xd05": "Cortex-A55",
	"0xd07": "Cortex-A57", "0xd08": "Cortex-A72", "0xd09": "Cortex-A73",
	"0xd0a": "Cortex-A75", "0xd0b": "Cortex-A76", "0xd0c": "Neoverse-N1",
	"0xd0d": "Cortex-A77", "0xd40": "Neoverse-V1", "0xd41": "Cortex-A78",
	"0xd44": "Cortex-X1", "0xd46": "Cortex-A510", "0xd47": "Cortex-A710",
	"0xd48": "Cortex-X2",
}

func cpuModelFromParts() string {
	b, err := hostReadFile("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	part := ""
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.SplitN(line, ":", 2)
		if len(f) != 2 {
			continue
		}
		if strings.TrimSpace(f[0]) == "CPU part" {
			part = strings.ToLower(strings.TrimSpace(f[1]))
			break
		}
	}
	if name, ok := armParts[part]; ok {
		return "ARM " + name
	}
	return ""
}

func boardName() string {
	for _, p := range []string{"/sys/firmware/devicetree/base/model", "/sys/class/dmi/id/product_name"} {
		b, err := hostReadFile(p)
		if err == nil {
			s := strings.Trim(string(b), "\x00\n ")
			if s != "" {
				return s
			}
		}
	}
	return "—"
}

// pubIPCached 立刻返回已知的公网 IP，过期时在后台刷新。
// 公网查询要串 3 个外网地址、最坏 7 秒以上，绝不能卡在接口里——
// 否则首次打开首页会白屏 10 秒以上。
func pubIPCached() string {
	publicIPMu.Lock()
	v := publicIPVal
	fresh := time.Since(publicIPT) < 10*time.Minute
	if !fresh && !publicIPBusy {
		publicIPBusy = true
		go func() {
			publicIP()
			publicIPMu.Lock()
			publicIPBusy = false
			publicIPMu.Unlock()
		}()
	}
	publicIPMu.Unlock()
	return v
}

func firstProcs(l []ProcRow, n int) []ProcRow {
	if n > 0 && len(l) > n {
		return l[:n]
	}
	return l
}

func firstConns(l []Conn, n int) []Conn {
	if len(l) > n {
		return l[:n]
	}
	return l
}
