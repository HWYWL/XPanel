package main

// 服务进程：进程表（读写 / 上下行 / 端口 / 已运行）+ 需要关注 + 开机自启
// 三块，数据结构与前端一一对应。

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ---------------- 数据结构 ---------------- */

type SvcAlert struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

type SvcProc struct {
	PID       int        `json:"pid"`
	PPID      int        `json:"ppid"`
	Comm      string     `json:"comm"`
	Args      string     `json:"args"`
	User      string     `json:"user"`
	State     string     `json:"state"`
	StateText string     `json:"state_text"`
	CPU       float64    `json:"cpu"`
	CPUTime   string     `json:"cpu_time"`
	Threads   int        `json:"threads"`
	RSSMB     float64    `json:"rss_mb"`
	Mem       float64    `json:"mem"`
	Uptime    string     `json:"uptime"`
	UptimeSec int64      `json:"uptime_sec"`
	DiskRead  float64    `json:"disk_read"`
	DiskWrite float64    `json:"disk_write"`
	NetUp     float64    `json:"net_up"`
	NetDown   float64    `json:"net_down"`
	Ports     []int      `json:"ports"`
	PubPorts  []int      `json:"pub_ports"`
	App       string     `json:"app"`
	AppKind   string     `json:"app_kind"`
	Alerts    []SvcAlert `json:"alerts"`
}

