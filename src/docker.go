package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Docker 命令行在 ARM 上很慢（docker info / system df 各要 1~2 秒），
// 而首页 5 秒轮询一次概览，全部实时执行会拖到 7 秒以上。
// 这里对"变化不频繁"的结果做短 TTL 缓存，写操作后再主动失效。
var (
	dkAvailMu  sync.Mutex
	dkAvailAt  time.Time
	dkAvailVal bool

	dkDiskMu  sync.Mutex
	dkDiskAt  time.Time
	dkDiskVal map[string]any

	dkSumMu  sync.Mutex
	dkSumAt  time.Time
	dkSumVal DockerSummary

	dkPageMu  sync.Mutex
	dkPageAt  time.Time
	dkPageVal map[string]any
)

// invalidateDockerCache 在启停容器、清理镜像等写操作后调用。
func invalidateDockerCache() {
	dkDiskMu.Lock()
	dkDiskAt = time.Time{}
	dkDiskMu.Unlock()
	dkSumMu.Lock()
	dkSumAt = time.Time{}
	dkSumMu.Unlock()
	dkPageMu.Lock()
	dkPageAt = time.Time{}
	dkPageMu.Unlock()
}

// cnStatus 把 docker 的英文状态（Up 33 hours / Exited (0) 2 days ago）译成中文。
func cnStatus(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	rep := [][2]string{
		{"Less than a second", "不到 1 秒"},
		{"About a minute", "约 1 分钟"},
		{"About an hour", "约 1 小时"},
		{" seconds", " 秒"}, {" second", " 秒"},
		{" minutes", " 分钟"}, {" minute", " 分钟"},
		{" hours", " 小时"}, {" hour", " 小时"},
		{" days", " 天"}, {" day", " 天"},
		{" weeks", " 周"}, {" week", " 周"},
		{" months", " 个月"}, {" month", " 个月"},
		{" years", " 年"}, {" year", " 年"},
		{"About ", "约 "},
		{" ago", "前"},
	}
	for _, r := range rep {
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	if strings.HasPrefix(s, "Up ") {
		s = "已运行 " + strings.TrimPrefix(s, "Up ")
	}
	if strings.HasPrefix(s, "Exited (") {
		if i := strings.Index(s, ") "); i > 0 {
			s = "已停止 · " + s[i+2:]
		} else {
			s = "已停止"
		}
	}
	if s == "Created" {
		s = "已创建"
	}
	if strings.HasPrefix(s, "Restarting") {
		s = "重启中"
	}
	if strings.HasPrefix(s, "Paused") {
		s = "已暂停"
	}
	return s
}

type Container struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Image   string `json:"image"`
	State   string `json:"state"`
	Status  string `json:"status"`
	Ports   string `json:"ports"`
	Created string `json:"created"`
	Project string `json:"project"`
	Uptime  string `json:"uptime"`
	CPU     string `json:"cpu"`
	Mem     string `json:"mem"`
	// 只在服务端用来算编排项目，不下发前端
	Labels string `json:"-"`
}

type DockerSummary struct {
	Running      int    `json:"running"`
	Total        int    `json:"total"`
	Projects     int    `json:"projects"`
	Images       int    `json:"images"`
	Updates      int    `json:"updates"`
	ImgText      string `json:"img_text"`
	BuildText    string `json:"build_text"`
	CtrText      string `json:"ctr_text"`
	ImgReclaim   string `json:"img_reclaim"`
	BuildReclaim string `json:"build_reclaim"`
	DataCount    string `json:"data_count"`
}

func dockerAvailable() bool {
	if _, err := exec.LookPath("docker"); err != nil {
		return false
	}
	dkAvailMu.Lock()
	defer dkAvailMu.Unlock()
	if time.Since(dkAvailAt) < 30*time.Second {
		return dkAvailVal
	}
	dkAvailVal = exec.Command("docker", "info", "--format", "{{.ServerVersion}}").Run() == nil
	dkAvailAt = time.Now()
	return dkAvailVal
}

func dockerContainers() []Container {
	if !dockerAvailable() {
		return nil
	}
	out, err := exec.Command("docker", "ps", "-a", "--format", "{{json .}}").Output()
	if err != nil {
		return nil
	}
	var rows []Container
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		c := Container{
			ID:      short(m["ID"]),
			Name:    m["Names"],
			Image:   m["Image"],
			State:   m["State"],
			Status:  cnStatus(m["Status"]),
			Ports:   m["Ports"],
			Created: m["RunningFor"],
			Project: m["Label"],
			Labels:  m["Labels"],
		}
		if c.State == "running" {
			c.Uptime = c.Status
		}
		rows = append(rows, c)
	}
	// 编排项目从同一次 docker ps 的 Labels 里取，不再多跑一条命令
	// （这台机器 docker ps 要 2 秒，多跑一次就是 2 秒）
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	return rows
}

