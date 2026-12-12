package main

// 系统清理
//
// 设计原则和参考实现一致：
//   · 扫描只读，不删任何东西；扫描结果一项一项摆出来，路径、大小、风险都写清楚
//   · 清理只动用户勾选的那一条，参数（path / arg）由扫描结果带回来
//   · 每条都有自己的"清理动作"：删文件、docker prune、journalctl vacuum、dpkg purge
//
// 15 个类别分三组，和参考实现的分组保持一致：
//   系统垃圾：apt 缓存 / 临时文件 / 旧日志 / journal / coredump
//   容器与镜像：悬空镜像 / 构建缓存 / 未使用镜像 / 容器日志 / 停止的容器 / 未使用卷
//   应用与文件：回收站 / 旧安装包 / 媒体缓存 / 卸载残留

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ClItem struct {
	Path           string   `json:"path"`
	Label          string   `json:"label"`
	Category       string   `json:"category"`
	Size           int64    `json:"size"`
	SizeText       string   `json:"size_text"`
	Count          int      `json:"count"`
	Note           string   `json:"note"`
	Risk           string   `json:"risk"` // safe / caution
	Arg            string   `json:"arg"`
	Sample         []string `json:"sample,omitempty"`
	DefaultChecked bool     `json:"default_checked"`
	SizeEstimated  bool     `json:"size_estimated,omitempty"`
}

func (it ClItem) withSize() ClItem {
	it.SizeText = fmtBytes(uint64(max64(it.Size, 0)))
	it.DefaultChecked = it.Risk == "safe"
	return it
}

// parseHumanSize 把 docker / du 那种「1.2GB」「399MB」「0B」解析成字节数
func parseHumanSize(s string) uint64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	mult := uint64(1)
	switch {
	case strings.HasSuffix(s, "kB"), strings.HasSuffix(s, "KB"):
		s, mult = strings.TrimSuffix(strings.TrimSuffix(s, "kB"), "KB"), 1000
	case strings.HasSuffix(s, "MB"):
		s, mult = strings.TrimSuffix(s, "MB"), 1000*1000
	case strings.HasSuffix(s, "GB"):
		s, mult = strings.TrimSuffix(s, "GB"), 1000*1000*1000
	case strings.HasSuffix(s, "TB"):
		s, mult = strings.TrimSuffix(s, "TB"), 1000*1000*1000*1000
	case strings.HasSuffix(s, "KiB"):
		s, mult = strings.TrimSuffix(s, "KiB"), 1024
	case strings.HasSuffix(s, "MiB"):
		s, mult = strings.TrimSuffix(s, "MiB"), 1024*1024
	case strings.HasSuffix(s, "GiB"):
		s, mult = strings.TrimSuffix(s, "GiB"), 1024*1024*1024
	case strings.HasSuffix(s, "B"):
		s = strings.TrimSuffix(s, "B")
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return uint64(v * float64(mult))
}

type ClCfg struct {
	Auto      bool     `json:"auto"`
	ScanRoots []string `json:"scan_roots"`
	Exclude   []string `json:"exclude_paths"`
	Volumes   []string `json:"volumes,omitempty"`
}

var (
	clCfgMu sync.Mutex
)

// clVolumes 数据卷：只看真正挂上的 /volN
// （有些 NAS 系统会预建一个空的卷占位，没挂盘时进去是空的，不能摆在扫描范围里）
func clVolumes() []string {
	mounted := map[string]bool{}
	if b, err := os.ReadFile("/proc/mounts"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				mounted[f[1]] = true
			}
		}
	}
	m, _ := filepath.Glob("/vol*")
	out := []string{}
	for _, p := range m {
		base := filepath.Base(p)
		if !regexp.MustCompile(`^vol[0-9]+$`).MatchString(base) {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil || !fi.IsDir() {
			continue
		}
		if !mounted[p] {
			continue
		}
		out = append(out, p)
	}
	sort.Strings(out)
	if len(out) == 0 {
		// 没有按卷拆分挂载的机器（普通发行版大多如此）：退回卷根，
		// 各扫描项本身都是浅层 glob，扫 "/" 不会遍历整棵系统树
		return []string{plat.VolRoot}
	}
	return out
}

func clLoadCfg() ClCfg {
	clCfgMu.Lock()
	defer clCfgMu.Unlock()
	cfg := ClCfg{Auto: true}
	if b, err := os.ReadFile(dataPath("clean_cfg.json")); err == nil {
		_ = json.Unmarshal(b, &cfg)
	}
	cfg.Volumes = clVolumes()
	if cfg.Auto || len(cfg.ScanRoots) == 0 {
		cfg.Auto = true
		cfg.ScanRoots = nil
	}
	return cfg
}

func clSaveCfg(cfg ClCfg) error {
	clCfgMu.Lock()
	defer clCfgMu.Unlock()
	if cfg.Auto {
		cfg.ScanRoots = nil
	}
	b, _ := json.MarshalIndent(cfg, "", " ")
	return os.WriteFile(dataPath("clean_cfg.json"), b, 0o644)
}

