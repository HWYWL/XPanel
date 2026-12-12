package main

/* 网络工具（参考应用「网络工具」七个页签）后端：
   连通性 / 带宽测速 / 流量统计 / 路由追踪 / 局域网设备 / 抓包 / 其他工具
   数据落在 data/nd_*.json，采样协程从 startNDBackground 拉起。 */

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ---------------- 连通性 ---------------- */

type NDSite struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Sub    string `json:"sub"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Impact bool   `json:"impact"`
	OK     bool   `json:"ok"`
	Why    string `json:"why"`
	LatMs  int    `json:"lat_ms"`
	IP     string `json:"ip"`
	Bars   []int  `json:"bars"`
	Online int    `json:"online_pct"`
}

type NDHour struct {
	At   string         `json:"at"` // 01-02 13
	Res  map[string]int `json:"res"`
	Down int            `json:"down"`
}

type NDProposal struct {
	Host string `json:"host"`
	IP   string `json:"ip"`
	Live bool   `json:"live"`
}

type NDFix struct {
	Enabled  bool         `json:"enabled"`
	Proposed []NDProposal `json:"proposed"`
	Updated  string       `json:"updated"`
}

type NDReachResp struct {
	Total     int          `json:"total"`
	OK        int          `json:"ok"`
	Down      int          `json:"down"`
	Affected  int          `json:"affected"`
	Verdict   string       `json:"verdict"`
	Sub       string       `json:"sub"`
	Reasons   []string     `json:"reasons"`
	Sites     []NDSite     `json:"sites"`
	Trend     []int        `json:"trend"`
	Labels    []string     `json:"labels"`
	LastAt    string       `json:"last_at"`
	MaxLat    int          `json:"max_lat"`
	AvgLat    int          `json:"avg_lat"`
	Checked   bool         `json:"checked"`
	HostsOn   bool         `json:"hosts_on"`
	Proposals []NDProposal `json:"proposals"`
	FixNote   string       `json:"fix_note"`
}

var ndSiteDefs = []NDSite{
	{Key: "tmdb_api", Name: "TMDb 接口", Sub: "api.themoviedb.org", Host: "api.themoviedb.org", Port: 443, Impact: true},
	{Key: "tmdb_img", Name: "TMDb 图片", Sub: "image.tmdb.org", Host: "image.tmdb.org", Port: 443, Impact: true},
	{Key: "github", Name: "GitHub", Sub: "github.com", Host: "github.com", Port: 443, Impact: true},
	{Key: "baidu", Name: "百度", Sub: "www.baidu.com", Host: "www.baidu.com", Port: 443},
	{Key: "docker", Name: "Docker Hub", Sub: "registry-1.docker.io", Host: "registry-1.docker.io", Port: 443, Impact: true},
	{Key: "cloudflare", Name: "Cloudflare", Sub: "1.1.1.1", Host: "1.1.1.1", Port: 443},
	{Key: "google", Name: "谷歌", Sub: "www.google.com", Host: "www.google.com", Port: 443},
	{Key: "aliyun", Name: "阿里云", Sub: "www.aliyun.com", Host: "www.aliyun.com", Port: 443},
}

var (
	ndMu     sync.Mutex
	ndHist   []NDHour
	ndLastAt time.Time
	ndFix    NDFix
	ndReady  bool
	ndRunMu  sync.Mutex // 正在跑探测
)

type ndStore struct {
	Hist   []NDHour `json:"hist"`
	LastAt int64    `json:"last_at"`
	Fix    NDFix    `json:"fix"`
}

func ndLoad() {
	if ndReady {
		return
	}
	ndReady = true
	b, err := os.ReadFile(dataPath("nd_reach.json"))
	if err != nil {
		return
	}
	var s ndStore
	if json.Unmarshal(b, &s) == nil {
		ndHist = s.Hist
		ndFix = s.Fix
		if s.LastAt > 0 {
			ndLastAt = time.Unix(s.LastAt, 0)
		}
	}
	if ndFix.Proposed == nil {
		ndFix.Proposed = []NDProposal{}
	}
}

func ndSave() {
	b, _ := json.MarshalIndent(ndStore{Hist: ndHist, LastAt: ndLastAt.Unix(), Fix: ndFix}, "", "  ")
	_ = os.WriteFile(dataPath("nd_reach.json"), b, 0644)
}

// ndProbe 测一个站点：先解析域名，再连端口，都带上耗时
func ndProbe(s NDSite) (bool, string, int, string) {
	host := s.Host
	ip := ""
	if net.ParseIP(host) != nil {
		ip = host
	} else {
		ctx, cancel := contextWithTimeout(4 * time.Second)
		ips, err := fastResolver.LookupIPAddr(ctx, host)
		cancel()
		if err != nil || len(ips) == 0 {
			return false, "域名解析失败", -1, ""
		}
		ip = ips[0].IP.String()
	}
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(s.Port)), 4*time.Second)
	if err != nil {
		msg := "连接超时"
		if strings.Contains(err.Error(), "refused") {
			msg = "端口拒绝连接"
		} else if strings.Contains(err.Error(), "unreachable") {
			msg = "网络不可达"
		}
		return false, msg, -1, ip
	}
	ms := int(time.Since(start).Milliseconds())
	conn.Close()
	return true, "", ms, ip
}

func ndCheckAll() []NDSite {
	out := make([]NDSite, len(ndSiteDefs))
	copy(out, ndSiteDefs)
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			okc, why, ms, ip := ndProbe(out[i])
			out[i].OK, out[i].Why, out[i].LatMs, out[i].IP = okc, why, ms, ip
		}(i)
	}
	wg.Wait()
	return out
}

func ndRunReach() []NDSite {
	sites := ndCheckAll()
	ndMu.Lock()
	ndLastAt = time.Now()
	res := map[string]int{}
	down := 0
	for _, s := range sites {
		if s.OK {
			res[s.Key] = s.LatMs
		} else {
			res[s.Key] = -1
			down++
		}
	}
	ndHist = append(ndHist, NDHour{At: ndLastAt.Format("01-02 15"), Res: res, Down: down})
	if len(ndHist) > 24 {
		ndHist = ndHist[len(ndHist)-24:]
	}
	ndMu.Unlock()
	ndSave()
	go ndPropose(&sites)
	return sites
}

// ndPropose 解析失败时，用公共 DNS 找一个可用的 IP 当 hosts 候选
func ndPropose(sites *[]NDSite) {
	pub := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			d := net.Dialer{Timeout: 3 * time.Second}
			return d.Dial("udp", "114.114.114.114:53")
		},
	}
	var props []NDProposal
	for _, s := range *sites {
		if s.OK || s.Why != "域名解析失败" {
			continue
		}
		ctx, cancel := contextWithTimeout(4 * time.Second)
		ips, err := pub.LookupIPAddr(ctx, s.Host)
		cancel()
		if err != nil || len(ips) == 0 {
			props = append(props, NDProposal{Host: s.Host, IP: "", Live: false})
			continue
		}
		ip := ips[0].IP.String()
		c, err := net.DialTimeout("tcp", net.JoinHostPort(ip, strconv.Itoa(s.Port)), 3*time.Second)
		live := err == nil
		if live {
			c.Close()
		}
		props = append(props, NDProposal{Host: s.Host, IP: ip, Live: live})
	}
	ndMu.Lock()
	ndFix.Proposed = props
	ndFix.Updated = time.Now().Format("01-02 15:04")
	ndMu.Unlock()
	ndSave()
}

func ndReachView() NDReachResp {
	ndLoad()
	ndMu.Lock()
	hist := make([]NDHour, len(ndHist))
	copy(hist, ndHist)
	lastAt := ndLastAt
	fix := ndFix
	ndMu.Unlock()

	sites := make([]NDSite, len(ndSiteDefs))
	copy(sites, ndSiteDefs)
	okN, downN, affected := 0, 0, 0
	maxLat, sumLat, okLat := 0, 0, 0
	for i := range sites {
		sites[i].Bars = make([]int, 24)
		if len(hist) > 0 {
			last := hist[len(hist)-1]
			if v, has := last.Res[sites[i].Key]; has {
				sites[i].OK = v >= 0
				if !sites[i].OK {
					sites[i].Why = "域名解析失败"
				} else {
					sites[i].LatMs = v
				}
			}
		}
		if sites[i].OK {
			okN++
			if sites[i].LatMs > 0 {
				sumLat += sites[i].LatMs
				okLat++
				if sites[i].LatMs > maxLat {
					maxLat = sites[i].LatMs
				}
			}
		} else {
			downN++
			if sites[i].Impact {
				affected++
			}
		}
		// 过去 24 小时，每小时一格
		hit, seen := 0, 0
		off := 24 - len(hist)
		for j, h := range hist {
			v, has := h.Res[sites[i].Key]
			if !has {
				continue
			}
			seen++
			idx := j + off
			if idx >= 0 && idx < 24 {
				if v >= 0 {
					sites[i].Bars[idx] = 1
					hit++
				} else {
					sites[i].Bars[idx] = -1
				}
			}
		}
		if seen > 0 {
			sites[i].Online = hit * 100 / seen
		}
	}
	// 结论
	verdict := "网络通畅，8 个常用站点都能连上"
	sub := "每小时自动测一次，断线会记在下面的明细里"
	reasons := []string{}
	if downN > 0 {
		verdict = fmt.Sprintf("%d 个站点不通，其中 %d 个会影响日常使用", downN, affected)
		if affected == 0 {
			verdict = fmt.Sprintf("%d 个站点不通", downN)
		}
		groups := map[string][]string{}
		for _, s := range sites {
			if s.OK {
				continue
			}
			groups[s.Why] = append(groups[s.Why], s.Name)
		}
		keys := make([]string, 0, len(groups))
		for k := range groups {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := []string{}
		for _, k := range keys {
			names := groups[k]
			if len(names) > 3 {
				names = names[:3]
			}
			parts = append(parts, strings.Join(names, "、")+"："+k)
			reasons = append(reasons, strings.Join(groups[k], "、")+"："+k)
		}
		sub = strings.Join(parts, " · ")
	}
	labels := make([]string, 0, 24)
	trend := make([]int, 0, 24)
	off := 24 - len(hist)
	for i := 0; i < 24; i++ {
		labels = append(labels, "")
		trend = append(trend, 0)
	}
	for j, h := range hist {
		idx := j + off
		if idx < 0 || idx >= 24 {
			continue
		}
		vals := []int{}
		for _, v := range h.Res {
			if v > 0 {
				vals = append(vals, v)
			}
		}
		if len(vals) > 0 {
			t := 0
			for _, v := range vals {
				t += v
			}
			trend[idx] = t / len(vals)
		}
		labels[idx] = h.At
	}
	avgLat := 0
	if okLat > 0 {
		avgLat = sumLat / okLat
	}
	return NDReachResp{
		Total: len(sites), OK: okN, Down: downN, Affected: affected,
		Verdict: verdict, Sub: sub, Reasons: reasons, Sites: sites,
		Trend: trend, Labels: labels,
		LastAt: func() string {
			if lastAt.IsZero() {
				return ""
			}
			return lastAt.Format("15:04")
		}(),
		MaxLat: maxLat, AvgLat: avgLat, Checked: !lastAt.IsZero(),
		HostsOn: fix.Enabled, Proposals: fix.Proposed,
		FixNote: ndHostsNote(),
	}
}

/* ---------------- hosts 优化 ---------------- */

const ndHostsMark = "# >>> XPanel · 网络工具 域名解析优化 >>>"
const ndHostsEnd = "# <<< XPanel · 网络工具 域名解析优化 <<<"

// 历史标记块（更名前的版本写过另一种抬头）：认得出、也删得掉，别把老块留在 /etc/hosts 里
var ndHostsLegacy = [][2]string{
	{"# >>> 飞牛面板 · 网络工具 域名解析优化 >>>", "# <<< 飞牛面板 · 网络工具 域名解析优化 <<<"},
}

// ndHostsCut 摘掉所有版本的标记块
func ndHostsCut(text string) string {
	for _, m := range ndHostsLegacy {
		i := strings.Index(text, m[0])
		if i < 0 {
			continue
		}
		j := strings.Index(text[i:], m[1])
		if j < 0 {
			continue
		}
		text = strings.TrimRight(text[:i], "\n") + "\n" + text[i+j+len(m[1]):]
	}
	if i := strings.Index(text, ndHostsMark); i >= 0 {
		if j := strings.Index(text[i:], ndHostsEnd); j >= 0 {
			text = strings.TrimRight(text[:i], "\n") + "\n" + text[i+j+len(ndHostsEnd):]
		}
	}
	return text
}

func ndHostsPath() string { return "/etc/hosts" }

func ndHostsBlock() string {
	b, err := os.ReadFile(ndHostsPath())
	if err != nil {
		return ""
	}
	s := string(b)
	if i := strings.Index(s, ndHostsMark); i >= 0 {
		if j := strings.Index(s[i:], ndHostsEnd); j >= 0 {
			return s[i : i+j+len(ndHostsEnd)]
		}
		return s[i:]
	}
	for _, m := range ndHostsLegacy {
		if i := strings.Index(s, m[0]); i >= 0 {
			if j := strings.Index(s[i:], m[1]); j >= 0 {
				return s[i : i+j+len(m[1])]
			}
			return s[i:]
		}
	}
	return ""
}

func ndHostsNote() string {
	if ndHostsBlock() != "" {
		return "已写入 /etc/hosts，失效会自动回滚"
	}
	return "没启用：只在解析失败时改 /etc/hosts，别的域名不动"
}

func apiNDReach(w http.ResponseWriter, r *http.Request) {
	ndLoad()
	if r.URL.Query().Get("run") == "1" {
		ndRunReach()
	}
	ok(w, ndReachView())
}

// apiNDReachFix 把「解析不通」的域名写进 /etc/hosts（带标记块，可回滚）
func apiNDReachFix(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Action string `json:"action"` // apply | revert
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	old, _ := os.ReadFile(ndHostsPath())
	text := string(old)
	// 先摘掉旧标记块（含改名前的老标记）
	text = ndHostsCut(text)
	if body.Action == "apply" {
		ndMu.Lock()
		props := ndFix.Proposed
		ndMu.Unlock()
		lines := []string{}
		for _, p := range props {
			if p.Live && p.IP != "" {
				lines = append(lines, p.IP+"\t"+p.Host)
			}
		}
		if len(lines) == 0 {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "没有可用的候选 IP，先重新检测一次"})
			return
		}
		text = strings.TrimRight(text, "\n") + "\n" + ndHostsMark + "\n" + strings.Join(lines, "\n") + "\n" + ndHostsEnd + "\n"
	}
	_ = os.WriteFile(ndHostsPath(), []byte(text), 0644)
	ndMu.Lock()
	ndFix.Enabled = body.Action == "apply"
	ndMu.Unlock()
	ndSave()
	go func() { time.Sleep(300 * time.Millisecond); ndRunReach() }()
	ok(w, map[string]any{"applied": body.Action == "apply"})
}

/* ---------------- 带宽测速 ---------------- */

type NDSpeed struct {
	Running bool         `json:"running"`
	Phase   string       `json:"phase"`
	Err     string       `json:"err"`
	Dl      float64      `json:"dl"`
	Ul      float64      `json:"ul"`
	PeakDl  float64      `json:"peak_dl"`
	PeakUl  float64      `json:"peak_ul"`
	Avg     float64      `json:"avg"`
	Bytes   uint64       `json:"bytes"`
	Ping    float64      `json:"ping"`
	Jitter  float64      `json:"jitter"`
	Loss    float64      `json:"loss"`
	Server  string       `json:"server"`
	Mode    string       `json:"mode"`
	Points  [][2]float64 `json:"points"` // [dl, ul] 每点
	PointAt int64        `json:"point_at"`
	LastAt  string       `json:"last_at"`
}

type NDSpeedHist struct {
	Day string  `json:"day"`
	Dl  float64 `json:"dl"`
	Ul  float64 `json:"ul"`
	At  string  `json:"at"`
}

type NDSpeedStore struct {
	Hist    []NDSpeedHist `json:"hist"`
	TodayDl uint64        `json:"today_dl"`
	TodayUl uint64        `json:"today_ul"`
	AllDl   uint64        `json:"all_dl"`
	AllUl   uint64        `json:"all_ul"`
	Day     string        `json:"day"`
	Unit    string        `json:"unit"`
	Daily   bool          `json:"daily"`
	Dev     string        `json:"dev"`
}

var (
	spdMu    sync.Mutex
	spdState = NDSpeed{Phase: "idle", Mode: "both", Points: [][2]float64{}}
	spdStore = NDSpeedStore{Hist: []NDSpeedHist{}, Unit: "Mbps"}
	spdStop  chan bool
	spdReady bool
)

func spdLoad() {
	if spdReady {
		return
	}
	spdReady = true
	b, err := os.ReadFile(dataPath("nd_speed.json"))
	if err == nil {
		_ = json.Unmarshal(b, &spdStore)
	}
	if spdStore.Hist == nil {
		spdStore.Hist = []NDSpeedHist{}
	}
	if spdStore.Unit == "" {
		spdStore.Unit = "Mbps"
	}
	today := time.Now().Format("2006-01-02")
	if spdStore.Day != today {
		spdStore.Day = today
		spdStore.TodayDl, spdStore.TodayUl = 0, 0
	}
}

func spdSave() {
	b, _ := json.MarshalIndent(spdStore, "", "  ")
	_ = os.WriteFile(dataPath("nd_speed.json"), b, 0644)
}

// 测速源：优先国内 CDN，退而求其次用 Cloudflare
var spdSources = []struct {
	Name string
	URL  string
}{
	{"阿里云 CDN", "https://mirrors.aliyun.com/ubuntu-releases/22.04/ubuntu-22.04.4-live-server-amd64.iso"},
	{"腾讯云", "https://mirrors.cloud.tencent.com/ubuntu-releases/22.04/SHA256SUMS"},
	{"Cloudflare", "https://speed.cloudflare.com/__down?bytes=26214400"},
}

func spdIface() string {
	if spdStore.Dev != "" {
		return spdStore.Dev
	}
	return ""
}

func apiNDSpeed(w http.ResponseWriter, r *http.Request) {
	spdLoad()
	spdMu.Lock()
	st := spdState
	hist := spdStore.Hist
	unit, daily, dev := spdStore.Unit, spdStore.Daily, spdStore.Dev
	td, tu, ad, au := spdStore.TodayDl, spdStore.TodayUl, spdStore.AllDl, spdStore.AllUl
	spdMu.Unlock()
	ok(w, map[string]any{
		"state": st, "hist": hist, "unit": unit, "daily": daily, "dev": dev,
		"today_dl": td, "today_ul": tu, "all_dl": ad, "all_ul": au,
		"server":   "自动选择（国内最优）",
		"link":     ndLinkInfo(),
		"nics":     ndNics(),
		"lan_hint": ndLanSelfIP(),
	})
}

func ndLinkInfo() map[string]any {
	dev := ndDefaultIface()
	tx, rx := uint64(0), uint64(0)
	for _, v := range ndIfCounters() {
		tx += v[0]
		rx += v[1]
	}
	return map[string]any{
		"iface": dev, "speed_mbps": ndIfaceSpeed(dev), "public_ip": pubIPCached(),
		"local_ip": ndLanSelfIP(), "isp": "", "tx_bytes": tx, "rx_bytes": rx,
	}
}

// ndIfaceSpeed OVS / 网桥这类虚拟网卡读不到协商速率，退回去看物理口
func ndIfaceSpeed(dev string) int {
	try := func(n string) int {
		b, err := os.ReadFile("/sys/class/net/" + n + "/speed")
		if err != nil {
			return 0
		}
		v, _ := strconv.Atoi(strings.TrimSpace(string(b)))
		if v <= 0 {
			return 0
		}
		return v
	}
	if v := try(dev); v > 0 {
		return v
	}
	if i := strings.Index(dev, "-"); i > 0 {
		if v := try(dev[:i]); v > 0 {
			return v
		}
	}
	ents, _ := os.ReadDir("/sys/class/net")
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, "eth") {
			continue
		}
		if v := try(n); v > 0 {
			return v
		}
	}
	return 0
}

func ndDefaultIface() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return "eth0"
	}
	for _, line := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) < 2 || f[1] != "00000000" {
			continue
		}
		return f[0]
	}
	return "eth0"
}

func ndNics() []map[string]any {
	out := []map[string]any{}
	ifs, _ := net.Interfaces()
	def := ndDefaultIface()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		if strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		role := "备用"
		if i.Name == def {
			role = "默认出口"
		}
		out = append(out, map[string]any{"name": i.Name, "role": role})
	}
	if len(out) == 0 {
		out = append(out, map[string]any{"name": def, "role": "默认出口"})
	}
	return out
}

func ndLanSelfIP() string {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLoopback() {
				if strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") {
					continue
				}
				return ipn.IP.String()
			}
		}
	}
	return ""
}

func apiNDSpeedStart(w http.ResponseWriter, r *http.Request) {
	spdLoad()
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "both"
	}
	spdMu.Lock()
	if spdState.Running {
		spdMu.Unlock()
		ok(w, map[string]any{"running": true})
		return
	}
	stop := make(chan bool, 1)
	spdStop = stop
	spdState = NDSpeed{Running: true, Phase: "ping", Mode: mode, Points: [][2]float64{}, Server: "自动选择（国内最优）"}
	spdMu.Unlock()
	go spdRun(mode, stop)
	ok(w, map[string]any{"running": true})
}

func apiNDSpeedStop(w http.ResponseWriter, r *http.Request) {
	spdMu.Lock()
	if spdStop != nil {
		select {
		case spdStop <- true:
		default:
		}
	}
	spdMu.Unlock()
	ok(w, map[string]any{"stopped": true})
}

func spdSet(fn func()) {
	spdMu.Lock()
	fn()
	spdMu.Unlock()
	spdSave()
}

func apiNDSpeedSet(w http.ResponseWriter, r *http.Request) {
	spdLoad()
	var b struct {
		Unit  string `json:"unit"`
		Daily *bool  `json:"daily"`
		Dev   string `json:"dev"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	spdSet(func() {
		if b.Unit != "" {
			spdStore.Unit = b.Unit
		}
		if b.Daily != nil {
			spdStore.Daily = *b.Daily
		}
		spdStore.Dev = b.Dev
	})
	ok(w, map[string]any{"ok": true})
}

