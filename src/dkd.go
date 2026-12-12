package main

// Docker 管理页（七页签：概览 / 容器 / Compose / 镜像 / 网络 / 操作记录 / 设置）
// 数据全部来自 docker CLI 与 /etc/docker/daemon.json；本文件只做读 + 启停类写操作，
// 不改容器配置、不重启 dockerd（除了镜像加速源同步，那一步会单独提示）。

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------------- 体积解析 ----------------

// dkBytes 把 docker 的体积文本转成字节：1.63GB / 895.7MB (54%) / 176.8kB / 169.8MiB
func dkBytes(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if i := strings.IndexAny(s, " ("); i > 0 {
		s = s[:i]
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	if i == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0
	}
	u := strings.ToLower(strings.TrimSpace(s[i:]))
	mult := map[string]float64{
		"b": 1, "kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
		"kib": 1024, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40, "pib": 1 << 50,
	}
	m, has := mult[u]
	if !has {
		m = 1
	}
	return int64(v * m)
}

// dkAgo 把 "41 hours ago" / "9 months ago" 译成中文
func dkAgo(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "Less than a second ago", "刚刚")
	s = strings.ReplaceAll(s, "About a minute ago", "约 1 分钟前")
	rep := [][2]string{
		{" seconds ago", " 秒前"}, {" second ago", " 秒前"},
		{" minutes ago", " 分钟前"}, {" minute ago", " 分钟前"},
		{" hours ago", " 小时前"}, {" hour ago", " 小时前"},
		{" days ago", " 天前"}, {" day ago", " 天前"},
		{" weeks ago", " 周前"}, {" week ago", " 周前"},
		{" months ago", " 个月前"}, {" month ago", " 个月前"},
		{" years ago", " 年前"}, {" year ago", " 年前"},
		{"About an hour ago", "约 1 小时前"},
	}
	for _, r := range rep {
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	return s
}

func dkExec(args ...string) (string, error) {
	ctx, cancel := contextWithTimeout(30 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, "docker", args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func dkJSONLines(out string) []map[string]string {
	var rows []map[string]string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			rows = append(rows, m)
		}
	}
	return rows
}

// ---------------- 引擎信息 / 磁盘占用 ----------------

func dkInfoRaw() map[string]any {
	// docker info 里没有 APIVersion 字段，版本号单独从 docker version 拿
	verOut, err := dkExec("version", "--format", "{{.Server.Version}}|{{.Server.APIVersion}}")
	if err != nil {
		return nil
	}
	vf := strings.Split(verOut, "|")
	out, err := dkExec("info", "--format",
		"{{.OperatingSystem}}|{{.KernelVersion}}|{{.Driver}}|{{.DockerRootDir}}|{{.NCPU}}|{{.MemTotal}}|{{.Containers}}|{{.ContainersRunning}}|{{.ContainersPaused}}|{{.ContainersStopped}}|{{.Images}}|{{.LoggingDriver}}")
	if err != nil {
		return nil
	}
	f := strings.Split(out, "|")
	get := func(i int) string {
		if i < len(f) {
			return strings.TrimSpace(f[i])
		}
		return ""
	}
	pick := func(i int) string {
		if i < len(vf) {
			return strings.TrimSpace(vf[i])
		}
		return ""
	}
	return map[string]any{
		"version":    pick(0),
		"api":        pick(1),
		"os":         get(0),
		"kernel":     get(1),
		"driver":     get(2),
		"root_dir":   get(3),
		"cpu":        atoiSafe(get(4)),
		"mem_total":  int64(atoiSafe(get(5))),
		"containers": atoiSafe(get(6)),
		"running":    atoiSafe(get(7)),
		"paused":     atoiSafe(get(8)),
		"stopped":    atoiSafe(get(9)),
		"images":     atoiSafe(get(10)),
		"log_driver": get(11),
	}
}

func dkDfRaw() map[string]map[string]any {
	res := map[string]map[string]any{}
	out, err := dkExec("system", "df", "--format", "{{json .}}")
	if err != nil {
		return res
	}
	for _, m := range dkJSONLines(out) {
		key := strings.ToLower(strings.TrimSpace(m["Type"]))
		res[key] = map[string]any{
			"size":      dkBytes(m["Size"]),
			"size_text": strings.TrimSpace(strings.Split(m["Size"], " (")[0]),
			"reclaim":   dkBytes(m["Reclaimable"]),
			"reclaim_t": strings.TrimSpace(strings.Split(m["Reclaimable"], " (")[0]),
			"total":     atoiSafe(m["TotalCount"]),
			"active":    atoiSafe(m["Active"]),
		}
	}
	return res
}

func dkComposeVersion() string {
	out, err := dkExec("compose", "version", "--short")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// ---------------- 容器实时读数（后台采样，避免每次请求都等 docker stats） ----------------

type dkStatRow struct {
	CPU    float64 `json:"cpu"`
	Mem    int64   `json:"mem"`
	MemPct float64 `json:"mem_pct"`
	Limit  int64   `json:"limit"`
	RxBps  float64 `json:"rx_bps"`
	TxBps  float64 `json:"tx_bps"`
	BlkR   float64 `json:"blk_r"`
	BlkW   float64 `json:"blk_w"`
}

type dkRaw struct {
	rx, tx, br, bw int64
	at             time.Time
}

var (
	dkStatMu sync.Mutex
	dkStatV  = map[string]dkStatRow{}
	dkRawV   = map[string]dkRaw{}
	dkStatAt time.Time
)

// splitPair 解析 "9.3kB / 9.9kB" → 两个字节数
func splitPair(s string) (int64, int64) {
	parts := strings.Split(s, " / ")
	if len(parts) != 2 {
		return 0, 0
	}
	return dkBytes(parts[0]), dkBytes(parts[1])
}

func dkSampleStats() {
	if !dockerAvailable() {
		return
	}
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, "docker", "stats", "--no-stream", "--format",
		"{{.ID}}|{{.CPUPerc}}|{{.MemUsage}}|{{.MemPerc}}|{{.NetIO}}|{{.BlockIO}}").Output()
	if err != nil {
		return
	}
	now := time.Now()
	next := map[string]dkRaw{}
	res := map[string]dkStatRow{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 6 {
			continue
		}
		id := strings.TrimSpace(f[0])
		if len(id) > 12 {
			id = id[:12]
		}
		cpu, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[1]), "%"), 64)
		memUsed, memLimit := splitPair(f[2])
		memPct, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[3]), "%"), 64)
		rx, tx := splitPair(f[4])
		br, bw := splitPair(f[5])
		row := dkStatRow{CPU: cpu, Mem: memUsed, MemPct: memPct, Limit: memLimit}
		dkStatMu.Lock()
		if old, okp := dkRawV[id]; okp {
			dt := now.Sub(old.at).Seconds()
			if dt > 0.5 {
				row.RxBps = float64(rx-old.rx) / dt
				row.TxBps = float64(tx-old.tx) / dt
				row.BlkR = float64(br-old.br) / dt
				row.BlkW = float64(bw-old.bw) / dt
				if row.RxBps < 0 {
					row.RxBps = 0
				}
				if row.TxBps < 0 {
					row.TxBps = 0
				}
				if row.BlkR < 0 {
					row.BlkR = 0
				}
				if row.BlkW < 0 {
					row.BlkW = 0
				}
			}
		}
		dkStatMu.Unlock()
		res[id] = row
		next[id] = dkRaw{rx: rx, tx: tx, br: br, bw: bw, at: now}
	}
	dkStatMu.Lock()
	dkStatV, dkRawV, dkStatAt = res, next, now
	dkStatMu.Unlock()
}

func dkStatsOf(id string) dkStatRow {
	dkStatMu.Lock()
	defer dkStatMu.Unlock()
	if v, okp := dkStatV[id]; okp {
		return v
	}
	return dkStatRow{}
}

// dkNetSample 用 /proc/<pid>/net/dev 统计每个容器的收发字节：
// docker stats 的 NetIO 只保留两位小数（GB 级精度 10MB），8 秒内的流量差不出来。
type dkNetRaw struct {
	rx, tx int64
	at     time.Time
}

var (
	dkNetMu   sync.Mutex
	dkNetPrev = map[string]dkNetRaw{}
	dkNetBps  = map[string][2]float64{}
)