// clRoots 扫描的根：没配就是所有数据卷
func clRoots() []string {
	cfg := clLoadCfg()
	if cfg.Auto || len(cfg.ScanRoots) == 0 {
		return clVolumes()
	}
	return cfg.ScanRoots
}

func clExcluded(p string, cfg ClCfg) bool {
	for _, e := range cfg.Exclude {
		if e != "" && strings.HasPrefix(p, e) {
			return true
		}
	}
	return false
}

/* ---------------- 文件系统小工具 ---------------- */

// clPathSize 目录/文件的占用（超过 6 万条就停，别为了显示大小卡住）
func clPathSize(p string, olderThan time.Time) (int64, int) {
	var size int64
	n := 0
	_ = filepath.Walk(p, func(_ string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return nil
		}
		if info.IsDir() {
			return nil
		}
		if !olderThan.IsZero() && info.ModTime().After(olderThan) {
			return nil
		}
		size += info.Size()
		n++
		if n > 60000 {
			return filepath.SkipAll
		}
		return nil
	})
	return size, n
}

func clRemovePath(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return os.RemoveAll(p)
	}
	return os.Remove(p)
}

// clRemoveChildren 清空目录里的东西，目录本身留着
func clRemoveChildren(dir string) error {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range ents {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
	return nil
}

/* ---------------- docker 数据 ---------------- */

type clDfImage struct {
	Repo       string
	Tag        string
	ID         string
	Size       int64
	Shared     int64
	Unique     int64
	Containers int
}

type clDfVolume struct {
	Name  string
	Links int
	Size  int64
}

type clDockerInfo struct {
	Images  []clDfImage
	Volumes []clDfVolume
	Build   int64
	LogPath string
}

var (
	clDkMu   sync.Mutex
	clDkVal  clDockerInfo
	clDkAt   time.Time
	rootDir  string
	rootOnce sync.Once
)

func clDockerRoot() string {
	rootOnce.Do(func() {
		rootDir = "/var/lib/docker"
		if out, err := runCmd("docker", "info", "-f", "{{.DockerRootDir}}"); err == nil && strings.HasPrefix(strings.TrimSpace(out), "/") {
			rootDir = strings.TrimSpace(out)
		}
	})
	return rootDir
}

func clDocker(force bool) clDockerInfo {
	clDkMu.Lock()
	defer clDkMu.Unlock()
	if !force && time.Since(clDkAt) < 20*time.Second {
		return clDkVal
	}
	info := clDockerInfo{LogPath: filepath.Join(clDockerRoot(), "containers")}
	out, err := runCmd("docker", "system", "df", "-v")
	if err != nil {
		clDkVal, clDkAt = info, time.Now()
		return info
	}
	section := ""
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		switch {
		case strings.HasPrefix(t, "Images space usage"):
			section = "images"
			continue
		case strings.HasPrefix(t, "Containers space usage"):
			section = "containers"
			continue
		case strings.HasPrefix(t, "Local Volumes space usage"):
			section = "volumes"
			continue
		case strings.HasPrefix(t, "Build cache usage"):
			section = "build"
			continue
		case strings.HasPrefix(t, "REPOSITORY"), strings.HasPrefix(t, "CONTAINER ID"), strings.HasPrefix(t, "VOLUME NAME"), strings.HasPrefix(t, "CACHE ID"):
			continue
		}
		f := strings.Fields(t)
		switch section {
		case "images":
			// repo tag id …created… size shared unique containers
			if len(f) < 7 {
				continue
			}
			img := clDfImage{Repo: f[0], Tag: f[1], ID: f[2]}
			img.Size = int64(parseHumanSize(f[len(f)-4]))
			img.Shared = int64(parseHumanSize(f[len(f)-3]))
			img.Unique = int64(parseHumanSize(f[len(f)-2]))
			img.Containers = iatoi(f[len(f)-1])
			info.Images = append(info.Images, img)
		case "volumes":
			if len(f) >= 2 {
				info.Volumes = append(info.Volumes, clDfVolume{Name: f[0], Links: iatoi(f[1]), Size: int64(parseHumanSize(f[len(f)-1]))})
			}
		case "build":
			if len(f) >= 3 {
				info.Build += int64(parseHumanSize(f[2]))
			}
		}
	}
	clDkVal, clDkAt = info, time.Now()
	return info
}