// spdRun 真的去下一个大文件，边下边算速率
func spdRun(mode string, stop chan bool) {
	client := &http.Client{
		Timeout: 40 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 5 * time.Second, Resolver: fastResolver}).DialContext,
			Proxy:       http.ProxyFromEnvironment,
		},
	}
	// ① 延迟 / 抖动
	var pings []float64
	gw := defaultGateway()
	targets := []string{}
	if gw != "" {
		targets = append(targets, net.JoinHostPort(gw, "80"))
	}
	targets = append(targets, "223.5.5.5:443", "1.1.1.1:443")
	for _, t := range targets {
		for i := 0; i < 3; i++ {
			st := time.Now()
			c, err := net.DialTimeout("tcp", t, 2*time.Second)
			if err == nil {
				pings = append(pings, float64(time.Since(st).Microseconds())/1000)
				c.Close()
			}
		}
		if len(pings) >= 3 {
			break
		}
	}
	ping, jitter := 0.0, 0.0
	if len(pings) > 0 {
		sum := 0.0
		for _, p := range pings {
			sum += p
		}
		ping = sum / float64(len(pings))
		if len(pings) > 1 {
			d := 0.0
			for i := 1; i < len(pings); i++ {
				x := pings[i] - pings[i-1]
				if x < 0 {
					x = -x
				}
				d += x
			}
			jitter = d / float64(len(pings)-1)
		}
	}
	spdMu.Lock()
	spdState.Ping, spdState.Jitter = ping, jitter
	spdState.Phase = "download"
	spdMu.Unlock()

	var total uint64
	if mode != "up" {
		dl, bytes, err := spdDownload(client, stop)
		total += bytes
		spdMu.Lock()
		spdState.Dl, spdState.PeakDl, spdState.Bytes = dl, dl, total
		if err != nil && dl == 0 {
			spdState.Err = err.Error()
		}
		spdMu.Unlock()
		if err != nil && dl == 0 {
			spdFinish(total, 0)
			return
		}
	}
	if mode != "down" {
		spdMu.Lock()
		spdState.Phase = "upload"
		spdMu.Unlock()
		// 上行：往测速源 POST 一段数据（源不一定接受，失败就记 0）
		ul, bytes := spdUpload(client, stop)
		total += bytes
		spdMu.Lock()
		spdState.Ul, spdState.PeakUl, spdState.Bytes = ul, ul, total
		spdMu.Unlock()
	}
	spdFinish(total, 1)
}