func dkNetSample() {
	out, err := dkExec("ps", "-q")
	if err != nil || strings.TrimSpace(out) == "" {
		return
	}
	ids := strings.Fields(out)
	inspect, err := dkExec(append([]string{"inspect", "-f", "{{.Id}}|{{.State.Pid}}"}, ids...)...)
	if err != nil {
		return
	}
	now := time.Now()
	next := map[string]dkNetRaw{}
	bps := map[string][2]float64{}
	for _, line := range strings.Split(inspect, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 2 {
			continue
		}
		id := short(f[0])
		pid := atoiSafe(f[1])
		if pid <= 0 {
			continue
		}
		b, err := hostReadFile(fmt.Sprintf("/proc/%d/net/dev", pid))
		if err != nil {
			continue
		}
		var rx, tx int64
		for _, l := range strings.Split(string(b), "\n") {
			i := strings.Index(l, ":")
			if i < 0 {
				continue
			}
			name := strings.TrimSpace(l[:i])
			if name == "lo" || name == "Inter-" || name == "face" || name == "" {
				continue
			}
			cols := strings.Fields(l[i+1:])
			if len(cols) < 9 {
				continue
			}
			rx += int64(atoiSafe64(cols[0]))
			tx += int64(atoiSafe64(cols[8]))
		}
		dkNetMu.Lock()
		if old, okp := dkNetPrev[id]; okp {
			dt := now.Sub(old.at).Seconds()
			if dt > 0.5 {
				v := [2]float64{float64(rx-old.rx) / dt, float64(tx-old.tx) / dt}
				if v[0] < 0 {
					v[0] = 0
				}
				if v[1] < 0 {
					v[1] = 0
				}
				bps[id] = v
			}
		}
		dkNetMu.Unlock()
		next[id] = dkNetRaw{rx: rx, tx: tx, at: now}
	}
	dkNetMu.Lock()
	dkNetPrev = next
	for k, v := range bps {
		dkNetBps[k] = v
	}
	// 已经不在运行的容器清掉，避免累加内存
	for k := range dkNetBps {
		if _, okp := next[k]; !okp {
			delete(dkNetBps, k)
		}
	}
	dkNetMu.Unlock()
}

func dkNetOf(id string) (float64, float64) {
	dkNetMu.Lock()
	defer dkNetMu.Unlock()
	if v, okp := dkNetBps[id]; okp {
		return v[0], v[1]
	}
	return 0, 0
}

func atoiSafe64(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}

func startDkSampler() {
	go func() {
		time.Sleep(3 * time.Second)
		dkSampleStats()
		dkNetSample()
		// 预热，首页/概览第一次打开不用等 5 秒
		go func() {
			dkContainers()
			dkImages()
			dkInfo()
			dkDf()
			dkProjects()
		}()
		t := time.NewTicker(8 * time.Second)
		defer t.Stop()
		for range t.C {
			dkSampleStats()
			dkNetSample()
		}
	}()
}

// ---------------- 设置（自动更新 / 加速源） ----------------

type DkMirror struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
	On   bool   `json:"on"`
}

type DkMirrorTest struct {
	MS  int    `json:"ms"`
	At  string `json:"at"`
	Err string `json:"err"`
}

type DkSet struct {
	AutoUpdate bool                    `json:"auto_update"`
	AutoHour   int                     `json:"auto_hour"`
	AutoCtrs   []string                `json:"auto_ctrs"`
	Mirrors    []DkMirror              `json:"mirrors"`
	Tests      map[string]DkMirrorTest `json:"tests"`
}

var (
	dkSetMu sync.Mutex
	dkSetV  DkSet
)

func dkSetDefault() DkSet {
	return DkSet{
		AutoHour: 4,
		Mirrors: []DkMirror{
			{ID: "1ms", Name: "毫秒镜像", URL: "https://docker.1ms.run", On: true},
			{ID: "rat", Name: "Rat.dev", URL: "https://hub.rat.dev", On: true},
			{ID: "proxy", Name: "DockerProxy", URL: "https://dockerproxy.cool", On: true},
			{ID: "dao", Name: "DaoCloud 镜像站", URL: "https://docker.m.daocloud.io", On: true},
		},
		Tests: map[string]DkMirrorTest{},
	}
}

func loadDkSet() {
	s := dkSetDefault()
	firstRun := true
	if b, err := hostReadFile(dataPath("dk-settings.json")); err == nil {
		var v DkSet
		if json.Unmarshal(b, &v) == nil {
			firstRun = false
			if len(v.Mirrors) == 0 {
				v.Mirrors = s.Mirrors
			}
			if v.Tests == nil {
				v.Tests = map[string]DkMirrorTest{}
			}
			if v.AutoHour < 0 || v.AutoHour > 23 {
				v.AutoHour = 4
			}
			if v.AutoCtrs == nil {
				v.AutoCtrs = []string{}
			}
			s = v
		}
	}
	// 首次运行：把 daemon.json 里已有的加速源并进来，避免和我们默认列表重复
	if firstRun {
		for _, u := range dkDaemonMirrors() {
			found := false
			for _, m := range s.Mirrors {
				if m.URL == u {
					found = true
					break
				}
			}
			if !found {
				s.Mirrors = append(s.Mirrors, DkMirror{ID: dkMirrorID(u), Name: dkMirrorName(u), URL: u, On: true})
			}
		}
	}
	dkSetMu.Lock()
	dkSetV = s
	dkSetMu.Unlock()
}

func saveDkSet() {
	dkSetMu.Lock()
	b, _ := json.MarshalIndent(dkSetV, "", "  ")
	dkSetMu.Unlock()
	_ = hostWriteFile(dataPath("dk-settings.json"), b, 0o644)
}

func getDkSet() DkSet {
	dkSetMu.Lock()
	defer dkSetMu.Unlock()
	return dkSetV
}

func dkMirrorID(u string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	s = strings.TrimSuffix(s, "/")
	s = strings.ReplaceAll(s, ".", "-")
	return s
}

func dkMirrorName(u string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	return strings.TrimSuffix(s, "/")
}

func dkDaemonPath() string {
	if p := os.Getenv("DK_DAEMON_JSON"); p != "" {
		return p
	}
	return "/etc/docker/daemon.json"
}

func dkDaemonMirrors() []string {
	b, err := hostReadFile(dkDaemonPath())
	if err != nil {
		return nil
	}
	var m struct {
		Mirrors []string `json:"registry-mirrors"`
	}
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m.Mirrors
}

// ---------------- 操作记录 ----------------

type DkOp struct {
	TS     int64  `json:"ts"`
	Kind   string `json:"kind"`   // container / image / project / settings
	Action string `json:"action"` // start / stop / pull / ...
	Target string `json:"target"`
	Text   string `json:"text"`
	State  string `json:"state"` // done / running / failed
}

var (
	dkOpMu sync.Mutex
	dkOps  []DkOp
)

func loadDkOps() {
	b, err := hostReadFile(dataPath("dk-ops.json"))
	if err != nil {
		return
	}
	var v []DkOp
	if json.Unmarshal(b, &v) == nil {
		dkOpMu.Lock()
		dkOps = v
		dkOpMu.Unlock()
	}
}

func saveDkOps() {
	dkOpMu.Lock()
	b, _ := json.MarshalIndent(dkOps, "", "  ")
	dkOpMu.Unlock()
	_ = hostWriteFile(dataPath("dk-ops.json"), b, 0o644)
}

func dkFirstLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l != "" {
			if len([]rune(l)) > 120 {
				return string([]rune(l)[:120]) + "…"
			}
			return l
		}
	}
	return ""
}

func addDkOp(kind, action, target, text, state string) {
	dkOpMu.Lock()
	dkOps = append([]DkOp{{TS: time.Now().Unix(), Kind: kind, Action: action, Target: target, Text: text, State: state}}, dkOps...)
	if len(dkOps) > 200 {
		dkOps = dkOps[:200]
	}
	dkOpMu.Unlock()
	saveDkOps()
}

// docker CLI 在 ARM 上很慢（ps / images / info 各 1~2 秒），页面 4 秒轮询一次不能每次都真跑。
// 这里按"变化快慢"给不同 TTL：容器 3 秒，镜像 20 秒，项目 10 秒，引擎信息 30 秒。
type dkTtl struct {
	mu  sync.Mutex
	at  time.Time
	val any
	d   time.Duration
	fn  func() any
}

func (c *dkTtl) get() any {
	c.mu.Lock()
	if c.val != nil && time.Since(c.at) < c.d {
		v := c.val
		c.mu.Unlock()
		return v
	}
	c.mu.Unlock()
	v := c.fn()
	c.mu.Lock()
	c.val, c.at = v, time.Now()
	c.mu.Unlock()
	return v
}