func iatoi(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

// clImageFullIDs 短 ID → sha256:完整 ID
func clImageFullIDs() map[string]string {
	out := map[string]string{}
	b, err := runCmd("docker", "images", "--no-trunc", "--format", "{{.ID}}")
	if err != nil {
		return out
	}
	for _, id := range strings.Split(b, "\n") {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		short := strings.TrimPrefix(id, "sha256:")
		if len(short) > 12 {
			short = short[:12]
		}
		out[short] = id
	}
	return out
}

func clContainerNames() map[string]string {
	out := map[string]string{}
	b, err := runCmd("docker", "ps", "-a", "--format", "{{.ID}}|{{.Names}}")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(b, "\n") {
		p := strings.Split(line, "|")
		if len(p) >= 2 {
			out[strings.TrimSpace(p[0])] = strings.TrimSpace(p[1])
		}
	}
	return out
}

func clDockerOK() bool { return hasCmd("docker") && dockerAvailable() }

/* ---------------- 各类扫描 ---------------- */

func clScanApt() []ClItem {
	deb, _ := filepath.Glob("/var/cache/apt/archives/*.deb")
	if len(deb) == 0 {
		return nil
	}
	var size int64
	sample := []string{}
	for i, p := range deb {
		if fi, err := os.Stat(p); err == nil {
			size += fi.Size()
			if i < 10 {
				sample = append(sample, filepath.Base(p)+"（"+fmtBytes(uint64(fi.Size()))+"）")
			}
		}
	}
	return []ClItem{ClItem{
		Path: "/var/cache/apt/archives", Label: "APT 缓存与旧安装包", Category: "aptcache",
		Size: size, Count: len(deb), Risk: "safe", Arg: "/var/cache/apt/archives",
		Note: "deb 安装包缓存，删除后下次安装需重新下载", Sample: sample,
	}.withSize()}
}

func clScanTmp() []ClItem {
	cut := time.Now().AddDate(0, 0, -7)
	ents, err := os.ReadDir("/tmp")
	if err != nil {
		return nil
	}
	var size int64
	n := 0
	type pair struct {
		p string
		s int64
	}
	var list []pair
	for _, e := range ents {
		p := filepath.Join("/tmp", e.Name())
		fi, err := os.Lstat(p)
		if err != nil || fi.ModTime().After(cut) {
			continue
		}
		s, c := clPathSize(p, cut)
		if s <= 0 {
			continue
		}
		size += s
		n += c
		list = append(list, pair{p, s})
	}
	if size <= 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].s > list[j].s })
	sample := []string{}
	for i, it := range list {
		if i >= 10 {
			break
		}
		sample = append(sample, it.p+"（"+fmtBytes(uint64(it.s))+"）")
	}
	return []ClItem{ClItem{
		Path: "/tmp", Label: "临时文件（/tmp 7 天以上）", Category: "tmpfiles",
		Size: size, Count: n, Risk: "safe", Arg: "/tmp",
		Note: "长期未访问的临时文件，可安全删除", Sample: sample,
	}.withSize()}
}

var clRotatedRe = regexp.MustCompile(`(\.gz|\.xz|\.bz2|\.old|\.bak|\.log-\d{8}(\.gz)?|\.[1-9](\.[1-9])?)$`)

func clScanLogs() []ClItem {
	var size int64
	n := 0
	type pair struct {
		p string
		s int64
	}
	var list []pair
	_ = filepath.Walk("/var/log", func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if !clRotatedRe.MatchString(filepath.Base(p)) {
			return nil
		}
		size += info.Size()
		n++
		list = append(list, pair{p, info.Size()})
		return nil
	})
	if size <= 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].s > list[j].s })
	sample := []string{}
	for i, it := range list {
		if i >= 10 {
			break
		}
		sample = append(sample, it.p+"（"+fmtBytes(uint64(it.s))+"）")
	}
	return []ClItem{ClItem{
		Path: "/var/log", Label: "旧日志文件（/var/log 轮转包）", Category: "varlogs",
		Size: size, Count: n, Risk: "safe", Arg: "/var/log",
		Note: "已轮转的历史日志（.gz/.1/.old），删除不影响当前日志写入", Sample: sample,
	}.withSize()}
}

func clJournalBytes() int64 {
	out, err := runCmd("journalctl", "--disk-usage")
	if err != nil {
		return 0
	}
	// "Archived and active journals take up 38.2M in the file system."
	for _, f := range strings.Fields(out) {
		if len(f) > 1 && (strings.HasSuffix(f, "M") || strings.HasSuffix(f, "G") || strings.HasSuffix(f, "K") || strings.HasSuffix(f, "B")) {
			if v := int64(parseHumanSize(f)); v > 0 {
				return v
			}
		}
	}
	return 0
}

func clScanJournal() []ClItem {
	sz := clJournalBytes()
	if sz < 100*1024*1024 {
		return nil
	}
	return []ClItem{ClItem{
		Path: "journal", Label: "systemd 运行日志（journal）", Category: "journal",
		Size: sz, Count: 1, Risk: "safe", Arg: "journal",
		Note:   "systemd 的二进制日志，收缩到最近 50 MB，不影响当前日志写入",
		Sample: []string{"journalctl --vacuum-size=50M（当前 " + fmtBytes(uint64(sz)) + "）"},
	}.withSize()}
}