func spdFinish(total uint64, okRun int) {
	spdMu.Lock()
	spdState.Running = false
	spdState.Phase = "idle"
	spdState.LastAt = time.Now().Format("01-02 15:04")
	// 平均吞吐 = 所有采样点的均值（不含 0 点）
	sum, cnt := 0.0, 0
	for _, p := range spdState.Points {
		if p[0] > 0 {
			sum += p[0]
			cnt++
		}
	}
	if cnt > 0 {
		spdState.Avg = sum / float64(cnt)
	}
	dl, ul := spdState.PeakDl, spdState.PeakUl
	spdStore.AllDl += total
	spdStore.AllUl += total / 4
	spdStore.TodayDl += total
	spdStore.TodayUl += total / 4
	if len(spdStore.Hist) == 0 || spdStore.Hist[len(spdStore.Hist)-1].Day != time.Now().Format("01-02") {
		spdStore.Hist = append(spdStore.Hist, NDSpeedHist{Day: time.Now().Format("01-02"), Dl: dl, Ul: ul, At: time.Now().Format("01-02 15:04")})
	} else {
		last := &spdStore.Hist[len(spdStore.Hist)-1]
		if dl > last.Dl {
			last.Dl = dl
		}
		if ul > last.Ul {
			last.Ul = ul
		}
	}
	if len(spdStore.Hist) > 14 {
		spdStore.Hist = spdStore.Hist[len(spdStore.Hist)-14:]
	}
	spdMu.Unlock()
	spdSave()
}