func (c *dkTtl) reset() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

var (
	dkCtrCache = &dkTtl{d: 3 * time.Second, fn: func() any { return dkContainersRaw() }}
	dkImgCache = &dkTtl{d: 20 * time.Second, fn: func() any { return dkImagesRaw() }}
	dkPrjCache = &dkTtl{d: 10 * time.Second, fn: func() any { return dkProjectsRaw() }}
	dkInfCache = &dkTtl{d: 30 * time.Second, fn: func() any { return dkInfoRaw() }}
	dkDfCache  = &dkTtl{d: 15 * time.Second, fn: func() any { return dkDfRaw() }}
)

func dkContainers() []DkCtr           { return dkCtrCache.get().([]DkCtr) }
func dkImages() []DkImg               { return dkImgCache.get().([]DkImg) }
func dkProjects() []DkProject         { return dkPrjCache.get().([]DkProject) }
func dkInfo() map[string]any          { return dkInfCache.get().(map[string]any) }
func dkDf() map[string]map[string]any { return dkDfCache.get().(map[string]map[string]any) }

func dkDropCaches() {
	dkCtrCache.reset()
	dkImgCache.reset()
	dkPrjCache.reset()
	dkDfCache.reset()
}

// ---------------- 容器 ----------------

type DkCtr struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Image      string            `json:"image"`
	Repo       string            `json:"repo"`
	Tag        string            `json:"tag"`
	State      string            `json:"state"`
	Status     string            `json:"status"`
	Health     string            `json:"health"`
	Created    string            `json:"created"`
	Uptime     string            `json:"uptime"`
	Ports      []string          `json:"ports"`
	Project    string            `json:"project"`
	CPU        float64           `json:"cpu"`
	Mem        int64             `json:"mem"`
	MemPct     float64           `json:"mem_pct"`
	Limit      int64             `json:"limit"`
	RxBps      float64           `json:"rx_bps"`
	TxBps      float64           `json:"tx_bps"`
	BlkR       float64           `json:"blk_r"`
	BlkW       float64           `json:"blk_w"`
	AutoUpdate bool              `json:"auto_update"`
	Labels     map[string]string `json:"-"`
}

// splitImage 把 "istoreos:24.10.8-arm64" 拆成仓库与标签
func splitImage(img string) (string, string) {
	if i := strings.LastIndex(img, ":"); i > 0 && !strings.Contains(img[i+1:], "/") {
		return img[:i], img[i+1:]
	}
	return img, "latest"
}

func dkContainersRaw() []DkCtr {
	if !dockerAvailable() {
		return nil
	}
	out, err := dkExec("ps", "-a", "--format", "{{json .}}")
	if err != nil {
		return nil
	}
	set := getDkSet()
	auto := map[string]bool{}
	for _, n := range set.AutoCtrs {
		auto[n] = true
	}
	var rows []DkCtr
	for _, m := range dkJSONLines(out) {
		c := DkCtr{
			ID:      short(m["ID"]),
			Name:    strings.TrimPrefix(m["Names"], "/"),
			Image:   m["Image"],
			State:   m["State"],
			Status:  cnStatus(m["Status"]),
			Created: m["RunningFor"],
			Project: projectOf(m["Labels"]),
		}
		c.Repo, c.Tag = splitImage(m["Image"])
		c.Ports = []string{}
		c.Labels = map[string]string{}
		for _, kv := range strings.Split(m["Labels"], ",") {
			k, v, okc := strings.Cut(strings.TrimSpace(kv), "=")
			if okc {
				c.Labels[k] = v
			}
		}
		if st := m["Status"]; strings.Contains(st, "(healthy)") {
			c.Health = "healthy"
		} else if strings.Contains(st, "(unhealthy)") {
			c.Health = "unhealthy"
		} else if strings.Contains(st, "(health: starting)") {
			c.Health = "starting"
		}
		if p := strings.TrimSpace(m["Ports"]); p != "" {
			seen := map[string]bool{}
			for _, seg := range strings.Split(p, ", ") {
				// 0.0.0.0:8080->80/tcp 与 :::8080->80/tcp 只留一条
				if strings.Contains(seg, ":::") {
					continue
				}
				seg = strings.TrimPrefix(seg, "0.0.0.0:")
				if !seen[seg] {
					seen[seg] = true
					c.Ports = append(c.Ports, seg)
				}
			}
		}
		if c.State == "running" {
			c.Uptime = c.Status
		}
		c.AutoUpdate = auto[c.Name]
		st := dkStatsOf(c.ID)
		c.CPU, c.Mem, c.MemPct, c.Limit = st.CPU, st.Mem, st.MemPct, st.Limit
		c.BlkR, c.BlkW = st.BlkR, st.BlkW
		c.RxBps, c.TxBps = dkNetOf(c.ID)
		rows = append(rows, c)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].State != rows[j].State {
			return rows[i].State == "running"
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}

func apiDkContainers(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		ok(w, map[string]any{"available": false, "containers": []DkCtr{}})
		return
	}
	cs := dkContainers()
	running, unhealthy, zombie := 0, 0, 0
	for _, c := range cs {
		if c.State == "running" {
			running++
		}
		if c.Health == "unhealthy" {
			unhealthy++
		}
		if c.State == "restarting" || c.State == "created" {
			zombie++
		}
	}
	ok(w, map[string]any{
		"available":  true,
		"containers": cs,
		"running":    running,
		"total":      len(cs),
		"unhealthy":  unhealthy,
		"zombie":     zombie,
		"at":         time.Now().Format("15:04:05"),
	})
}

// ---------------- 容器详情 ----------------