// projectOf 从 Labels（"k=v,k2=v2"）里取出 compose 项目名
func projectOf(labels string) string {
	for _, kv := range strings.Split(labels, ",") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(kv), "com.docker.compose.project="); ok {
			return v
		}
	}
	return ""
}

func short(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func dockerImages() []map[string]any {
	if !dockerAvailable() {
		return nil
	}
	out, err := exec.Command("docker", "images", "--format", "{{json .}}").Output()
	if err != nil {
		return nil
	}
	var rows []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) != nil {
			continue
		}
		rows = append(rows, map[string]any{
			"repo":     m["Repository"],
			"tag":      m["Tag"],
			"id":       short(m["ID"]),
			"size":     m["Size"],
			"created":  m["CreatedSince"],
			"dangling": m["Repository"] == "<none>",
		})
	}
	return rows
}

func dockerDisk() map[string]any {
	dkDiskMu.Lock()
	if time.Since(dkDiskAt) < 15*time.Second && dkDiskVal != nil {
		v := dkDiskVal
		dkDiskMu.Unlock()
		return v
	}
	dkDiskMu.Unlock()
	res := map[string]any{}
	if dockerAvailable() {
		if out, err := exec.Command("docker", "system", "df", "--format", "{{json .}}").Output(); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if strings.TrimSpace(line) == "" {
					continue
				}
				var m map[string]string
				if json.Unmarshal([]byte(line), &m) != nil {
					continue
				}
				key := strings.ToLower(m["Type"])
				res[key] = map[string]any{
					"total":   m["TotalCount"],
					"active":  m["Active"],
					"size":    m["Size"],
					"reclaim": m["Reclaimable"],
				}
			}
		}
	}
	dkDiskMu.Lock()
	dkDiskVal, dkDiskAt = res, time.Now()
	dkDiskMu.Unlock()
	return res
}

// dockerSummary 只返回后台算好的快照，任何请求都不会阻塞。
// 首次调用若还没算出来，返回空结构，前端下一轮轮询就会补上。
func dockerSummary() DockerSummary {
	dkSumMu.Lock()
	v := dkSumVal
	dkSumMu.Unlock()
	return v
}

func refreshDockerSummary() {
	v := buildDockerSummary()
	dkSumMu.Lock()
	dkSumVal, dkSumAt = v, time.Now()
	dkSumMu.Unlock()
}

// startDockerSampler 后台每 10 秒刷新一次 Docker 概览。
// docker ps / system df 在这台 ARM 机器上各要 2 秒，放在请求里必然卡首页。
func startDockerSampler() {
	go func() {
		refreshDockerSummary()
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for range t.C {
			refreshDockerSummary()
		}
	}()
}

func buildDockerSummary() DockerSummary {
	// docker ps / docker system df 各要 2 秒，串起来就是 4 秒；并发跑压到 2 秒
	var cs []Container
	var df map[string]any
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); cs = dockerContainers() }()
	go func() { defer wg.Done(); df = dockerDisk() }()
	wg.Wait()

	s := DockerSummary{Total: len(cs)}
	proj := map[string]bool{}
	for _, c := range cs {
		if c.State == "running" {
			s.Running++
		}
		if p := projectOf(c.Labels); p != "" {
			proj[p] = true
		}
	}
	s.Projects = len(proj)
	s.Images = len(dockerImages())

	// 体积口径跟 docker system df 对齐（镜像 / 构建缓存 / 容器可写层）
	if v, ok := df["images"].(map[string]any); ok {
		s.ImgText = fmt.Sprint(v["size"])
		s.ImgReclaim = fmt.Sprint(v["reclaim"])
	}
	if v, ok := df["build cache"].(map[string]any); ok {
		s.BuildText = fmt.Sprint(v["size"])
		s.BuildReclaim = fmt.Sprint(v["reclaim"])
	}
	if v, ok := df["containers"].(map[string]any); ok {
		s.CtrText = fmt.Sprint(v["size"])
	}
	if v, ok := df["volumes"].(map[string]any); ok {
		s.DataCount = fmt.Sprint(v["total"]) + " 个"
	}
	if s.ImgText == "" {
		s.ImgText = "—"
	}
	if s.BuildText == "" {
		s.BuildText = "—"
	}
	if s.CtrText == "" {
		s.CtrText = "—"
	}
	if s.ImgReclaim == "" {
		s.ImgReclaim = "—"
	}
	if s.BuildReclaim == "" {
		s.BuildReclaim = "—"
	}
	if s.DataCount == "" {
		s.DataCount = "—"
	}
	return s
}

func dockerStats() map[string][2]string {
	res := map[string][2]string{}
	if !dockerAvailable() {
		return res
	}
	ctx, cancel := contextWithTimeout(3 * time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "stats", "--no-stream", "--format", "{{.Name}}|{{.CPUPerc}}|{{.MemUsage}}").Output()
	if err != nil {
		return res
	}
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Split(line, "|")
		if len(f) == 3 {
			res[f[0]] = [2]string{f[1], f[2]}
		}
	}
	return res
}