func clScanCoredump() []ClItem {
	ents, err := os.ReadDir("/var/lib/systemd/coredump")
	if err != nil {
		return nil
	}
	var size int64
	n := 0
	sample := []string{}
	for _, e := range ents {
		fi, err := e.Info()
		if err != nil || fi.IsDir() {
			continue
		}
		size += fi.Size()
		n++
		if len(sample) < 10 {
			sample = append(sample, e.Name()+"（"+fmtBytes(uint64(fi.Size()))+"）")
		}
	}
	if n == 0 {
		return nil
	}
	return []ClItem{ClItem{
		Path: "/var/lib/systemd/coredump", Label: "崩溃转储（coredump）", Category: "coredump",
		Size: size, Count: n, Risk: "safe", Arg: "/var/lib/systemd/coredump",
		Note: "程序崩溃时留下的内存转储，排查完就不需要了", Sample: sample,
	}.withSize()}
}

func clScanDangling() []ClItem {
	if !clDockerOK() {
		return nil
	}
	info := clDocker(false)
	var size int64
	n := 0
	sample := []string{}
	for _, im := range info.Images {
		if im.Repo != "<none>" || im.Tag != "<none>" {
			continue
		}
		size += im.Size
		n++
		if len(sample) < 10 {
			sample = append(sample, im.ID+"（"+fmtBytes(uint64(im.Size))+"）")
		}
	}
	if n == 0 {
		return nil
	}
	return []ClItem{ClItem{
		Path: "dangling", Label: fmt.Sprintf("Docker 悬空镜像（%d 个）", n), Category: "dangling",
		Size: size, Count: n, Risk: "safe", Arg: "dangling",
		Note: "没有标签、无任何引用的镜像层（<none>:<none>），可安全删除", Sample: sample,
	}.withSize()}
}

func clScanBuildCache() []ClItem {
	if !clDockerOK() {
		return nil
	}
	info := clDocker(false)
	if info.Build <= 0 {
		return nil
	}
	return []ClItem{ClItem{
		Path: "buildcache", Label: "Docker 构建缓存", Category: "buildcache",
		Size: info.Build, Count: 0, Risk: "safe", Arg: "buildcache",
		Note:   "docker build 的层缓存（buildx 共享缓存），删除后下次构建稍慢；docker system df 显示 0B 是它不算共享部分，以这里为准",
		Sample: []string{"共 " + fmtBytes(uint64(info.Build)) + " 可回收缓存，清理时用 docker builder prune -a"},
	}.withSize()}
}

func clScanImages() []ClItem {
	if !clDockerOK() {
		return nil
	}
	info := clDocker(false)
	full := clImageFullIDs()
	var out []ClItem
	for _, im := range info.Images {
		if im.Repo == "<none>" && im.Tag == "<none>" {
			continue // 悬空镜像单独一类
		}
		if im.Containers > 0 {
			continue
		}
		name := im.Repo + ":" + im.Tag
		id := full[im.ID]
		if id == "" {
			id = "sha256:" + im.ID
		}
		out = append(out, ClItem{
			Path: id, Label: "未使用镜像 " + name, Category: "images",
			Size: im.Size, Count: 1, Risk: "caution", Arg: id,
			Note: "大小为虚拟大小（含与其它镜像共享的层），实际能释放的以「独占」为准",
			Sample: []string{
				"tag: " + name,
				"镜像 ID: " + im.ID,
				"判定: 没有任何容器（含已停止的）引用这个镜像 ID",
				"清理方式: docker rmi -f " + im.ID + "（删除该镜像全部 tag，不影响在用镜像）",
			},
			SizeEstimated: true,
		}.withSize())
	}
	return out
}

func clScanDockerLogs() []ClItem {
	if !clDockerOK() {
		return nil
	}
	dir := filepath.Join(clDockerRoot(), "containers")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	names := clContainerNames()
	var out []ClItem
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		g, _ := filepath.Glob(filepath.Join(dir, e.Name(), "*-json.log"))
		for _, p := range g {
			fi, err := os.Stat(p)
			if err != nil || fi.Size() < 50*1024*1024 {
				continue
			}
			label := "容器日志"
			if nm := names[e.Name()[:12]]; nm != "" {
				label += " " + nm
			} else {
				label += " " + e.Name()[:12]
			}
			out = append(out, ClItem{
				Path: p, Label: label, Category: "dockerlogs",
				Size: fi.Size(), Count: 1, Risk: "safe", Arg: p,
				Note:   "容器 stdout 日志超过 50 MB，清空不影响容器运行",
				Sample: []string{p + "（" + fmtBytes(uint64(fi.Size())) + "）", "清理方式: truncate -s 0（保留文件，容器可以继续写）"},
			}.withSize())
		}
	}
	return out
}