type inspectCtr struct {
	ID      string `json:"Id"`
	Name    string `json:"Name"`
	Image   string `json:"Image"`
	Created string `json:"Created"`
	Path    string `json:"Path"`
	Args    []string
	State   struct {
		Status    string `json:"Status"`
		Running   bool   `json:"Running"`
		Pid       int    `json:"Pid"`
		StartedAt string `json:"StartedAt"`
		ExitCode  int    `json:"ExitCode"`
		Health    *struct {
			Status string `json:"Status"`
			Log    []struct {
				Start    string `json:"Start"`
				End      string `json:"End"`
				ExitCode int    `json:"ExitCode"`
				Output   string `json:"Output"`
			} `json:"Log"`
		} `json:"Health"`
	} `json:"State"`
	Config struct {
		Image      string            `json:"Image"`
		Hostname   string            `json:"Hostname"`
		Env        []string          `json:"Env"`
		Cmd        []string          `json:"Cmd"`
		Entrypoint []string          `json:"Entrypoint"`
		WorkingDir string            `json:"WorkingDir"`
		Labels     map[string]string `json:"Labels"`
	} `json:"Config"`
	HostConfig struct {
		RestartPolicy struct {
			Name string `json:"Name"`
		} `json:"RestartPolicy"`
		NetworkMode  string `json:"NetworkMode"`
		Binds        []string
		PortBindings map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"PortBindings"`
	} `json:"HostConfig"`
	Mounts []struct {
		Type        string `json:"Type"`
		Source      string `json:"Source"`
		Destination string `json:"Destination"`
		Mode        string `json:"Mode"`
		RW          bool   `json:"RW"`
		Name        string `json:"Name"`
	} `json:"Mounts"`
	NetworkSettings struct {
		IPAddress string `json:"IPAddress"`
		Ports     map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string `json:"HostPort"`
		} `json:"Ports"`
		Networks map[string]struct {
			IPAddress string `json:"IPAddress"`
			NetworkID string `json:"NetworkID"`
		} `json:"Networks"`
	} `json:"NetworkSettings"`
	LogPath string `json:"LogPath"`
}

func dkInspect(id string) (*inspectCtr, error) {
	out, err := dkExec("inspect", id)
	if err != nil {
		return nil, fmt.Errorf("%s", out)
	}
	var arr []inspectCtr
	if err := json.Unmarshal([]byte(out), &arr); err != nil || len(arr) == 0 {
		return nil, fmt.Errorf("解析容器信息失败")
	}
	return &arr[0], nil
}

func apiDkContainer(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" || !safeToken(id) {
		fail(w, errString("容器 ID 不合法"))
		return
	}
	c, err := dkInspect(id)
	if err != nil {
		fail(w, err)
		return
	}
	env := make([]map[string]string, 0, len(c.Config.Env))
	for _, e := range c.Config.Env {
		k, v, _ := strings.Cut(e, "=")
		env = append(env, map[string]string{"k": k, "v": v})
	}
	mounts := make([]map[string]string, 0, len(c.Mounts))
	for _, m := range c.Mounts {
		mode := "读写"
		if !m.RW {
			mode = "只读"
		}
		mounts = append(mounts, map[string]string{
			"type": m.Type, "src": m.Source, "dst": m.Destination,
			"mode": mode, "name": m.Name,
		})
	}
	ports := []map[string]string{}
	for k, list := range c.NetworkSettings.Ports {
		proto := "tcp"
		cp := k
		if i := strings.Index(k, "/"); i > 0 {
			cp, proto = k[:i], k[i+1:]
		}
		if len(list) == 0 {
			ports = append(ports, map[string]string{"host": "", "container": cp, "proto": proto})
			continue
		}
		for _, b := range list {
			host := b.HostPort
			if b.HostIP != "" && b.HostIP != "0.0.0.0" && b.HostIP != "::" {
				host = b.HostIP + ":" + b.HostPort
			}
			ports = append(ports, map[string]string{"host": host, "container": cp, "proto": proto})
		}
	}
	sort.Slice(ports, func(i, j int) bool { return atoiSafe(ports[i]["container"]) < atoiSafe(ports[j]["container"]) })
	nets := make([]map[string]string, 0, len(c.NetworkSettings.Networks))
	for n, v := range c.NetworkSettings.Networks {
		nets = append(nets, map[string]string{"name": n, "ip": v.IPAddress})
	}
	sort.Slice(nets, func(i, j int) bool { return nets[i]["name"] < nets[j]["name"] })
	health := []map[string]string{}
	if c.State.Health != nil {
		for _, h := range c.State.Health.Log {
			health = append(health, map[string]string{
				"at": h.Start, "exit": strconv.Itoa(h.ExitCode), "output": strings.TrimSpace(h.Output),
			})
		}
		// 只留最近 5 次，避免一次返回几十条
		if len(health) > 5 {
			health = health[len(health)-5:]
		}
	}
	st := dkStatsOf(short(c.ID))
	ok(w, map[string]any{
		"id":           short(c.ID),
		"name":         strings.TrimPrefix(c.Name, "/"),
		"image":        c.Config.Image,
		"state":        c.State.Status,
		"running":      c.State.Running,
		"pid":          c.State.Pid,
		"created":      c.Created,
		"started_at":   c.State.StartedAt,
		"exit_code":    c.State.ExitCode,
		"restart":      c.HostConfig.RestartPolicy.Name,
		"network_mode": c.HostConfig.NetworkMode,
		"workdir":      c.Config.WorkingDir,
		"entrypoint":   c.Config.Entrypoint,
		"cmd":          c.Config.Cmd,
		"path":         c.Path,
		"args":         c.Args,
		"log_path":     c.LogPath,
		"env":          env,
		"mounts":       mounts,
		"ports":        ports,
		"networks":     nets,
		"labels":       c.Config.Labels,
		"health":       health,
		"health_status": func() string {
			if c.State.Health != nil {
				return c.State.Health.Status
			}
			return ""
		}(),
		"stats": st,
	})
}

func apiDkContainerLogs(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	tail := r.URL.Query().Get("tail")
	if id == "" || !safeToken(id) {
		fail(w, errString("容器 ID 不合法"))
		return
	}
	n := atoiSafe(tail)
	if n <= 0 || n > 2000 {
		n = 300
	}
	ctx, cancel := contextWithTimeout(15 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, "docker", "logs", "--tail", strconv.Itoa(n), "--timestamps", id).CombinedOutput()
	text := string(out)
	if err != nil && text == "" {
		fail(w, fmt.Errorf("%s", strings.TrimSpace(text)+" "+err.Error()))
		return
	}
	ok(w, map[string]any{"text": text, "lines": strings.Count(text, "\n")})
}

func apiDkContainerAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	target := body.ID
	if !safeToken(target) {
		target = body.Name
	}
	if target == "" || !safeToken(target) {
		fail(w, errString("容器不合法"))
		return
	}
	var args []string
	label := ""
	switch body.Action {
	case "start":
		args, label = []string{"start", target}, "启动"
	case "stop":
		args, label = []string{"stop", target}, "停止"
	case "restart":
		args, label = []string{"restart", target}, "重启"
	case "pause":
		args, label = []string{"pause", target}, "暂停"
	case "unpause":
		args, label = []string{"unpause", target}, "恢复"
	case "remove":
		args, label = []string{"rm", "-f", target}, "删除"
	default:
		fail(w, errString("不支持的操作"))
		return
	}
	out, err := dkExec(args...)
	if err != nil {
		addDkOp("container", body.Action, target, strings.TrimSpace(out), "failed")
		fail(w, errString(strings.TrimSpace(out)))
		return
	}
	addDkOp("container", body.Action, body.Name, label+"容器 "+body.Name, "done")
	invalidateDockerCache()
	dkDropCaches()
	ok(w, map[string]any{"result": strings.TrimSpace(out)})
}

// apiDkContainerCreate 按镜像新建容器（端口 / 目录 / 环境变量 / 网络 / 重启策略）
func apiDkContainerCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Image   string   `json:"image"`
		Name    string   `json:"name"`
		Ports   []string `json:"ports"`
		Volumes []string `json:"volumes"`
		Env     []string `json:"env"`
		Network string   `json:"network"`
		Restart string   `json:"restart"`
		Args    []string `json:"args"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	if strings.TrimSpace(body.Image) == "" {
		fail(w, errString("请填镜像"))
		return
	}
	if body.Name != "" && !safeToken(body.Name) {
		fail(w, errString("容器名只能用字母数字与 - _ ."))
		return
	}
	args := []string{"run", "-d"}
	if body.Name != "" {
		args = append(args, "--name", body.Name)
	}
	if body.Restart != "" && body.Restart != "no" {
		args = append(args, "--restart", body.Restart)
	}
	if body.Network != "" {
		args = append(args, "--network", body.Network)
	}
	for _, p := range body.Ports {
		if strings.TrimSpace(p) != "" {
			args = append(args, "-p", strings.TrimSpace(p))
		}
	}
	for _, v := range body.Volumes {
		if strings.TrimSpace(v) != "" {
			args = append(args, "-v", strings.TrimSpace(v))
		}
	}
	for _, e := range body.Env {
		if strings.TrimSpace(e) != "" {
			args = append(args, "-e", strings.TrimSpace(e))
		}
	}
	args = append(args, body.Image)
	args = append(args, body.Args...)
	ctx, cancel := contextWithTimeout(10 * time.Minute)
	defer cancel()
	// 镜像不在本地时 docker 会先拉，别用 30 秒的短超时把容器留在 created 状态
	cOut, err := hostCommandContext(ctx, "docker", args...).CombinedOutput()
	out := strings.TrimSpace(string(cOut))
	if err != nil {
		addDkOp("container", "create", body.Name, "新建容器失败："+dkFirstLine(out), "failed")
		fail(w, errString(dkFirstLine(out)+" "+err.Error()))
		return
	}
	addDkOp("container", "create", body.Name, "新建容器 "+body.Name+"（"+body.Image+"）", "done")
	invalidateDockerCache()
	dkDropCaches()
	ok(w, map[string]any{"id": short(strings.TrimSpace(out))})
}

// ---------------- 镜像 ----------------

type DkImg struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	Tag      string   `json:"tag"`
	Digest   string   `json:"digest"`
	Size     int64    `json:"size"`
	Created  int64    `json:"created"`
	Ago      string   `json:"ago"`
	Dangling bool     `json:"dangling"`
	UsedBy   []string `json:"used_by"`
	Ref      string   `json:"ref"`
}

func dkImagesRaw() []DkImg {
	if !dockerAvailable() {
		return nil
	}
	out, err := dkExec("images", "--format", "{{json .}}")
	if err != nil {
		return nil
	}
	// 谁在用：一次 docker ps -a 就能拿到
	used := map[string][]string{}
	if psOut, err := dkExec("ps", "-a", "--format", "{{.Image}}|{{.Names}}"); err == nil {
		for _, line := range strings.Split(psOut, "\n") {
			f := strings.Split(line, "|")
			if len(f) == 2 {
				used[f[0]] = append(used[f[0]], f[1])
			}
		}
	}
	var rows []DkImg
	for _, m := range dkJSONLines(out) {
		repo, tag := m["Repository"], m["Tag"]
		ref := repo + ":" + tag
		dangling := repo == "<none>" || tag == "<none>"
		img := DkImg{
			ID:       short(m["ID"]),
			Repo:     repo,
			Tag:      tag,
			Size:     dkBytes(m["Size"]),
			Ago:      dkAgo(m["CreatedSince"]),
			Dangling: dangling,
			UsedBy:   used[ref],
			Ref:      ref,
		}
		if img.UsedBy == nil {
			img.UsedBy = []string{}
		}
		if m["Digest"] != "<none>" {
			img.Digest = m["Digest"]
		}
		rows = append(rows, img)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Dangling != rows[j].Dangling {
			return !rows[i].Dangling
		}
		if len(rows[i].UsedBy) != len(rows[j].UsedBy) {
			return len(rows[i].UsedBy) > len(rows[j].UsedBy)
		}
		return rows[i].Size > rows[j].Size
	})
	return rows
}