func apiDocker(w http.ResponseWriter, r *http.Request) {
	if !dockerAvailable() {
		ok(w, map[string]any{"available": false, "error": "没有检测到 Docker 服务（或当前进程无权限访问 docker.sock）"})
		return
	}
	dkPageMu.Lock()
	if time.Since(dkPageAt) < 5*time.Second && dkPageVal != nil {
		v := dkPageVal
		dkPageMu.Unlock()
		ok(w, v)
		return
	}
	dkPageMu.Unlock()

	// 这几条 docker 命令互不依赖，并发跑能把 5 秒压到 2 秒左右
	var (
		wg    sync.WaitGroup
		cs    []Container
		stats map[string][2]string
		imgs  []map[string]any
		disk  map[string]any
		info  map[string]string
		nets  []map[string]string
		vols  []map[string]string
	)
	wg.Add(7)
	go func() { defer wg.Done(); cs = dockerContainers() }()
	go func() { defer wg.Done(); stats = dockerStats() }()
	go func() { defer wg.Done(); imgs = dockerImages() }()
	go func() { defer wg.Done(); disk = dockerDisk() }()
	go func() { defer wg.Done(); info = dockerServerInfo() }()
	go func() { defer wg.Done(); nets = dockerNetworks() }()
	go func() { defer wg.Done(); vols = dockerVolumes() }()
	wg.Wait()

	for i := range cs {
		if s, okp := stats[cs[i].Name]; okp {
			cs[i].CPU = s[0]
			cs[i].Mem = s[1]
		}
	}
	running := 0
	proj := map[string]bool{}
	for _, c := range cs {
		if c.State == "running" {
			running++
		}
		if p := projectOf(c.Labels); p != "" {
			proj[p] = true
		}
	}
	payload := map[string]any{
		"available":   true,
		"containers":  cs,
		"images":      imgs,
		"disk":        disk,
		"summary":     DockerSummary{Running: running, Total: len(cs), Images: len(imgs), Projects: len(proj)},
		"server_info": info,
		"networks":    nets,
		"volumes":     vols,
	}
	dkPageMu.Lock()
	dkPageVal, dkPageAt = payload, time.Now()
	dkPageMu.Unlock()
	ok(w, payload)
}

func dockerServerInfo() map[string]string {
	out, _ := exec.Command("docker", "info", "--format", "{{.ServerVersion}}|{{.OperatingSystem}}|{{.Architecture}}|{{.NCPU}}|{{.MemTotal}}|{{.Containers}}|{{.Images}}").Output()
	f := strings.Split(strings.TrimSpace(string(out)), "|")
	m := map[string]string{}
	keys := []string{"version", "os", "arch", "cpus", "mem", "containers", "images"}
	for i, k := range keys {
		if i < len(f) {
			m[k] = f[i]
		}
	}
	return m
}

func dockerNetworks() []map[string]string {
	out, err := exec.Command("docker", "network", "ls", "--format", "{{json .}}").Output()
	if err != nil {
		return nil
	}
	var rows []map[string]string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			rows = append(rows, map[string]string{"name": m["Name"], "driver": m["Driver"], "scope": m["Scope"]})
		}
	}
	return rows
}

func dockerVolumes() []map[string]string {
	out, err := exec.Command("docker", "volume", "ls", "--format", "{{json .}}").Output()
	if err != nil {
		return nil
	}
	var rows []map[string]string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			rows = append(rows, map[string]string{"name": m["Name"], "driver": m["Driver"], "mount": m["Mountpoint"]})
		}
	}
	return rows
}

func apiDockerAction(w http.ResponseWriter, r *http.Request) {
	action := r.URL.Query().Get("action")
	name := r.URL.Query().Get("name")
	if !dockerAvailable() {
		fail(w, errString("Docker 不可用"))
		return
	}
	if name == "" || !safeToken(name) {
		fail(w, errString("容器名不合法"))
		return
	}
	var args []string
	switch action {
	case "start", "stop", "restart", "pause", "unpause":
		args = []string{action, name}
	case "remove":
		args = []string{"rm", "-f", name}
	default:
		fail(w, errString("不支持的操作"))
		return
	}
	ctx, cancel := contextWithTimeout(30 * time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		fail(w, errString(strings.TrimSpace(string(out))+" "+err.Error()))
		return
	}
	invalidateDockerCache()
	ok(w, map[string]any{"result": strings.TrimSpace(string(out))})
}

func safeToken(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		if !(r == '-' || r == '_' || r == '.' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')) {
			return false
		}
	}
	return true
}

func atoiSafe(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}

type errString string

func (e errString) Error() string { return string(e) }