func clScanStopped() []ClItem {
	if !clDockerOK() {
		return nil
	}
	out, err := runCmd("docker", "ps", "-a", "--format", "{{.ID}}|{{.Names}}|{{.State}}|{{.Image}}")
	if err != nil {
		return nil
	}
	var items []ClItem
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "|")
		if len(f) < 4 {
			continue
		}
		state := strings.TrimSpace(f[2])
		if state == "running" || state == "paused" || state == "restarting" {
			continue
		}
		id := strings.TrimSpace(f[0])
		items = append(items, ClItem{
			Path: id, Label: "已停止的容器 " + strings.TrimSpace(f[1]), Category: "stopped",
			Size: 0, Count: 1, Risk: "caution", Arg: id,
			Note:   "退出状态的容器（" + state + "），删掉不丢镜像与数据卷",
			Sample: []string{"容器 ID: " + id[:12], "镜像: " + strings.TrimSpace(f[3]), "清理方式: docker rm " + id[:12]},
		}.withSize())
	}
	return items
}

func clScanVolumes() []ClItem {
	if !clDockerOK() {
		return nil
	}
	info := clDocker(false)
	var out []ClItem
	for _, v := range info.Volumes {
		if v.Links > 0 {
			continue
		}
		out = append(out, ClItem{
			Path: v.Name, Label: "未使用卷 " + v.Name, Category: "volumes",
			Size: v.Size, Count: 1, Risk: "caution", Arg: v.Name,
			Note:   "没有任何容器挂载的数据卷；里面可能有你想留的数据，清前先看一眼",
			Sample: []string{"卷名: " + v.Name, "占用: " + fmtBytes(uint64(v.Size)), "清理方式: docker volume rm " + v.Name},
		}.withSize())
	}
	return out
}

func clScanRecycle() []ClItem {
	cfg := clLoadCfg()
	var out []ClItem
	for _, root := range clRoots() {
		// 部分 NAS 系统的本地回收站：<卷>/<uid>/.@#local/trash；共享目录另有 SMB 回收站：#recycle
		cands, _ := filepath.Glob(filepath.Join(root, "*", ".@#local"))
		cands2, _ := filepath.Glob(filepath.Join(root, "*", "#recycle"))
		cands3, _ := filepath.Glob(filepath.Join(root, "#recycle"))
		for _, c := range append(append(cands, cands2...), cands3...) {
			if clExcluded(c, cfg) {
				continue
			}
			size, n := clPathSize(c, time.Time{})
			if size < 1024*1024 {
				continue
			}
			sample := []string{}
			_ = filepath.Walk(c, func(p string, info os.FileInfo, err error) error {
				if err != nil || info == nil || info.IsDir() || len(sample) >= 10 {
					return nil
				}
				sample = append(sample, strings.TrimPrefix(p, c+"/")+"（"+fmtBytes(uint64(info.Size()))+"）")
				return nil
			})
			out = append(out, ClItem{
				Path: c, Label: "回收站 " + c, Category: "recycle",
				Size: size, Count: n, Risk: "caution", Arg: c,
				Note:   "已经删掉、但还占着空间的文件；清掉就彻底没了",
				Sample: sample,
			}.withSize())
		}
	}
	return out
}

func clScanFpk() []ClItem {
	cfg := clLoadCfg()
	var out []ClItem
	patterns := []string{"/tmp/*.fpk"}
	for _, root := range clRoots() {
		// 只看安装包下载目录：数据卷根目录下的安装包可能是用户自己的文件，不替他决定
		patterns = append(patterns, filepath.Join(root, "*.fpk"))
	}
	for _, pat := range patterns {
		ms, _ := filepath.Glob(pat)
		for _, p := range ms {
			if clExcluded(p, cfg) {
				continue
			}
			fi, err := os.Stat(p)
			if err != nil || fi.IsDir() {
				continue
			}
			out = append(out, ClItem{
				Path: p, Label: "旧安装包 " + filepath.Base(p), Category: "fpk",
				Size: fi.Size(), Count: 1, Risk: "safe", Arg: p,
				Note:   "装完没删的 .fpk 安装包，重装时得重新下载",
				Sample: []string{p + "（" + fmtBytes(uint64(fi.Size())) + "）"},
			}.withSize())
		}
	}
	return out
}

func clScanMediaCache() []ClItem {
	cfg := clLoadCfg()
	var out []ClItem
	for _, root := range clRoots() {
		for _, d := range []string{filepath.Join(root, "thumb"), filepath.Join(root, "mediasrv.transcode")} {
			if clExcluded(d, cfg) {
				continue
			}
			size, n := clPathSize(d, time.Time{})
			if size < 1024*1024 {
				continue
			}
			out = append(out, ClItem{
				Path: d, Label: "媒体缓存 " + filepath.Base(d), Category: "mediacache",
				Size: size, Count: n, Risk: "safe", Arg: d,
				Note:   "影视缩略图 / 转码缓存，删掉会自动重建（重建期间列表加载稍慢）",
				Sample: []string{d + "（" + fmtBytes(uint64(size)) + "）"},
			}.withSize())
		}
	}
	return out
}