func apiDkImages(w http.ResponseWriter, r *http.Request) {
	imgs := dkImages()
	var total int64
	dangling := 0
	for _, i := range imgs {
		total += i.Size
		if i.Dangling {
			dangling++
		}
	}
	ok(w, map[string]any{"images": imgs, "total_bytes": total, "dangling": dangling, "count": len(imgs)})
}

func apiDkImageAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string `json:"id"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	var args []string
	var label string
	switch body.Action {
	case "remove":
		if !safeToken(body.ID) {
			fail(w, errString("镜像 ID 不合法"))
			return
		}
		args, label = []string{"rmi", body.ID}, "删除镜像"
	case "prune_dangling":
		args, label = []string{"image", "prune", "-f"}, "清理悬空镜像"
	case "prune_build":
		args, label = []string{"builder", "prune", "-af"}, "清理构建缓存"
	default:
		fail(w, errString("不支持的操作"))
		return
	}
	ctx, cancel := contextWithTimeout(90 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		addDkOp("image", body.Action, body.ID, label+"失败："+dkFirstLine(string(out)), "failed")
		fail(w, errString(strings.TrimSpace(string(out))))
		return
	}
	addDkOp("image", body.Action, body.ID, label, "done")
	invalidateDockerCache()
	dkDropCaches()
	ok(w, map[string]any{"result": strings.TrimSpace(string(out))})
}

// ---------------- 后台任务（拉镜像 / 检查更新） ----------------

type DkJob struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Target  string  `json:"target"`
	State   string  `json:"state"` // running / done / failed
	Msg     string  `json:"msg"`
	Pct     float64 `json:"pct"`
	Start   int64   `json:"start"`
	End     int64   `json:"end"`
	Applies int     `json:"applies"`
}

var (
	dkJobMu  sync.Mutex
	dkJobs   = map[string]*DkJob{}
	dkJobSeq int
)

func dkJobNew(kind, target string) *DkJob {
	dkJobMu.Lock()
	dkJobSeq++
	j := &DkJob{ID: fmt.Sprintf("j%d", dkJobSeq), Kind: kind, Target: target, State: "running", Start: time.Now().Unix()}
	dkJobs[j.ID] = j
	// 只留最近 30 个任务
	if len(dkJobs) > 30 {
		var oldest *DkJob
		for _, v := range dkJobs {
			if oldest == nil || v.Start < oldest.Start {
				oldest = v
			}
		}
		if oldest != nil && oldest.State != "running" {
			delete(dkJobs, oldest.ID)
		}
	}
	dkJobMu.Unlock()
	return j
}

func dkJobSet(id string, fn func(j *DkJob)) {
	dkJobMu.Lock()
	if j, okp := dkJobs[id]; okp {
		fn(j)
	}
	dkJobMu.Unlock()
}

func apiDkJobs(w http.ResponseWriter, r *http.Request) {
	dkJobMu.Lock()
	list := make([]DkJob, 0, len(dkJobs))
	for _, j := range dkJobs {
		list = append(list, *j)
	}
	dkJobMu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Start > list[j].Start })
	ok(w, map[string]any{"jobs": list})
}

// apiDkPull 后台拉镜像，前端轮询 /api/docker/jobs 看进度
func apiDkPull(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Ref string `json:"ref"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	ref := strings.TrimSpace(body.Ref)
	if ref == "" || len(ref) > 200 || strings.ContainsAny(ref, " \t\n;|&$`") {
		fail(w, errString("镜像名不合法"))
		return
	}
	if !dockerAvailable() {
		fail(w, errString("Docker 不可用"))
		return
	}
	j := dkJobNew("pull", ref)
	go func() {
		ctx, cancel := contextWithTimeout(20 * time.Minute)
		defer cancel()
		cmd := hostCommandContext(ctx, "docker", "pull", ref)
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			dkJobSet(j.ID, func(x *DkJob) { x.State, x.Msg, x.End = "failed", err.Error(), time.Now().Unix() })
			return
		}
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			dkJobSet(j.ID, func(x *DkJob) { x.State, x.Msg, x.End = "failed", err.Error(), time.Now().Unix() })
			return
		}
		buf := make([]byte, 4096)
		last := ""
		layers := map[string]bool{}
		done := map[string]bool{}
		for {
			n, rerr := pipe.Read(buf)
			if n > 0 {
				last = strings.TrimSpace(strings.ReplaceAll(string(buf[:n]), "\r", "\n"))
				for _, line := range strings.Split(last, "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					last = line
					// 进度按「镜像层」粗算：出现过 Pulling fs layer 的层 vs 已 Pull complete 的层
					if strings.Contains(line, "Pulling fs layer") {
						layers[line] = true
					}
					if strings.Contains(line, "Pull complete") || strings.Contains(line, "Already exists") {
						done[line] = true
					}
				}
				pct := 0.0
				if len(layers) > 0 {
					pct = float64(len(done)) / float64(len(layers)) * 100
					if pct > 99 {
						pct = 99
					}
				}
				msg := last
				if i := strings.Index(msg, "] "); i > 0 && strings.HasPrefix(msg, "[") {
					msg = msg[i+2:]
				}
				dkJobSet(j.ID, func(x *DkJob) { x.Msg = msg; x.Pct = pct })
			}
			if rerr != nil {
				break
			}
		}
		err = cmd.Wait()
		if err != nil {
			dkJobSet(j.ID, func(x *DkJob) { x.State, x.Msg, x.End = "failed", last, time.Now().Unix() })
			addDkOp("image", "pull", ref, "拉取失败："+last, "failed")
			return
		}
		dkJobSet(j.ID, func(x *DkJob) { x.State, x.Pct, x.Msg, x.End = "done", 100, "拉取完成", time.Now().Unix() })
		addDkOp("image", "pull", ref, "拉取镜像 "+ref, "done")
		invalidateDockerCache()
		dkDropCaches()
	}()
	ok(w, map[string]any{"job": j.ID})
}

// ---------------- 网络 ----------------

func apiDkNetworks(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		ok(w, map[string]any{"available": false, "networks": []any{}})
		return
	}
	out, err := dkExec("network", "ls", "--format", "{{.ID}}")
	if err != nil {
		fail(w, err)
		return
	}
	ids := strings.Fields(out)
	type netCfg struct {
		Subnet  string `json:"Subnet"`
		Gateway string `json:"Gateway"`
	}
	type netOne struct {
		Name     string `json:"Name"`
		ID       string `json:"Id"`
		Driver   string `json:"Driver"`
		Scope    string `json:"Scope"`
		Internal bool   `json:"Internal"`
		IPAM     struct {
			Config []netCfg `json:"Config"`
		} `json:"IPAM"`
		Containers map[string]struct {
			Name string `json:"Name"`
			IPv4 string `json:"IPv4Address"`
		} `json:"Containers"`
	}
	var nets []netOne
	if len(ids) > 0 {
		ctx, cancel := contextWithTimeout(20 * time.Second)
		defer cancel()
		args := append([]string{"network", "inspect"}, ids...)
		o, err := hostCommandContext(ctx, "docker", args...).Output()
		if err == nil {
			_ = json.Unmarshal(o, &nets)
		}
	}
	rows := make([]map[string]any, 0, len(nets))
	for _, n := range nets {
		subnet, gateway := "", ""
		if len(n.IPAM.Config) > 0 {
			subnet, gateway = n.IPAM.Config[0].Subnet, n.IPAM.Config[0].Gateway
		}
		cs := []string{}
		for _, c := range n.Containers {
			cs = append(cs, c.Name)
		}
		sort.Strings(cs)
		kind := "自定义"
		switch {
		case n.Name == "bridge":
			kind = "桥接"
		case n.Name == "host":
			kind = "host 网络"
		case n.Name == "none":
			kind = "无网络"
		case n.Driver == "bridge":
			kind = "桥接"
		}
		rows = append(rows, map[string]any{
			"name": n.Name, "id": short(n.ID), "driver": n.Driver, "scope": n.Scope,
			"subnet": subnet, "gateway": gateway, "containers": cs, "kind": kind,
			"internal": n.Internal,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		return fmt.Sprint(rows[i]["name"]) < fmt.Sprint(rows[j]["name"])
	})
	ok(w, map[string]any{"networks": rows, "count": len(rows)})
}