type SvcAuto struct {
	Type      string `json:"type"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Enabled   bool   `json:"enabled"`
	State     string `json:"state"`
	Important bool   `json:"important"`
	Advice    string `json:"advice,omitempty"`
	What      string `json:"what"`
	Effect    string `json:"effect"`
}

/* ---------------- 静态小工具 ---------------- */

var svcHZ = func() float64 {
	out, err := runCmd("getconf", "CLK_TCK")
	if err == nil {
		if v, e := strconv.ParseFloat(strings.TrimSpace(out), 64); e == nil && v > 0 {
			return v
		}
	}
	return 100
}()

var svcUptimeAt float64

func svcUptime() float64 {
	if hostPlatGet().isMac() {
		return bsdUptime()
	}
	b, err := hostReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

func svcDur(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	d := sec / 86400
	h := (sec % 86400) / 3600
	m := (sec % 3600) / 60
	switch {
	case d > 0:
		return strconv.FormatInt(d, 10) + " 天 " + strconv.FormatInt(h, 10) + " 小时"
	case h > 0:
		return strconv.FormatInt(h, 10) + " 小时 " + strconv.FormatInt(m, 10) + " 分"
	default:
		if m < 1 {
			return "不到 1 分"
		}
		return strconv.FormatInt(m, 10) + " 分钟"
	}
}

func svcStateText(s string) string {
	switch s {
	case "R":
		return "运行中"
	case "S":
		return "休眠（等待事件）"
	case "D":
		return "不可中断（IO 等待）"
	case "T":
		return "已暂停"
	case "Z":
		return "僵尸进程"
	case "I":
		return "空闲内核线程"
	}
	return s
}

/* ---------------- 磁盘 IO 速率 ---------------- */

var (
	svcIOMu     sync.Mutex
	svcIOPrev   = map[int][2]uint64{}
	svcIORate   = map[int][2]float64{}
	svcIOPrevAt time.Time
)

// svcReadIO 走同一份进程快照：远端模式下逐进程读 /proc/<pid>/io 是几百次往返
func svcReadIO(pid int) (uint64, uint64) { return procIO(pid) }

func svcSampleIO() {
	cur := map[int][2]uint64{}
	for pid, raw := range procDump() {
		if r, w := parseIO(raw.IO); r > 0 || w > 0 {
			cur[pid] = [2]uint64{r, w}
		}
	}
	svcIOMu.Lock()
	defer svcIOMu.Unlock()
	dt := time.Since(svcIOPrevAt).Seconds()
	if dt < 0.5 {
		dt = 3
	}
	rates := map[int][2]float64{}
	for pid, v := range cur {
		if p, ok := svcIOPrev[pid]; ok && v[0] >= p[0] && v[1] >= p[1] {
			r := float64(v[0]-p[0]) / dt
			w := float64(v[1]-p[1]) / dt
			if r > 0 || w > 0 {
				rates[pid] = [2]float64{r, w}
			}
		}
	}
	svcIOPrev = cur
	svcIORate = rates
	svcIOPrevAt = time.Now()
}

func svcIORates(pid int) (r, w float64) {
	svcIOMu.Lock()
	defer svcIOMu.Unlock()
	if v, ok := svcIORate[pid]; ok {
		return v[0], v[1]
	}
	return 0, 0
}

/* ---------------- 端口（按 PID） ---------------- */

func svcPortsByPID() (map[int][]int, map[int][]int) {
	all := map[int][]int{}
	pub := map[int][]int{}
	out, err := ssRun("-tulnpH")
	if err != nil && out == "" {
		return all, pub
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		m := ncProcRe.FindStringSubmatch(line)
		if len(m) < 3 {
			continue
		}
		pid, _ := strconv.Atoi(m[2])
		host, port := ncSplitAddr(f[4])
		if pid <= 0 || port <= 0 {
			continue
		}
		all[pid] = svcAddPort(all[pid], port)
		if ncIsWildcard(host) {
			pub[pid] = svcAddPort(pub[pid], port)
		}
	}
	for k := range all {
		sort.Ints(all[k])
	}
	for k := range pub {
		sort.Ints(pub[k])
	}
	return all, pub
}

func svcAddPort(arr []int, p int) []int {
	for _, v := range arr {
		if v == p {
			return arr
		}
	}
	return append(arr, p)
}

/* ---------------- 归属应用 ---------------- */

func svcAppOf(args, comm string) (kind, app string) {
	low := strings.ToLower(args)
	switch {
	case strings.Contains(low, "/var/apps/"):
		if i := strings.Index(low, "/var/apps/"); i >= 0 {
			rest := args[i+len("/var/apps/"):]
			if j := strings.IndexAny(rest, "/ "); j > 0 {
				return "应用", rest[:j]
			}
		}
	case strings.Contains(low, "/@appcenter/"):
		if i := strings.Index(low, "/@appcenter/"); i >= 0 {
			rest := args[i+len("/@appcenter/"):]
			if j := strings.IndexAny(rest, "/ "); j > 0 {
				return "应用", rest[:j]
			}
		}
	}
	switch {
	case comm == "dockerd" || comm == "containerd" || comm == "containerd-shim" || strings.HasPrefix(comm, "docker"):
		return "容器", "Docker"
	case comm == "nginx" || comm == "sshd":
		return "服务", comm
	}
	return "", ""
}

/* ---------------- 进程列表 ---------------- */

func svcProcs() ([]SvcProc, int, float64, float64, int) {
	// 四块互不依赖：进程快照（远端一条 awk + ps，这里最贵）、监听端口、内存、开机时长
	// 同时取，后三块原本是串在快照后面的几次往返，现在全被最慢的那步盖住。
	var (
		wg    sync.WaitGroup
		rows  []ProcRow
		ports map[int][]int
		pub   map[int][]int
		mem   MemInfo
		up    float64
	)
	wg.Add(4)
	go func() { defer wg.Done(); rows = topProcs(0) }()
	go func() { defer wg.Done(); ports, pub = svcPortsByPID() }()
	go func() { defer wg.Done(); mem = readMemInfo() }()
	go func() { defer wg.Done(); up = svcUptime() }()
	wg.Wait()
	pubPorts := pub
	out := make([]SvcProc, 0, len(rows))
	attn := 0
	for _, p := range rows {
		sp := SvcProc{
			PID: p.PID, PPID: p.PPID, Comm: p.Comm, Args: p.Args, User: p.User,
			State: p.State, CPU: p.CPU, Threads: p.Threads,
			RSSMB: round1(float64(p.MemRSS) / 1048576),
			Mem:   p.MemPct, Ports: ports[p.PID], PubPorts: pubPorts[p.PID],
			Alerts: []SvcAlert{},
		}
		if sp.Ports == nil {
			sp.Ports = []int{}
		}
		if sp.PubPorts == nil {
			sp.PubPorts = []int{}
		}
		sp.StateText = svcStateText(p.State)
		if p.CPUTick > 0 {
			sp.CPUTime = svcDur(int64(float64(p.CPUTick) / svcHZ))
		}
		if up > 0 && p.Start > 0 {
			sec := int64(up - float64(p.Start)/svcHZ)
			if sec < 0 {
				sec = 0
			}
			sp.UptimeSec = sec
			sp.Uptime = svcDur(sec)
		} else {
			sp.Uptime = "—"
		}
		sp.DiskRead, sp.DiskWrite = svcIORates(p.PID)
		sp.NetUp, sp.NetDown = ncProcRates(p.PID)
		sp.AppKind, sp.App = svcAppOf(p.Args, p.Comm)

		if sp.CPU >= 80 {
			sp.Alerts = append(sp.Alerts, SvcAlert{"warn", "CPU 占用 " + strconv.FormatFloat(sp.CPU, 'f', 1, 64) + "%，长时间偏高会拖慢整机"})
		}
		if sp.Mem >= 40 {
			sp.Alerts = append(sp.Alerts, SvcAlert{"warn", "内存占到整机 " + strconv.FormatFloat(sp.Mem, 'f', 1, 64) + "%，注意是否在泄漏"})
		}
		if sp.State == "Z" {
			sp.Alerts = append(sp.Alerts, SvcAlert{"danger", "僵尸进程：已经结束但父进程没有回收，堆积会耗尽 PID"})
		}
		if sp.State == "D" {
			sp.Alerts = append(sp.Alerts, SvcAlert{"warn", "长时间不可中断（IO 等待），可能在等磁盘或网络"})
		}
		if sp.NetUp+sp.NetDown >= 5*1048576 {
			sp.Alerts = append(sp.Alerts, SvcAlert{"warn", "网络吞吐 " + fmtRate(sp.NetUp+sp.NetDown) + "，占用较高"})
		}
		if len(sp.Alerts) > 0 {
			attn++
		}
		out = append(out, sp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CPU != out[j].CPU {
			return out[i].CPU > out[j].CPU
		}
		return out[i].RSSMB > out[j].RSSMB
	})
	return out, len(rows), lastSample().CPU, mem.Percent, attn
}

/* ---------------- 开机自启 ---------------- */

var (
	svcAutoMu   sync.Mutex
	svcAutoList []SvcAuto
	svcAutoAt   time.Time
)

var svcImportant = []string{
	"ssh.service", "sshd.service", "ssh.socket", "networking.service", "systemd-networkd",
	"systemd-resolved", "systemd-journald", "docker.service", "containerd.service",
	"smbd.service", "nmbd.service", "nfs-server", "rpcbind", "dbus.service", "cron.service",
}

func svcIsImportant(name string) bool {
	n := strings.TrimSuffix(name, ".service")
	for _, k := range svcImportant {
		if strings.HasPrefix(n, strings.TrimSuffix(k, ".service")) {
			return true
		}
	}
	return false
}

func svcAutoListBuild() []SvcAuto {
	// OpenWrt 用 procd、macOS 用 launchd：没有 systemctl 就别去问它，
	// 否则这两个系统上「开机自启」永远是空列表
	if hostPlatGet().Init != "systemd" {
		// procd / launchd 的自启清单与 docker 容器的重启策略互不依赖，并发取
		var (
			wg  sync.WaitGroup
			out []SvcAuto
			dk  []SvcAuto
		)
		wg.Add(2)
		go func() { defer wg.Done(); out = svcAutoPlat() }()
		go func() { defer wg.Done(); dk = svcDockerAuto() }()
		wg.Wait()
		return append(out, dk...)
	}
	// systemd：服务状态、开机自启清单、docker 容器三条 systemctl / docker 命令互不依赖，
	// 一次并发跑完，不再排队等 3 个往返
	var (
		wg    sync.WaitGroup
		units []Unit
		out0  string
		err   error
		dk    []SvcAuto
	)
	wg.Add(3)
	go func() { defer wg.Done(); units = systemdUnits() }()
	go func() {
		defer wg.Done()
		out0, err = runCmd("systemctl", "list-unit-files", "--type=service", "--no-legend", "--no-pager")
	}()
	go func() { defer wg.Done(); dk = svcDockerAuto() }()
	wg.Wait()
	descs := map[string]string{}
	active := map[string]string{}
	for _, u := range units {
		descs[u.Name] = u.Desc
		active[u.Name] = u.Active
	}
	out := []SvcAuto{}
	if err == nil {
		for _, line := range strings.Split(out0, "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || !strings.HasSuffix(f[0], ".service") {
				continue
			}
			st := f[1]
			if st == "static" || st == "masked" || st == "alias" || st == "indirect" || st == "generated" || st == "transient" || st == "bad" {
				continue
			}
			name := f[0]
			kind := "sys"
			it := SvcAuto{
				Type: "systemd", Name: strings.TrimSuffix(name, ".service"), Kind: kind,
				Enabled: st == "enabled", Important: svcIsImportant(name),
				What: descs[name], State: active[name],
			}
			if it.What == "" {
				it.What = "系统服务"
			}
			if it.State == "failed" {
				it.Advice = "disable"
				it.Effect = "启动失败，建议查看日志后关掉"
			}
			out = append(out, it)
		}
	}
	out = append(out, dk...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Enabled != out[j].Enabled {
			return out[i].Enabled
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func svcDockerAuto() []SvcAuto {
	if !dockerAvailable() {
		return nil
	}
	sh := "docker ps -aq 2>/dev/null | xargs -r docker inspect --format '{{.Name}}|{{.HostConfig.RestartPolicy.Name}}|{{.State.Status}}|{{.Config.Image}}|{{if .State.Running}}{{.State.StartedAt}}{{end}}' 2>/dev/null"
	ctx, cancel := contextWithTimeout(20 * time.Second)
	defer cancel()
	b, err := hostCommandContext(ctx, "sh", "-c", sh).CombinedOutput()
	if err != nil && len(b) == 0 {
		return nil
	}
	var out []SvcAuto
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(line, "|")
		if len(f) < 3 {
			continue
		}
		name := strings.TrimPrefix(f[0], "/")
		policy := f[1]
		state := f[2]
		image := ""
		if len(f) > 3 {
			image = f[3]
		}
		out = append(out, SvcAuto{
			Type: "docker", Name: name, Kind: "docker",
			Enabled: policy == "always" || policy == "unless-stopped",
			State:   state,
			What:    image,
			Effect:  "重启策略 " + policy,
		})
	}
	return out
}

func svcAutoGet() []SvcAuto {
	svcAutoMu.Lock()
	defer svcAutoMu.Unlock()
	if time.Since(svcAutoAt) < 15*time.Second && svcAutoList != nil {
		return svcAutoList
	}
	svcAutoList = svcAutoListBuild()
	svcAutoAt = time.Now()
	return svcAutoList
}

func svcAutoInvalidate() {
	svcAutoMu.Lock()
	svcAutoAt = time.Time{}
	svcAutoMu.Unlock()
}

/* ---------------- 接口 ---------------- */

func apiServices(w http.ResponseWriter, r *http.Request) {
	tS := time.Now()
	procs, total, cpuPct, _, attn := svcProcs()
	timingLog("svc.procs", tS)
	tU := time.Now()
	units := systemdUnits()
	timingLog("svc.units", tU)
	mem := readMemInfo()
	tA := time.Now()
	auto := svcAutoGet()
	timingLog("svc.auto", tA)
	// OpenWrt/macOS 没有 systemd unit，KPI 不能拿 units 算，否则永远显示「0 个运行」
	unitTotal := len(units)
	running := 0
	for _, u := range units {
		if u.Active == "active" {
			running++
		}
	}
	if unitTotal == 0 && hostPlatGet().Init != "systemd" {
		for _, a := range auto {
			if a.Kind != "sys" {
				continue
			}
			unitTotal++
			if a.State == "running" || a.State == "active" {
				running++
			}
		}
	}
	// 页签：全部 / 系统服务 / 容器
	tabs := []map[string]any{
		{"k": "all", "t": "全部", "n": len(auto)},
		{"k": "sys", "t": "系统服务", "n": 0},
	}
	idx := map[string]int{"sys": 1}
	tabs = append(tabs, map[string]any{"k": "docker", "t": "容器", "n": 0})
	idx["docker"] = len(tabs) - 1
	for _, a := range auto {
		if i, ok := idx[a.Kind]; ok {
			tabs[i]["n"] = tabs[i]["n"].(int) + 1
		}
	}
	ok(w, map[string]any{
		"procs":      procs,
		"total":      total,
		"cpu":        cpuPct,
		"mem":        mem,
		"units":      unitTotal,
		"unit_kind":  hostPlatGet().Init, // systemd / procd / launchd：前端据此改措辞
		"running":    running,
		"failed":     failedServices(),
		"attention":  attn,
		"auto":       auto,
		"auto_tabs":  tabs,
		"updated_at": time.Now().Format("15:04:05"),
	})
}

type svcActReq struct {
	Action  string `json:"action"`
	PID     int    `json:"pid"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

func apiSvcAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		fail(w, errString("只支持 POST"))
		return
	}
	var req svcActReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, err)
		return
	}
	switch req.Action {
	case "kill":
		if req.PID <= 1 || (!srcIsRemote() && req.PID == os.Getpid()) {
			fail(w, errString("这个进程不允许结束"))
			return
		}
		if err := hostKill(req.PID, "TERM"); err != nil {
			fail(w, err)
			return
		}
		ok(w, map[string]any{"msg": "已发送结束信号"})
		return
	case "start", "stop", "restart":
		if req.Name == "" {
			fail(w, errString("缺少服务名"))
			return
		}
		if req.Action == "stop" && svcIsImportant(req.Name) {
			fail(w, errString("这是关键服务，停止后可能失联，不允许在此操作"))
			return
		}
		if err := svcDoAction(req.Action, req.Name); err != nil {
			fail(w, errString(err.Error()))
			return
		}
		svcAutoInvalidate()
		ok(w, map[string]any{"msg": "已" + map[string]string{"start": "启动", "stop": "停止", "restart": "重启"}[req.Action]})
		return
	case "toggle":
		if req.Name == "" {
			fail(w, errString("缺少名称"))
			return
		}
		if !req.Enabled && svcIsImportant(req.Name) {
			fail(w, errString("这是关键服务，关掉可能失联，不允许在此禁用"))
			return
		}
		if req.Type == "docker" {
			pol := "no"
			if req.Enabled {
				pol = "unless-stopped"
			}
			ctx, cancel := contextWithTimeout(20 * time.Second)
			defer cancel()
			out, err := hostCommandContext(ctx, "docker", "update", "--restart", pol, req.Name).CombinedOutput()
			if err != nil {
				fail(w, errString(strings.TrimSpace(string(out))+" "+err.Error()))
				return
			}
		} else if err := svcDoToggle(req.Name, req.Enabled); err != nil {
			fail(w, errString(err.Error()))
			return
		}
		svcAutoInvalidate()
		ok(w, map[string]any{"msg": "已保存"})
		return
	}
	fail(w, errString("未知操作"))
}

func round1(v float64) float64 {
	return float64(int64(v*10+0.5)) / 10
}

/* ---------------- 采样器 ---------------- */

func startSvcSampler() {
	go func() {
		ncSafe(svcSampleIO)
		t := time.NewTicker(3 * time.Second)
		defer t.Stop()
		for range t.C {
			ncSafe(svcSampleIO)
		}
	}()
}