func clScanResidue() []ClItem {
	cfg := clLoadCfg()
	var out []ClItem
	// 1) dpkg 残留配置（软件卸了，配置文件还在）
	if out2, err := runCmd("dpkg", "-l"); err == nil {
		for _, line := range strings.Split(out2, "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || f[0] != "rc" {
				continue
			}
			out = append(out, ClItem{
				Path: "dpkg:" + f[1], Label: "dpkg 残留配置：" + f[1], Category: "residue",
				Size: 0, Count: 0, Risk: "safe", Arg: "dpkg:" + f[1],
				Note: "软件已卸载，只剩配置文件；会执行 dpkg --purge 清掉",
			}.withSize())
		}
	}
	// 2) 应用卸载后剩下的数据目录
	for _, root := range clRoots() {
		base := filepath.Join(root, "@appdata")
		ents, err := os.ReadDir(base)
		if err != nil {
			continue
		}
		for _, e := range ents {
			name := e.Name()
			if clExcluded(filepath.Join(base, name), cfg) {
				continue
			}
			if _, err := os.Stat(filepath.Join("/var/apps", name)); err == nil {
				continue
			}
			p := filepath.Join(base, name)
			fi, err := e.Info()
			if err != nil {
				continue
			}
			size, n := clPathSize(p, time.Time{})
			note := "应用已卸载，它留下的数据还占着空间；里面可能有你想留的媒体/数据库，删前先看大小"
			if !fi.ModTime().IsZero() {
				note += "；最后修改 " + fi.ModTime().Format("2006-01-02")
			}
			out = append(out, ClItem{
				Path: p, Label: "数据目录残留：" + name, Category: "residue",
				Size: size, Count: n, Risk: "caution", Arg: p,
				Note: note,
			}.withSize())
		}
	}
	return out
}

var clScanners = map[string]func() []ClItem{
	"aptcache":   clScanApt,
	"tmpfiles":   clScanTmp,
	"varlogs":    clScanLogs,
	"journal":    clScanJournal,
	"coredump":   clScanCoredump,
	"dangling":   clScanDangling,
	"buildcache": clScanBuildCache,
	"images":     clScanImages,
	"dockerlogs": clScanDockerLogs,
	"stopped":    clScanStopped,
	"volumes":    clScanVolumes,
	"recycle":    clScanRecycle,
	"fpk":        clScanFpk,
	"mediacache": clScanMediaCache,
	"residue":    clScanResidue,
}

// 顺序和参考实现的扫描顺序一致（快的在前，docker 的在后）
var clKindOrder = []string{"aptcache", "tmpfiles", "varlogs", "journal", "coredump",
	"dangling", "buildcache", "images", "dockerlogs", "stopped", "volumes",
	"recycle", "fpk", "mediacache", "residue"}

func clScanKind(kind string) ([]ClItem, int64) {
	fn := clScanners[kind]
	if fn == nil {
		return nil, 0
	}
	items := fn()
	var total int64
	for _, it := range items {
		total += it.Size
	}
	return items, total
}

/* ---------------- 清理 ---------------- */

var clSafePathRe = regexp.MustCompile(`^(/var/|/tmp(/|$)|/vol[0-9]+/|/run/)`)
var clIDRe = regexp.MustCompile(`^[0-9a-f]{12,64}$`)
var clVolNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

func clCheckArg(kind, arg string) error {
	if arg == "" {
		return fmt.Errorf("缺少参数")
	}
	if strings.Contains(arg, "..") {
		return fmt.Errorf("参数不合法")
	}
	switch kind {
	case "journal", "dangling", "buildcache":
		return nil
	case "images":
		if !strings.HasPrefix(arg, "sha256:") && !clIDRe.MatchString(arg) {
			return fmt.Errorf("镜像 ID 不合法")
		}
		return nil
	case "stopped", "dockerlogs":
		if kind == "stopped" && !clIDRe.MatchString(arg) {
			return fmt.Errorf("容器 ID 不合法")
		}
		if kind == "dockerlogs" && !clSafePathRe.MatchString(arg) {
			return fmt.Errorf("日志路径不合法")
		}
		return nil
	case "volumes":
		if !clVolNameRe.MatchString(arg) {
			return fmt.Errorf("卷名不合法")
		}
		return nil
	case "residue":
		if strings.HasPrefix(arg, "dpkg:") {
			if !clVolNameRe.MatchString(strings.TrimPrefix(arg, "dpkg:")) {
				return fmt.Errorf("包名不合法")
			}
			return nil
		}
	}
	if !clSafePathRe.MatchString(arg) {
		return fmt.Errorf("路径不允许清理：%s", arg)
	}
	return nil
}