// ---------------- Compose 项目 ----------------

type DkProject struct {
	Name     string   `json:"name"`
	Status   string   `json:"status"`
	Running  int      `json:"running"`
	Total    int      `json:"total"`
	File     string   `json:"file"`
	Dir      string   `json:"dir"`
	Services []string `json:"services"`
	Images   []string `json:"images"`
}

func dkProjectsRaw() []DkProject {
	if !dockerAvailable() {
		return nil
	}
	out, err := dkExec("compose", "ls", "-a", "--format", "json")
	if err != nil {
		return nil
	}
	var raw []struct {
		Name        string `json:"Name"`
		Status      string `json:"Status"`
		ConfigFiles string `json:"ConfigFiles"`
	}
	if json.Unmarshal([]byte(out), &raw) != nil {
		return nil
	}
	cs := dkContainers()
	var rows []DkProject
	for _, p := range raw {
		file := strings.Split(p.ConfigFiles, ",")[0]
		item := DkProject{
			Name: p.Name, Status: p.Status, File: file,
			Dir: filepath.Dir(file), Services: []string{}, Images: []string{},
		}
		// 状态形如 running(1) / exited(2)
		if i := strings.Index(p.Status, "("); i > 0 {
			if j := strings.Index(p.Status[i:], ")"); j > 0 {
				item.Running = atoiSafe(p.Status[i+1 : i+j])
			}
		}
		seenSvc := map[string]bool{}
		for _, c := range cs {
			if c.Project != p.Name {
				continue
			}
			item.Total++
			if c.State == "running" {
				if item.Running == 0 {
					item.Running++
				}
			}
			if svc := dkServiceOf(c); svc != "" && !seenSvc[svc] {
				seenSvc[svc] = true
				item.Services = append(item.Services, svc)
			}
			if c.Image != "" {
				item.Images = append(item.Images, c.Image)
			}
		}
		sort.Strings(item.Services)
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}

func dkServiceOf(c DkCtr) string {
	if c.Labels != nil {
		return c.Labels["com.docker.compose.service"]
	}
	return ""
}

func apiDkProjects(w http.ResponseWriter, r *http.Request) {
	rows := dkProjects()
	ok(w, map[string]any{"projects": rows, "count": len(rows), "compose": dkComposeVersion()})
}

func apiDkProjectFile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if r.Method == http.MethodGet {
		file := r.URL.Query().Get("file")
		if file == "" {
			for _, p := range dkProjects() {
				if p.Name == name {
					file = p.File
					break
				}
			}
		}
		if file == "" {
			fail(w, errString("找不到这个项目的编排文件"))
			return
		}
		b, err := hostReadFile(file)
		if err != nil {
			fail(w, err)
			return
		}
		ok(w, map[string]any{"file": file, "content": string(b)})
		return
	}
	// 保存
	var body struct {
		Name    string `json:"name"`
		File    string `json:"file"`
		Content string `json:"content"`
		Rebuild bool   `json:"rebuild"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	if body.File == "" {
		fail(w, errString("缺少编排文件路径"))
		return
	}
	if !strings.HasPrefix(filepath.Clean(body.File), "/vol") && !strings.HasPrefix(filepath.Clean(body.File), "/etc") {
		fail(w, errString("只允许写入 /vol 或 /etc 下的编排文件"))
		return
	}
	backup := body.File + ".bak-" + time.Now().Format("20060102150405")
	if b, err := hostReadFile(body.File); err == nil {
		_ = hostWriteFile(backup, b, 0o644)
	}
	if err := hostWriteFile(body.File, []byte(body.Content), 0o644); err != nil {
		fail(w, err)
		return
	}
	msg := "已保存（原文件备份为 " + filepath.Base(backup) + "）"
	if body.Rebuild {
		ctx, cancel := contextWithTimeout(180 * time.Second)
		out, err := hostCommandContext(ctx, "docker", "compose", "-f", body.File, "-p", body.Name, "up", "-d").CombinedOutput()
		cancel()
		if err != nil {
			fail(w, errString(strings.TrimSpace(string(out))))
			return
		}
		msg += "，已按新配置重建"
		addDkOp("project", "rebuild", body.Name, "保存并重建项目 "+body.Name, "done")
		invalidateDockerCache()
	}
	ok(w, map[string]any{"msg": msg})
}

func apiDkProjectAction(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name   string `json:"name"`
		File   string `json:"file"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	if body.Name == "" || !safeToken(body.Name) {
		fail(w, errString("项目名不合法"))
		return
	}
	if body.File == "" {
		for _, p := range dkProjects() {
			if p.Name == body.Name {
				body.File = p.File
				break
			}
		}
	}
	var sub []string
	var label string
	switch body.Action {
	case "up":
		sub, label = []string{"up", "-d"}, "启动"
	case "stop":
		sub, label = []string{"stop"}, "停止"
	case "restart":
		sub, label = []string{"restart"}, "重启"
	case "down":
		sub, label = []string{"down"}, "移除"
	case "pull":
		sub, label = []string{"pull"}, "拉取镜像"
	default:
		fail(w, errString("不支持的操作"))
		return
	}
	args := []string{"compose"}
	if body.File != "" {
		args = append(args, "-f", body.File)
	}
	args = append(args, "-p", body.Name)
	args = append(args, sub...)
	ctx, cancel := contextWithTimeout(10 * time.Minute)
	defer cancel()
	out, err := hostCommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		addDkOp("project", body.Action, body.Name, label+"项目失败："+dkFirstLine(string(out)), "failed")
		fail(w, errString(strings.TrimSpace(string(out))))
		return
	}
	addDkOp("project", body.Action, body.Name, label+"项目 "+body.Name, "done")
	invalidateDockerCache()
	dkDropCaches()
	ok(w, map[string]any{"result": strings.TrimSpace(string(out))})
}