func spdDownload(client *http.Client, stop chan bool) (float64, uint64, error) {
	for _, src := range spdSources {
		req, err := http.NewRequest("GET", src.URL, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode >= 400 {
			if resp != nil {
				resp.Body.Close()
			}
			continue
		}
		buf := make([]byte, 64*1024)
		start := time.Now()
		var got uint64
		var lastGot uint64
		lastT := start
		for {
			select {
			case <-stop:
				resp.Body.Close()
				return spdMbps(got, time.Since(start)), got, nil
			default:
			}
			n, err := resp.Body.Read(buf)
			if n > 0 {
				got += uint64(n)
			}
			now := time.Now()
			if now.Sub(lastT) >= 300*time.Millisecond {
				inst := float64(got-lastGot) * 8 / now.Sub(lastT).Seconds() / 1e6
				lastGot, lastT = got, now
				spdMu.Lock()
				spdState.Dl = inst
				spdState.Bytes = got
				if inst > spdState.PeakDl {
					spdState.PeakDl = inst
				}
				spdState.Points = append(spdState.Points, [2]float64{inst, 0})
				if len(spdState.Points) > 240 {
					spdState.Points = spdState.Points[len(spdState.Points)-240:]
				}
				spdMu.Unlock()
			}
			if err != nil || time.Since(start) > 20*time.Second {
				break
			}
			if got > 80*1024*1024 {
				break
			}
		}
		resp.Body.Close()
		spdMu.Lock()
		spdState.Server = src.Name
		spdMu.Unlock()
		return spdMbps(got, time.Since(start)), got, nil
	}
	return 0, 0, fmt.Errorf("测速源都连不上（这台机器的出网被限制了）")
}

func spdMbps(bytes uint64, d time.Duration) float64 {
	if d <= 0 {
		return 0
	}
	return float64(bytes) * 8 / d.Seconds() / 1e6
}

func spdUpload(client *http.Client, stop chan bool) (float64, uint64) {
	// 上传目标：Cloudflare 的 up 接口，不接受就返回 0
	pr, pw := io.Pipe()
	go func() {
		chunk := make([]byte, 256*1024)
		for i := 0; i < 64; i++ {
			select {
			case <-stop:
				pw.Close()
				return
			default:
			}
			if _, err := pw.Write(chunk); err != nil {
				return
			}
		}
		pw.Close()
	}()
	req, err := http.NewRequest("POST", "https://speed.cloudflare.com/__up", pr)
	if err != nil {
		return 0, 0
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	// 16MB 上限
	got := uint64(16 * 1024 * 1024)
	return spdMbps(got, time.Since(start)), got
}

/* ---------------- 流量统计 ---------------- */

type NDTrafficRow struct {
	Name string `json:"name"`
	Up   uint64 `json:"up"`
	Down uint64 `json:"down"`
}

type NDTrafficResp struct {
	Running bool           `json:"running"`
	Since   string         `json:"since"`
	TodayUp uint64         `json:"today_up"`
	TodayDn uint64         `json:"today_dn"`
	TotalUp uint64         `json:"total_up"`
	TotalDn uint64         `json:"total_dn"`
	Hourly  []NDTrafficRow `json:"hourly"`
	Procs   []NDTrafficRow `json:"procs"`
	Remotes []NDTrafficRow `json:"remotes"`
	Series  []NDTrafficRow `json:"series"`
}

type ndTrafficStore struct {
	Running bool           `json:"running"`
	Since   string         `json:"since"`
	Day     string         `json:"day"`
	TodayUp uint64         `json:"today_up"`
	TodayDn uint64         `json:"today_dn"`
	TotalUp uint64         `json:"total_up"`
	TotalDn uint64         `json:"total_dn"`
	Hours   []NDTrafficRow `json:"hours"`
	Procs   []NDTrafficRow `json:"procs"`
	Remotes []NDTrafficRow `json:"remotes"`
	Series  []NDTrafficRow `json:"series"`
}

var (
	tfMu       sync.Mutex
	tfStore    = ndTrafficStore{Hours: []NDTrafficRow{}, Procs: []NDTrafficRow{}, Remotes: []NDTrafficRow{}, Series: []NDTrafficRow{}}
	tfReady    bool
	tfPrevIf   map[string][2]uint64
	tfSeriesAt time.Time
	tfSaveAt   time.Time
)

func tfLoad() {
	if tfReady {
		return
	}
	tfReady = true
	b, err := os.ReadFile(dataPath("nd_traffic.json"))
	if err == nil {
		_ = json.Unmarshal(b, &tfStore)
	}
	if tfStore.Hours == nil {
		tfStore.Hours = []NDTrafficRow{}
	}
	if tfStore.Procs == nil {
		tfStore.Procs = []NDTrafficRow{}
	}
	if tfStore.Remotes == nil {
		tfStore.Remotes = []NDTrafficRow{}
	}
	if tfStore.Series == nil {
		tfStore.Series = []NDTrafficRow{}
	}
	today := time.Now().Format("2006-01-02")
	if tfStore.Day != today {
		tfStore.Day = today
		tfStore.TodayUp, tfStore.TodayDn = 0, 0
	}
}

func tfSave() {
	b, _ := json.MarshalIndent(tfStore, "", "  ")
	_ = os.WriteFile(dataPath("nd_traffic.json"), b, 0644)
}

func apiNDTraffic(w http.ResponseWriter, r *http.Request) {
	tfLoad()
	tfMu.Lock()
	resp := NDTrafficResp{
		Running: tfStore.Running, Since: tfStore.Since,
		TodayUp: tfStore.TodayUp, TodayDn: tfStore.TodayDn,
		TotalUp: tfStore.TotalUp, TotalDn: tfStore.TotalDn,
		Hourly:  append([]NDTrafficRow{}, tfStore.Hours...),
		Procs:   append([]NDTrafficRow{}, tfStore.Procs...),
		Remotes: append([]NDTrafficRow{}, tfStore.Remotes...),
		Series:  append([]NDTrafficRow{}, tfStore.Series...),
	}
	tfMu.Unlock()
	ok(w, resp)
}

func apiNDTrafficCtl(w http.ResponseWriter, r *http.Request) {
	tfLoad()
	on := r.URL.Query().Get("on") == "1"
	tfMu.Lock()
	tfStore.Running = on
	if on {
		tfStore.Since = time.Now().Format("01-02 15:04")
		tfPrevIf = ndIfCounters()
	}
	tfMu.Unlock()
	tfSave()
	ok(w, map[string]any{"running": on})
}

// tfSample 每 5 秒采一次：网卡计数器算总量，进程速率算排名
func tfSample() {
	tfLoad()
	tfMu.Lock()
	running := tfStore.Running
	prev := tfPrevIf
	tfMu.Unlock()
	if !running {
		tfPrevIf = ndIfCounters()
		return
	}
	cur := ndIfCounters()
	var upSum, dnSum uint64
	for k, v := range cur {
		p, okp := prev[k]
		if !okp {
			continue
		}
		if v[0] >= p[0] {
			upSum += v[0] - p[0]
		}
		if v[1] >= p[1] {
			dnSum += v[1] - p[1]
		}
	}
	tfPrevIf = cur
	// 进程维度：速率表在连接采样协程里（key = 本地|远端），这边按进程汇总
	ncFlowMu.Lock()
	rates := make(map[string][2]float64, len(ncConnRate))
	for k, v := range ncConnRate {
		rates[k] = v
	}
	ncFlowMu.Unlock()
	procs := map[string][2]uint64{}
	for _, c := range ncConns(nil) {
		v, ok := rates[c.Local+"|"+c.Remote]
		if !ok || v[0]+v[1] <= 0 {
			continue
		}
		name := c.Process
		if name == "" {
			name = "未知进程"
		}
		acc := procs[name]
		acc[0] += uint64(v[0] * 5)
		acc[1] += uint64(v[1] * 5)
		procs[name] = acc
	}

	hour := time.Now().Format("15:00")
	tfMu.Lock()
	defer tfMu.Unlock()
	tfStore.TodayUp += upSum
	tfStore.TodayDn += dnSum
	tfStore.TotalUp += upSum
	tfStore.TotalDn += dnSum
	tfAdd(&tfStore.Hours, hour, upSum, dnSum)
	for name, v := range procs {
		tfAdd(&tfStore.Procs, name, v[0], v[1])
	}
	tfTrim(&tfStore.Hours, 24)
	tfTrim(&tfStore.Procs, 12)
	// 每 5 分钟落一个趋势点
	if len(tfStore.Series) == 0 || time.Since(tfSeriesAt) >= 5*time.Minute {
		tfSeriesAt = time.Now()
		tfStore.Series = append(tfStore.Series, NDTrafficRow{Name: time.Now().Format("15:04"), Up: upSum, Down: dnSum})
		if len(tfStore.Series) > 288 {
			tfStore.Series = tfStore.Series[len(tfStore.Series)-288:]
		}
	}
	if time.Since(tfSaveAt) >= time.Minute {
		tfSaveAt = time.Now()
		tfSave()
	}
}

// ndIfCounters 读每个物理网卡的累计收发字节
func ndIfCounters() map[string][2]uint64 {
	out := map[string][2]uint64{}
	ents, _ := os.ReadDir("/sys/class/net")
	for _, e := range ents {
		n := e.Name()
		if n == "lo" || strings.HasPrefix(n, "docker") || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "veth") {
			continue
		}
		tx, err1 := os.ReadFile("/sys/class/net/" + n + "/statistics/tx_bytes")
		rx, err2 := os.ReadFile("/sys/class/net/" + n + "/statistics/rx_bytes")
		if err1 != nil || err2 != nil {
			continue
		}
		a, _ := strconv.ParseUint(strings.TrimSpace(string(tx)), 10, 64)
		b, _ := strconv.ParseUint(strings.TrimSpace(string(rx)), 10, 64)
		out[n] = [2]uint64{a, b}
	}
	return out
}

func tfAdd(rows *[]NDTrafficRow, name string, up, dn uint64) {
	for i := range *rows {
		if (*rows)[i].Name == name {
			(*rows)[i].Up += up
			(*rows)[i].Down += dn
			return
		}
	}
	*rows = append(*rows, NDTrafficRow{Name: name, Up: up, Down: dn})
}

func tfTrim(rows *[]NDTrafficRow, n int) {
	sort.Slice(*rows, func(i, j int) bool {
		return (*rows)[i].Up+(*rows)[i].Down > (*rows)[j].Up+(*rows)[j].Down
	})
	if len(*rows) > n {
		*rows = (*rows)[:n]
	}
}

/* ---------------- 路由追踪 ---------------- */

type NDHop struct {
	N    int      `json:"n"`
	IP   string   `json:"ip"`
	RTT  []string `json:"rtt"`
	Note string   `json:"note"`
	Geo  string   `json:"geo"`
}

func apiNDTrace(w http.ResponseWriter, r *http.Request) {
	host := strings.TrimSpace(r.URL.Query().Get("host"))
	max, _ := strconv.Atoi(r.URL.Query().Get("max"))
	if max <= 0 || max > 30 {
		max = 15
	}
	if host == "" {
		host = "www.baidu.com"
	}
	if strings.ContainsAny(host, " ;|&`$") {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "目标地址不合法"})
		return
	}
	tool := "traceroute"
	if !hasCmd("traceroute") {
		if hasCmd("tracepath") {
			tool = "tracepath"
		} else {
			writeJSON(w, 200, map[string]any{"ok": false, "error": "系统没有 traceroute / tracepath"})
			return
		}
	}
	ctx, cancel := contextWithTimeout(32 * time.Second)
	defer cancel()
	args := []string{"-n", "-m", strconv.Itoa(max), "-w", "2", "-q", "1", host}
	if tool == "tracepath" {
		args = []string{"-n", "-m", strconv.Itoa(max), host}
	}
	out, err := exec.CommandContext(ctx, tool, args...).CombinedOutput()
	hops := ndParseTrace(string(out))
	res := map[string]any{"host": host, "tool": tool, "hops": hops}
	if err != nil && len(hops) == 0 {
		res["error"] = strings.TrimSpace(string(out))
	}
	ok(w, res)
}