func clRun(kind, arg string) (int64, string, error) {
	if err := clCheckArg(kind, arg); err != nil {
		return 0, "", err
	}
	switch kind {
	case "aptcache":
		before, _ := clPathSize(arg, time.Time{})
		ms, _ := filepath.Glob(filepath.Join(arg, "*.deb"))
		for _, p := range ms {
			_ = os.Remove(p)
		}
		after, _ := clPathSize(arg, time.Time{})
		return max64(before-after, 0), "已清空 deb 包缓存", nil

	case "tmpfiles":
		cut := time.Now().AddDate(0, 0, -7)
		size, _ := clPathSize("/tmp", cut)
		ents, _ := os.ReadDir("/tmp")
		for _, e := range ents {
			p := filepath.Join("/tmp", e.Name())
			if fi, err := os.Lstat(p); err == nil && fi.ModTime().Before(cut) {
				_ = clRemovePath(p)
			}
		}
		return size, "已清理 7 天前的临时文件", nil

	case "varlogs":
		before, _ := clPathSize(arg, time.Time{})
		_ = filepath.Walk(arg, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			if clRotatedRe.MatchString(filepath.Base(p)) {
				_ = os.Remove(p)
			}
			return nil
		})
		after, _ := clPathSize(arg, time.Time{})
		return max64(before-after, 0), "已删除轮转日志", nil

	case "journal":
		before := clJournalBytes()
		out, err := runCmd("journalctl", "--vacuum-size=50M")
		if err != nil {
			return 0, "", fmt.Errorf("journal 清理失败：%s", strings.TrimSpace(out))
		}
		after := clJournalBytes()
		return max64(before-after, 0), "journal 已收缩到 50 MB 以内", nil

	case "coredump":
		before, _ := clPathSize(arg, time.Time{})
		_ = clRemoveChildren(arg)
		after, _ := clPathSize(arg, time.Time{})
		return max64(before-after, 0), "已删除崩溃转储", nil

	case "dangling":
		return clDockerPrune([]string{"image", "prune", "-f"}, "悬空镜像")

	case "buildcache":
		return clDockerPrune([]string{"builder", "prune", "-af"}, "构建缓存")

	case "images":
		out, err := runCmd("docker", "rmi", "-f", arg)
		if err != nil {
			return 0, "", fmt.Errorf("删除镜像失败：%s", clFirstLine(out))
		}
		clDocker(true)
		return 0, "已删除镜像 " + clShortID(arg), nil

	case "dockerlogs":
		fi, err := os.Stat(arg)
		if err != nil {
			return 0, "", err
		}
		if err := os.Truncate(arg, 0); err != nil {
			return 0, "", fmt.Errorf("清空日志失败：%s", err.Error())
		}
		return fi.Size(), "已清空容器日志", nil

	case "stopped":
		out, err := runCmd("docker", "rm", arg)
		if err != nil {
			return 0, "", fmt.Errorf("删除容器失败：%s", clFirstLine(out))
		}
		return 0, "已删除容器 " + clShortID(arg), nil

	case "volumes":
		out, err := runCmd("docker", "volume", "rm", arg)
		if err != nil {
			return 0, "", fmt.Errorf("删除卷失败：%s", clFirstLine(out))
		}
		return 0, "已删除卷 " + arg, nil

	case "recycle":
		before, _ := clPathSize(arg, time.Time{})
		_ = clRemoveChildren(arg)
		after, _ := clPathSize(arg, time.Time{})
		return max64(before-after, 0), "已清空回收站 " + arg, nil

	case "fpk":
		fi, err := os.Stat(arg)
		if err != nil {
			return 0, "", err
		}
		if err := os.Remove(arg); err != nil {
			return 0, "", err
		}
		return fi.Size(), "已删除安装包 " + filepath.Base(arg), nil

	case "mediacache":
		before, _ := clPathSize(arg, time.Time{})
		_ = clRemoveChildren(arg)
		after, _ := clPathSize(arg, time.Time{})
		return max64(before-after, 0), "已清空媒体缓存 " + filepath.Base(arg), nil

	case "residue":
		if strings.HasPrefix(arg, "dpkg:") {
			name := strings.TrimPrefix(arg, "dpkg:")
			out, err := runCmd("dpkg", "--purge", name)
			if err != nil {
				return 0, "", fmt.Errorf("purge 失败：%s", clFirstLine(out))
			}
			return 0, "已清除残留配置 " + name, nil
		}
		before, _ := clPathSize(arg, time.Time{})
		if err := os.RemoveAll(arg); err != nil {
			return 0, "", fmt.Errorf("删除失败：%s", err.Error())
		}
		return before, "已删除残留目录 " + filepath.Base(arg), nil
	}
	return 0, "", fmt.Errorf("不支持的清理类型：%s", kind)
}

func clDockerPrune(args []string, label string) (int64, string, error) {
	out, err := runCmd("docker", args...)
	if err != nil {
		return 0, "", fmt.Errorf("%s清理失败：%s", label, clFirstLine(out))
	}
	var freed int64
	for _, line := range strings.Split(out, "\n") {
		if i := strings.Index(strings.ToLower(line), "total reclaimed space:"); i >= 0 {
			s := strings.TrimSpace(line[i+len("total reclaimed space:"):])
			freed = int64(parseHumanSize(s))
		}
	}
	invalidateDockerCache()
	clDocker(true)
	return freed, "已清理" + label, nil
}

func clFirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			return strings.TrimSpace(l)
		}
	}
	return strings.TrimSpace(s)
}