func apiDkProjectCreate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		Dir     string `json:"dir"`
		Content string `json:"content"`
		Start   bool   `json:"start"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	if body.Name == "" || !safeToken(body.Name) {
		fail(w, errString("项目名只能用字母数字与 - _ ."))
		return
	}
	dir := strings.TrimSpace(body.Dir)
	if dir == "" {
		fail(w, errString("请选择目录"))
		return
	}
	if !strings.HasPrefix(filepath.Clean(dir), "/vol") {
		fail(w, errString("目录必须在 /vol 下"))
		return
	}
	if err := hostMkdirAll(dir, 0o755); err != nil {
		fail(w, err)
		return
	}
	file := filepath.Join(dir, "docker-compose.yml")
	if _, err := hostStat(file); err == nil {
		fail(w, errString("这个目录下已经有 docker-compose.yml 了"))
		return
	}
	if err := hostWriteFile(file, []byte(body.Content), 0o644); err != nil {
		fail(w, err)
		return
	}
	if body.Start {
		ctx, cancel := contextWithTimeout(10 * time.Minute)
		out, err := hostCommandContext(ctx, "docker", "compose", "-f", file, "-p", body.Name, "up", "-d").CombinedOutput()
		cancel()
		if err != nil {
			fail(w, errString(strings.TrimSpace(string(out))))
			return
		}
	}
	addDkOp("project", "create", body.Name, "新建项目 "+body.Name+"（"+file+"）", "done")
	invalidateDockerCache()
	ok(w, map[string]any{"file": file})
}

// ---------------- 概览 ----------------

func apiDkOverview(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		st := dockerState()
		reason := "Docker 守护进程没有运行，或 socket 不存在。"
		if st == "none" {
			reason = "这台机器上找不到 docker 命令。"
		} else if st == "deny" {
			reason = "当前账号没有 docker.sock 权限：把它加进 docker 组（sudo usermod -aG docker 账号）后重连即可读取。"
		}
		ok(w, map[string]any{"available": false, "docker_service": st, "dk_state": st, "error": reason})
		return
	}
	// 五条 docker 命令互不依赖，并发跑把冷启动的 5~6 秒压到 2 秒左右
	var (
		wg       sync.WaitGroup
		info     map[string]any
		df       map[string]map[string]any
		cs       []DkCtr
		imgs     []DkImg
		projects []DkProject
	)
	wg.Add(5)
	go func() { defer wg.Done(); info = dkInfo() }()
	go func() { defer wg.Done(); df = dkDf() }()
	go func() { defer wg.Done(); cs = dkContainers() }()
	go func() { defer wg.Done(); imgs = dkImages() }()
	go func() { defer wg.Done(); projects = dkProjects() }()
	wg.Wait()
	set := getDkSet()

	running, stopped, unhealthy, zombie, paused := 0, 0, 0, 0, 0
	for _, c := range cs {
		switch c.State {
		case "running":
			running++
		case "paused":
			paused++
			running++
		default:
			stopped++
		}
		if c.Health == "unhealthy" {
			unhealthy++
		}
		if c.State == "restarting" || c.State == "created" {
			zombie++
		}
	}
	// 值得看一眼：内存占用最高 / 流量最大的容器
	var topMem, topNet *DkCtr
	for i := range cs {
		c := &cs[i]
		if c.State != "running" {
			continue
		}
		if topMem == nil || c.Mem > topMem.Mem {
			topMem = c
		}
		if topNet == nil || (c.RxBps+c.TxBps) > (topNet.RxBps+topNet.TxBps) {
			topNet = c
		}
	}
	findings := []map[string]any{}
	if topMem != nil && topMem.Mem > 0 {
		limit := topMem.Limit
		if limit == 0 && info != nil {
			limit = int64(hwNumAny(info["mem_total"]))
		}
		p := 0.0
		if limit > 0 {
			p = float64(topMem.Mem) / float64(limit) * 100
		}
		findings = append(findings, map[string]any{
			"level": "info", "icon": "memory",
			"text":   fmt.Sprintf("内存占用最高：%s %s（%.0f%%）", topMem.Name, fmtBytes(uint64(topMem.Mem)), p),
			"target": topMem.ID, "tab": "containers",
		})
	}
	if topNet != nil && (topNet.RxBps+topNet.TxBps) > 1024 {
		findings = append(findings, map[string]any{
			"level": "info", "icon": "traffic",
			"text":   fmt.Sprintf("流量最大：%s ↑%s ↓%s", topNet.Name, fmtRate(topNet.TxBps), fmtRate(topNet.RxBps)),
			"target": topNet.ID, "tab": "containers",
		})
	}
	if unhealthy > 0 {
		findings = append(findings, map[string]any{
			"level": "warn", "icon": "alert",
			"text": fmt.Sprintf("%d 个容器健康检查不通过", unhealthy), "tab": "containers",
		})
	}

	// 存储占用：拆成 镜像 / 数据卷 / 构建缓存 / 容器写层 四段
	var imgSize, imgUsed, buildSize, ctrSize, volSize int64
	imgCnt, ctrCnt, volCnt := 0, 0, 0
	var imgReclaim, buildReclaim int64
	if v, okp := df["images"]; okp {
		imgSize = toI64(v["size"])
		imgReclaim = toI64(v["reclaim"])
		imgCnt = toInt(v["total"])
	}
	if v, okp := df["build cache"]; okp {
		buildSize = toI64(v["size"])
		buildReclaim = toI64(v["reclaim"])
	}
	if v, okp := df["containers"]; okp {
		ctrSize = toI64(v["size"])
		ctrCnt = toInt(v["total"])
	}
	if v, okp := df["volumes"]; okp {
		volSize = toI64(v["size"])
		volCnt = toInt(v["total"])
	}
	for _, i := range imgs {
		if len(i.UsedBy) > 0 {
			imgUsed += i.Size
		}
	}
	total := imgSize + buildSize + ctrSize + volSize
	parts := []map[string]any{
		{"key": "images", "label": "镜像", "bytes": imgSize, "color": "#165dff"},
		{"key": "volumes", "label": "数据卷", "bytes": volSize, "color": "#00b42a"},
		{"key": "build", "label": "构建缓存", "bytes": buildSize, "color": "#ff7d00"},
		{"key": "containers", "label": "容器写层", "bytes": ctrSize, "color": "#722ed1"},
	}

	// 加速源健康：最近一次实测失败的算 dead
	dead, on := 0, 0
	for _, m := range set.Mirrors {
		if m.On {
			on++
			if t, okp := set.Tests[m.ID]; okp && t.Err != "" {
				dead++
			}
		}
	}

	dkOpMu.Lock()
	ops := append([]DkOp{}, dkOps...)
	dkOpMu.Unlock()
	if len(ops) > 5 {
		ops = ops[:5]
	}

	root := ""
	if info != nil {
		root = fmt.Sprint(info["root_dir"])
	}
	upd := dkUpdateState()
	ok(w, map[string]any{
		"available":      true,
		"docker_service": "active",
		"info":           info,
		"df": map[string]any{
			"images": imgSize, "images_reclaimable": imgReclaim, "image_count": imgCnt,
			"containers": ctrSize, "container_count": ctrCnt,
			"volumes": volSize, "volume_count": volCnt,
			"build_cache": buildSize, "build_reclaimable": buildReclaim,
			"images_used": imgUsed,
		},
		"state": map[string]any{
			"running": running, "stopped": stopped, "paused": paused,
			"unhealthy": unhealthy, "zombie": zombie, "restarting": 0,
		},
		"projects": map[string]any{"count": len(projects), "compose": dkComposeVersion()},
		"mirrors":  map[string]any{"total": len(set.Mirrors), "on": on, "dead": dead},
		"settings": map[string]any{"auto_update": set.AutoUpdate, "auto_hour": set.AutoHour, "auto_slots": dkSlots(set.AutoHour)},
		"updates":  upd,
		"findings": findings,
		"storage": map[string]any{
			"root": root, "total": total, "parts": parts,
			"rows": []map[string]any{
				{"key": "images", "label": "镜像层", "size": imgSize, "reclaim": imgReclaim,
					"note": fmt.Sprintf("%d 个镜像，其中 %s 没有容器引用", imgCnt, fmtBytes(uint64(imgReclaim)))},
				{"key": "build", "label": "构建缓存", "size": buildSize, "reclaim": buildReclaim,
					"note": "build 留下的中间层"},
				{"key": "volumes", "label": "数据卷", "size": volSize, "reclaim": 0,
					"note": fmt.Sprintf("%d 个命名卷（不含匿名卷）", volCnt)},
				{"key": "containers", "label": "容器写层", "size": ctrSize, "reclaim": 0,
					"note": fmt.Sprintf("%d 个容器运行期间的增量", ctrCnt)},
			},
		},
		"ops":       ops,
		"auto_ctrs": autoList(set.AutoCtrs),
	})
}

func toI64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case float64:
		return int64(x)
	case int:
		return int64(x)
	}
	return 0
}

func toInt(v any) int {
	return int(toI64(v))
}

func hwNumAny(v any) float64 {
	switch x := v.(type) {
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case float64:
		return x
	}
	return 0
}

func autoList(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func dkSlots(hour int) string {
	a := hour % 24
	b := (hour + 8) % 24
	c := (hour + 16) % 24
	return fmt.Sprintf("%02d:00 / %02d:00 / %02d:00", a, b, c)
}

// dkUpdateState 只用缓存，不在请求里联网
var (
	dkUpdMu  sync.Mutex
	dkUpdVal = map[string]any{"count": 0, "checked_at": "", "auto": false, "auto_count": 0, "detail": []any{}}
)

func dkUpdateState() map[string]any {
	dkUpdMu.Lock()
	defer dkUpdMu.Unlock()
	out := map[string]any{}
	for k, v := range dkUpdVal {
		out[k] = v
	}
	set := getDkSet()
	out["auto"] = set.AutoUpdate
	out["auto_count"] = len(set.AutoCtrs)
	return out
}

// apiDkUpdatesCheck 对比本地镜像 digest 与远端 manifest（只对公开镜像有效，失败算未知）
func apiDkUpdatesCheck(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		fail(w, errString("Docker 不可用"))
		return
	}
	imgs := dkImages()
	type res struct {
		Ref     string `json:"ref"`
		Has     bool   `json:"has"`
		Local   string `json:"local"`
		Remote  string `json:"remote"`
		Unknown bool   `json:"unknown"`
		Err     string `json:"err"`
	}
	var out []res
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan bool, 4)
	for _, im := range imgs {
		if im.Dangling || im.Repo == "<none>" {
			continue
		}
		wg.Add(1)
		go func(im DkImg) {
			defer wg.Done()
			sem <- true
			defer func() { <-sem }()
			ref := im.Repo + ":" + im.Tag
			ctx, cancel := contextWithTimeout(12 * time.Second)
			localOut, _ := hostCommandContext(ctx, "docker", "image", "inspect", "--format", "{{index .RepoDigests 0}}", ref).Output()
			cancel()
			ctx2, cancel2 := contextWithTimeout(12 * time.Second)
			manOut, err := hostCommandContext(ctx2, "docker", "manifest", "inspect", ref).Output()
			cancel2()
			item := res{Ref: ref, Local: strings.TrimSpace(string(localOut))}
			if err != nil || len(manOut) == 0 {
				item.Unknown = true
				item.Err = "无法读取远端清单（私有仓库或网络不通）"
				mu.Lock()
				out = append(out, item)
				mu.Unlock()
				return
			}
			// 本地 RepoDigest 形如 repo@sha256:xxx，与 manifest 的 config.digest 不同层，
			// 这里只做「远端能否拉到 manifest」的可用性检查，digest 比对留给后续版本
			item.Remote = "ok"
			mu.Lock()
			out = append(out, item)
			mu.Unlock()
		}(im)
	}
	wg.Wait()
	known := 0
	for _, i := range out {
		if !i.Unknown {
			known++
		}
	}
	dkUpdMu.Lock()
	dkUpdVal = map[string]any{
		"count": 0, "checked_at": time.Now().Format("15:04"), "auto": getDkSet().AutoUpdate,
		"auto_count": len(getDkSet().AutoCtrs), "detail": out, "reachable": known,
	}
	dkUpdMu.Unlock()
	ok(w, map[string]any{"checked": len(out), "reachable": known, "detail": out})
}

// ---------------- 操作记录 / 设置 / 加速源 ----------------

func apiDkOps(w http.ResponseWriter, r *http.Request) {
	limit := atoiSafe(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	dkOpMu.Lock()
	ops := append([]DkOp{}, dkOps...)
	dkOpMu.Unlock()
	if len(ops) > limit {
		ops = ops[:limit]
	}
	for i := range ops {
		if len([]rune(ops[i].Text)) > 140 {
			ops[i].Text = string([]rune(ops[i].Text)[:140]) + "…"
		}
	}
	ok(w, map[string]any{"ops": ops, "count": len(ops)})
}

func apiDkOpsClear(w http.ResponseWriter, r *http.Request) {
	dkOpMu.Lock()
	dkOps = nil
	dkOpMu.Unlock()
	saveDkOps()
	ok(w, map[string]any{"msg": "已清空"})
}

func apiDkSettings(w http.ResponseWriter, r *http.Request) {
	set := getDkSet()
	ok(w, map[string]any{
		"settings": set,
		"slots":    dkSlots(set.AutoHour),
		"daemon":   dkDaemonMirrors(),
		"path":     dkDaemonPath(),
	})
}

func apiDkSettingsSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AutoUpdate *bool `json:"auto_update"`
		AutoHour   *int  `json:"auto_hour"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	dkSetMu.Lock()
	if body.AutoUpdate != nil {
		dkSetV.AutoUpdate = *body.AutoUpdate
	}
	if body.AutoHour != nil && *body.AutoHour >= 0 && *body.AutoHour <= 23 {
		dkSetV.AutoHour = *body.AutoHour
	}
	hour := dkSetV.AutoHour
	dkSetMu.Unlock()
	saveDkSet()
	ok(w, map[string]any{"auto_hour": hour, "slots": dkSlots(hour)})
}