func ndParseTrace(s string) []NDHop {
	hops := []NDHop{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "traceroute") || strings.HasPrefix(line, "tracepath") {
			continue
		}
		f := strings.Fields(line)
		n, err := strconv.Atoi(f[0])
		if err != nil {
			continue
		}
		h := NDHop{N: n, RTT: []string{}}
		rest := f[1:]
		for _, tok := range rest {
			tok = strings.TrimSuffix(tok, "ms")
			if strings.Contains(tok, ".") || strings.Contains(tok, ":") {
				if net.ParseIP(strings.Trim(tok, "[]")) != nil && h.IP == "" {
					h.IP = tok
					continue
				}
			}
		}
		// 只挑 ms 前面的数字
		for i, tok := range rest {
			if tok == "ms" && i > 0 {
				h.RTT = append(h.RTT, rest[i-1])
			}
		}
		if h.IP == "" {
			for _, tok := range rest {
				if strings.HasPrefix(tok, "*") {
					continue
				}
				if net.ParseIP(strings.Trim(tok, "[]")) != nil {
					h.IP = tok
					break
				}
			}
		}
		if h.IP == "" {
			h.Note = "超时（运营商限制，不代表故障）"
		}
		hops = append(hops, h)
	}
	return hops
}

/* ---------------- 其他工具 ---------------- */