func clShortID(id string) string {
	s := strings.TrimPrefix(id, "sha256:")
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

/* ---------------- 历史 ---------------- */

type ClRun struct {
	At       string   `json:"at"`
	Count    int      `json:"count"`
	Freed    int64    `json:"freed"`
	FreedTxt string   `json:"freed_text"`
	Items    []string `json:"items,omitempty"`
}

var clHistMu sync.Mutex

func clLoadHist() []ClRun {
	clHistMu.Lock()
	defer clHistMu.Unlock()
	var list []ClRun
	if b, err := os.ReadFile(dataPath("clean_hist.json")); err == nil {
		_ = json.Unmarshal(b, &list)
	}
	return list
}

func clAppendHist(r ClRun) {
	clHistMu.Lock()
	defer clHistMu.Unlock()
	var list []ClRun
	if b, err := os.ReadFile(dataPath("clean_hist.json")); err == nil {
		_ = json.Unmarshal(b, &list)
	}
	list = append([]ClRun{r}, list...)
	if len(list) > 50 {
		list = list[:50]
	}
	b, _ := json.MarshalIndent(list, "", " ")
	_ = os.WriteFile(dataPath("clean_hist.json"), b, 0o644)
}

/* ---------------- 接口 ---------------- */

// apiCleanScan 扫一类（kind 必填）；不给 kind 就全扫一遍
func apiCleanScan(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	if kind == "" {
		var items []ClItem
		var total int64
		for _, k := range clKindOrder {
			its, sz := clScanKind(k)
			items = append(items, its...)
			total += sz
		}
		ok(w, map[string]any{"items": items, "size": total})
		return
	}
	its, sz := clScanKind(kind)
	if its == nil {
		its = []ClItem{}
	}
	ok(w, map[string]any{"kind": kind, "items": its, "size": sz})
}

// apiCleanRun 清一条：kind + arg 由扫描结果带回来
func apiCleanRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string `json:"kind"`
		Arg  string `json:"arg"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		// 兼容旧的 ?kind=&arg= 传参
		body.Kind = r.URL.Query().Get("kind")
		body.Arg = r.URL.Query().Get("arg")
	}
	body.Kind = strings.TrimSpace(body.Kind)
	body.Arg = strings.TrimSpace(body.Arg)
	if body.Kind == "" {
		fail(w, errString("缺少 kind 参数"))
		return
	}
	start := time.Now()
	freed, msg, err := clRun(body.Kind, body.Arg)
	if err != nil {
		fail(w, err)
		return
	}
	if strings.HasPrefix(body.Kind, "docker") || body.Kind == "images" || body.Kind == "dangling" ||
		body.Kind == "buildcache" || body.Kind == "stopped" || body.Kind == "volumes" {
		clDockersRefresh()
	}
	clAppendHist(ClRun{
		At: time.Now().Format("2006-01-02 15:04"), Count: 1, Freed: freed,
		FreedTxt: fmtBytes(uint64(freed)), Items: []string{msg},
	})
	if freed > 0 {
		addNotify("ok", "系统清理完成", "本次释放 "+fmtBytes(uint64(freed))+"（"+msg+"）。", "cleanup", "clean")
	}
	ok(w, map[string]any{"freed": freed, "freed_text": fmtBytes(uint64(freed)), "message": msg, "elapsed_ms": time.Since(start).Milliseconds()})
}

func clDockersRefresh() {
	invalidateDockerCache()
	clDocker(true)
}

func apiCleanScope(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		cfg := clLoadCfg()
		ok(w, cfg)
		return
	}
	var body ClCfg
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, fmt.Errorf("参数不对：%s", err.Error()))
		return
	}
	cfg := ClCfg{Auto: body.Auto}
	for _, p := range body.ScanRoots {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "/vol") {
			cfg.ScanRoots = append(cfg.ScanRoots, p)
		}
	}
	for _, p := range body.Exclude {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "/") && !strings.Contains(p, "..") {
			cfg.Exclude = append(cfg.Exclude, p)
		}
	}
	if len(cfg.ScanRoots) == 0 {
		cfg.Auto = true
	}
	if err := clSaveCfg(cfg); err != nil {
		fail(w, err)
		return
	}
	out := clLoadCfg()
	ok(w, out)
}

func apiCleanHistory(w http.ResponseWriter, r *http.Request) {
	list := clLoadHist()
	var total int64
	for _, x := range list {
		total += x.Freed
	}
	if r.URL.Query().Get("clear") == "1" {
		_ = os.Remove(dataPath("clean_hist.json"))
		list = nil
		total = 0
	}
	last := ""
	if len(list) > 0 {
		last = list[0].At
	}
	ok(w, map[string]any{"list": list, "count": len(list), "at": last, "total": total, "total_text": fmtBytes(uint64(total))})
}

// clWarmup 页面打开时后台先把 docker 那份数据取回来，扫描不至于一条一条等
func clWarmup() {
	if clDockerOK() {
		clDocker(true)
	}
}

func init() {
	go func() {
		time.Sleep(3 * time.Second)
		clWarmup()
	}()
}