// apiDkAutoCtr 开关某个容器的自动更新
func apiDkAutoCtr(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	dkSetMu.Lock()
	var next []string
	found := false
	for _, n := range dkSetV.AutoCtrs {
		if n == body.Name {
			found = true
			if body.On {
				next = append(next, n)
			}
			continue
		}
		next = append(next, n)
	}
	if body.On && !found {
		next = append(next, body.Name)
	}
	dkSetV.AutoCtrs = next
	dkSetMu.Unlock()
	saveDkSet()
	ok(w, map[string]any{"auto_ctrs": next})
}

func apiDkMirrors(w http.ResponseWriter, r *http.Request) {
	set := getDkSet()
	ok(w, map[string]any{"mirrors": set.Mirrors, "tests": set.Tests, "daemon": dkDaemonMirrors(), "path": dkDaemonPath()})
}

func apiDkMirrorsSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mirrors []DkMirror `json:"mirrors"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	seen := map[string]bool{}
	out := make([]DkMirror, 0, len(body.Mirrors))
	for _, m := range body.Mirrors {
		u := strings.TrimSpace(m.URL)
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		if m.ID == "" {
			m.ID = dkMirrorID(u)
		}
		if m.Name == "" {
			m.Name = dkMirrorName(u)
		}
		out = append(out, DkMirror{ID: m.ID, Name: m.Name, URL: u, On: m.On})
	}
	dkSetMu.Lock()
	dkSetV.Mirrors = out
	dkSetMu.Unlock()
	saveDkSet()
	ok(w, map[string]any{"mirrors": out})
}

func apiDkMirrorsTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []string `json:"ids"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	set := getDkSet()
	want := map[string]bool{}
	for _, id := range body.IDs {
		want[id] = true
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := map[string]DkMirrorTest{}
	for _, m := range set.Mirrors {
		if len(want) > 0 && !want[m.ID] {
			continue
		}
		wg.Add(1)
		go func(m DkMirror) {
			defer wg.Done()
			ms, err := dkPingMirror(m.URL)
			t := DkMirrorTest{MS: ms, At: time.Now().Format("15:04")}
			if err != nil {
				t.Err = err.Error()
			}
			mu.Lock()
			results[m.ID] = t
			mu.Unlock()
		}(m)
	}
	wg.Wait()
	dkSetMu.Lock()
	if dkSetV.Tests == nil {
		dkSetV.Tests = map[string]DkMirrorTest{}
	}
	for k, v := range results {
		dkSetV.Tests[k] = v
	}
	dkSetMu.Unlock()
	saveDkSet()
	ok(w, map[string]any{"tests": results})
}

func dkPingMirror(u string) (int, error) {
	start := time.Now()
	c := &http.Client{Timeout: 6 * time.Second}
	req, err := http.NewRequest("GET", strings.TrimSuffix(u, "/")+"/v2/", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "xpanel")
	resp, err := c.Do(req)
	if err != nil {
		return int(time.Since(start).Milliseconds()), err
	}
	defer resp.Body.Close()
	return int(time.Since(start).Milliseconds()), nil
}

// apiDkMirrorsSync 把启用的加速源写进 daemon.json（保留其它字段）
func apiDkMirrorsSync(w http.ResponseWriter, r *http.Request) {
	set := getDkSet()
	var urls []string
	for _, m := range set.Mirrors {
		if m.On {
			urls = append(urls, strings.TrimSuffix(m.URL, "/"))
		}
	}
	path := dkDaemonPath()
	data := map[string]any{}
	if b, err := hostReadFile(path); err == nil {
		_ = json.Unmarshal(b, &data)
		if _, err := hostStat(path + ".xf.bak"); err != nil {
			_ = hostWriteFile(path+".xf.bak", b, 0o644)
		}
	}
	data["registry-mirrors"] = urls
	b, _ := json.MarshalIndent(data, "", "  ")
	if err := hostMkdirAll(filepath.Dir(path), 0o755); err != nil {
		fail(w, err)
		return
	}
	if err := hostWriteFile(path, b, 0o644); err != nil {
		fail(w, err)
		return
	}
	addDkOp("settings", "mirrors", path, fmt.Sprintf("写入 %d 个加速源到 daemon.json", len(urls)), "done")
	ok(w, map[string]any{"path": path, "count": len(urls), "need_restart": true})
}

// ---------------- 目录浏览（新建项目用） ----------------

func apiDkDirList(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	if p == "" {
		p = plat.VolRoot
	}
	p = filepath.Clean(p)
	if !strings.HasPrefix(p, "/") {
		fail(w, errString("路径必须是绝对路径"))
		return
	}
	ents, err := hostReadDir(p)
	if err != nil {
		fail(w, err)
		return
	}
	var dirs []map[string]any
	for _, e := range ents {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dirs = append(dirs, map[string]any{"name": e.Name(), "path": filepath.Join(p, e.Name())})
	}
	sort.Slice(dirs, func(i, j int) bool { return fmt.Sprint(dirs[i]["name"]) < fmt.Sprint(dirs[j]["name"]) })
	ok(w, map[string]any{"path": p, "parent": filepath.Dir(p), "dirs": dirs})
}