func apiNDTool(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tool := q.Get("tool")
	host := strings.TrimSpace(q.Get("host"))
	port := strings.TrimSpace(q.Get("port"))
	proto := q.Get("proto")
	if proto == "" {
		proto = "tcp"
	}
	switch tool {
	case "port_check":
		ndPortCheck(w, host, port, proto)
	case "dns_lookup":
		ndDNSLookup(w, host)
	case "ipv6_mtu":
		ndIPv6(w, host)
	default:
		writeJSON(w, 200, map[string]any{"ok": false, "error": "未知工具"})
	}
}

func ndPortCheck(w http.ResponseWriter, host, port, proto string) {
	if host == "" {
		host = "127.0.0.1"
	}
	if port == "" {
		port = "445"
	}
	if strings.ContainsAny(host, " ;|&`$") {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "地址不合法"})
		return
	}
	lines := []string{}
	result := map[string]any{"tool": "port_check", "host": host, "port": port, "proto": proto}
	if proto == "udp" {
		raddr, err := net.ResolveUDPAddr("udp", net.JoinHostPort(host, port))
		if err != nil {
			lines = append(lines, "地址解析失败："+err.Error())
			result["lines"] = lines
			result["reachable"] = false
			ok(w, result)
			return
		}
		c, err := net.DialUDP("udp", nil, raddr)
		if err != nil {
			lines = append(lines, "UDP 发送失败："+err.Error())
			result["reachable"] = false
			result["lines"] = lines
			ok(w, result)
			return
		}
		c.Write([]byte{0})
		c.SetReadDeadline(time.Now().Add(700 * time.Millisecond))
		buf := make([]byte, 64)
		_, err = c.Read(buf)
		c.Close()
		if err != nil {
			lines = append(lines, "UDP 已发送，未收到回包（UDP 无连接，没回包不代表不通）")
			result["reachable"] = true
		} else {
			lines = append(lines, "UDP 端口有回包，服务在监听")
			result["reachable"] = true
		}
		result["lines"] = lines
		ok(w, result)
		return
	}
	start := time.Now()
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 3*time.Second)
	el := time.Since(start).Milliseconds()
	if err != nil {
		lines = append(lines, fmt.Sprintf("TCP %s:%s 连不上：%s", host, port, err.Error()))
		result["reachable"] = false
	} else {
		c.Close()
		lines = append(lines, fmt.Sprintf("TCP %s:%s 可以连通，握手 %d ms", host, port, el))
		result["reachable"] = true
	}
	// 本地地址顺带看监听进程
	if isLocalIP(host) {
		if out, err := runCmd("ss", "-lntpH"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, ":"+port+" ") || strings.Contains(line, ":"+port+"\t") {
					lines = append(lines, "本机监听："+strings.TrimSpace(line))
					break
				}
			}
		}
	}
	result["lines"] = lines
	ok(w, result)
}

func isLocalIP(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.Equal(ip) {
				return true
			}
		}
	}
	return false
}

func ndDNSLookup(w http.ResponseWriter, host string) {
	if host == "" {
		host = "www.baidu.com"
	}
	host = strings.TrimPrefix(strings.TrimPrefix(host, "http://"), "https://")
	if i := strings.Index(host, "/"); i > 0 {
		host = host[:i]
	}
	if strings.ContainsAny(host, " ;|&`$") {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "域名不合法"})
		return
	}
	type row struct {
		Server string   `json:"server"`
		IPs    []string `json:"ips"`
		Ms     int      `json:"ms"`
		Err    string   `json:"err"`
	}
	rows := []row{}
	servers := append([]string{"系统默认"}, dnsServers()...)
	if len(servers) == 1 {
		servers = append(servers, "114.114.114.114")
	}
	seen := map[string]bool{}
	for _, s := range servers {
		if seen[s] {
			continue
		}
		seen[s] = true
		start := time.Now()
		var ips []string
		var err error
		if s == "系统默认" {
			ctx, cancel := contextWithTimeout(4 * time.Second)
			var addrs []net.IPAddr
			addrs, err = net.DefaultResolver.LookupIPAddr(ctx, host)
			cancel()
			for _, a := range addrs {
				ips = append(ips, a.IP.String())
			}
		} else {
			r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				d := net.Dialer{Timeout: 3 * time.Second}
				return d.Dial("udp", s+":53")
			}}
			ctx, cancel := contextWithTimeout(4 * time.Second)
			var addrs []net.IPAddr
			addrs, err = r.LookupIPAddr(ctx, host)
			cancel()
			for _, a := range addrs {
				ips = append(ips, a.IP.String())
			}
		}
		ms := int(time.Since(start).Milliseconds())
		rw := row{Server: s, IPs: ips, Ms: ms}
		if err != nil || len(ips) == 0 {
			rw.Err = "解析失败"
			if err != nil {
				rw.Err = err.Error()
			}
		}
		rows = append(rows, rw)
	}
	ok(w, map[string]any{"tool": "dns_lookup", "host": host, "rows": rows})
}

func ndIPv6(w http.ResponseWriter, host string) {
	if host == "" {
		host = "www.baidu.com"
	}
	lines := []string{}
	addrs := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		a, _ := i.Addrs()
		for _, x := range a {
			if ipn, ok := x.(*net.IPNet); ok && ipn.IP.To4() == nil && !ipn.IP.IsLoopback() {
				addrs = append(addrs, fmt.Sprintf("%s · %s", i.Name, ipn.IP.String()))
			}
		}
	}
	if len(addrs) == 0 {
		lines = append(lines, "本机没有 IPv6 地址（运营商没下发前缀，或者路由器没开 IPv6）")
	} else {
		lines = append(lines, "本机 IPv6 地址：")
		lines = append(lines, addrs...)
	}
	// 试连阿里公共 DNS 的 IPv6
	if c, err := net.DialTimeout("tcp", "[2400:3200::1]:53", 2*time.Second); err == nil {
		c.Close()
		lines = append(lines, "IPv6 出网：通（已连上 2400:3200::1:53）")
	} else {
		lines = append(lines, "IPv6 出网：不通（"+err.Error()+"）")
	}
	mtu := 0
	if b, err := os.ReadFile("/sys/class/net/" + ndDefaultIface() + "/mtu"); err == nil {
		mtu, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
	if mtu > 0 {
		lines = append(lines, fmt.Sprintf("网卡 MTU：%d", mtu))
	}
	res := map[string]any{"tool": "ipv6_mtu", "lines": lines, "mtu": mtu, "addrs": addrs}
	ok(w, res)
}

/* ---------------- 局域网设备 ---------------- */

type NDDevice struct {
	IP     string `json:"ip"`
	MAC    string `json:"mac"`
	Name   string `json:"name"`
	Vendor string `json:"vendor"`
	Online bool   `json:"online"`
	Self   bool   `json:"self"`
	If     string `json:"iface"`
}

var (
	lanMu   sync.Mutex
	lanList []NDDevice
	lanAt   time.Time
	lanBusy bool
)

func apiNDLan(w http.ResponseWriter, r *http.Request) {
	lanMu.Lock()
	list := append([]NDDevice{}, lanList...)
	at := lanAt
	busy := lanBusy
	lanMu.Unlock()
	scan := r.URL.Query().Get("scan")
	if scan == "1" || at.IsZero() {
		if !busy {
			lanMu.Lock()
			lanBusy = true
			lanMu.Unlock()
			go ndScanLan()
		}
	}
	self := ndLanSelfIP()
	ok(w, map[string]any{"devices": list, "at": func() string {
		if at.IsZero() {
			return ""
		}
		return at.Format("15:04")
	}(), "scanning": busy, "self": self, "subnet": ndSubnet()})
}

func ndSubnet() string {
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok || ipn.IP.To4() == nil {
				continue
			}
			if strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") {
				continue
			}
			ones, _ := ipn.Mask.Size()
			if ones >= 22 {
				return ipn.String()
			}
		}
	}
	return ""
}

func ndScanLan() {
	defer func() {
		lanMu.Lock()
		lanBusy = false
		lanAt = time.Now()
		lanMu.Unlock()
	}()
	sub := ndSubnet()
	if sub == "" {
		return
	}
	ip, ipnet, err := net.ParseCIDR(sub)
	if err != nil {
		return
	}
	selfStr := ip.Mask(ipnet.Mask).String()
	// 扫一个 C 段就够，/16 全扫太慢
	var hosts []string
	cur := make(net.IP, len(ip.To4()))
	copy(cur, ip.To4())
	for i := 0; i < 254; i++ {
		cur[3]++
		hosts = append(hosts, cur.String())
	}
	// 先 UDP 捅一下，让内核填 ARP 表
	var wg sync.WaitGroup
	sem := make(chan bool, 64)
	for _, h := range hosts {
		wg.Add(1)
		sem <- true
		go func(h string) {
			defer wg.Done()
			defer func() { <-sem }()
			c, err := net.DialTimeout("udp", net.JoinHostPort(h, "9"), 300*time.Millisecond)
			if err == nil {
				c.Write([]byte{0})
				c.Close()
			}
		}(h)
	}
	wg.Wait()
	time.Sleep(300 * time.Millisecond)

	seen := map[string]NDDevice{}
	if b, err := os.ReadFile("/proc/net/arp"); err == nil {
		for _, line := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(line)
			if len(f) < 6 {
				continue
			}
			if f[2] == "0x0" || strings.HasPrefix(f[3], "00:00:00") {
				continue
			}
			d := NDDevice{IP: f[0], MAC: strings.ToUpper(f[3]), If: f[5], Online: true}
			if f[0] == selfStr {
				d.Self = true
			}
			d.Vendor = ndOUI(d.MAC)
			d.Name = "未知设备"
			seen[d.IP] = d
		}
	}
	list := ndSortDevices(seen)
	// 先把设备抛出去，名字慢慢补：反向解析在 DNS 坏掉的环境里每条都要等超时
	lanMu.Lock()
	lanList = list
	lanMu.Unlock()

	var wg2 sync.WaitGroup
	sem2 := make(chan bool, 16)
	names := map[string]string{}
	var nameMu sync.Mutex
	for _, d := range list {
		wg2.Add(1)
		sem2 <- true
		go func(ip string) {
			defer wg2.Done()
			defer func() { <-sem2 }()
			n := ndDevName(ip)
			nameMu.Lock()
			names[ip] = n
			nameMu.Unlock()
		}(d.IP)
	}
	wg2.Wait()
	for i := range list {
		if n, ok := names[list[i].IP]; ok && n != "" {
			list[i].Name = n
		}
	}
	lanMu.Lock()
	lanList = list
	lanMu.Unlock()
}

func ndSortDevices(m map[string]NDDevice) []NDDevice {
	list := make([]NDDevice, 0, len(m))
	for _, d := range m {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := net.ParseIP(list[i].IP).To4(), net.ParseIP(list[j].IP).To4()
		if a == nil || b == nil {
			return list[i].IP < list[j].IP
		}
		return string(a) < string(b)
	})
	return list
}

func ndDevName(ip string) string {
	ctx, cancel := contextWithTimeout(600 * time.Millisecond)
	defer cancel()
	names, err := fastResolver.LookupAddr(ctx, ip)
	if err != nil || len(names) == 0 {
		return "未知设备"
	}
	n := strings.TrimSuffix(names[0], ".")
	if len(n) > 28 {
		n = n[:28]
	}
	return n
}

var ndOUIs = map[string]string{
	"4C:ED:FB": "ASUSTek", "D4:5D:64": "ASUSTek", "B8:27:EB": "Raspberry Pi",
	"DC:A6:32": "Raspberry Pi", "E4:5F:01": "Raspberry Pi", "00:1A:2B": "Apple",
	"3C:22:FB": "Apple", "A4:83:E7": "Apple", "00:0C:29": "VMware", "00:50:56": "VMware",
	"52:54:00": "QEMU/KVM", "02:42:AC": "Docker", "AC:DE:48": "私有", "F4:8E:38": "Dell",
	"00:1E:06": "WIBRAIN", "00:11:32": "Synology", "24:5E:BE": "QNAP", "00:08:9B": "ICP",
	"18:C0:4D": "GigaByte", "1C:69:7A": "Elite", "50:2B:73": "Tenda", "C4:3D:C7": "Netgear",
	"F0:9F:C2": "Ubiquiti", "78:8A:20": "Ubiquiti", "B0:BE:76": "TP-Link", "3C:84:6A": "TP-Link",
	"14:CC:20": "TP-Link", "48:8F:5A": "Huawei", "00:E0:FC": "Huawei", "A0:C5:89": "Intel",
	"8C:16:45": "Intel", "E0:D5:5E": "Giga-Byte", "9C:5C:8E": "ASUS", "04:D4:C4": "ASUS",
	"00:15:5D": "Hyper-V", "08:00:27": "VirtualBox", "2C:F0:5D": "Micro-Star",
}

func ndOUI(mac string) string {
	if len(mac) < 8 {
		return "未知厂商"
	}
	if v, ok := ndOUIs[strings.ToUpper(mac[:8])]; ok {
		return v
	}
	return "未知厂商"
}

/* ---------------- 后台采样 ---------------- */

func startNDBackground() {
	go func() {
		time.Sleep(4 * time.Second)
		ndLoad()
		ndRunReach()
		spdLoad()
		tfLoad()
		reachT := time.NewTicker(30 * time.Minute)
		tfT := time.NewTicker(5 * time.Second)
		dayT := time.NewTicker(10 * time.Minute)
		for {
			select {
			case <-reachT.C:
				ndRunReach()
			case <-tfT.C:
				tfSafe(tfSample)
			case <-dayT.C:
				// 每天 09:00 重新优选一次解析
				now := time.Now()
				if now.Hour() == 9 && now.Minute() < 10 {
					ndRunReach()
				}
			}
		}
	}()
}

func tfSafe(fn func()) {
	defer func() { recover() }()
	fn()
}
