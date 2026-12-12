package main

/* 空间分析：照牛管家 CowButler 的「空间分析」页复刻。
   页签四步：谁占地方 → 能删的 → 回收站 → 增长；数据只扫 /vol*，系统目录（@appcenter/@appdata 等）不进分析。

   接口（与牛管家同口径，前端照着搬）：
     GET  /api/space/overview            各卷状态 + 回收站计数（打开页面只调这一个）
     GET  /api/space/summary?path=/vol1  某卷的分析结果（纯读缓存，绝不扫盘）
     POST /api/space/scan         {path} 重新分析（唯一会读盘的入口，后台跑 + 进度轮询）
     POST /api/space/trash        {paths} 勾选的东西移进回收站
     GET  /api/space/trash?mount=/vol1   回收站列表
     POST /api/space/trash/restore {trash} 还原
     POST /api/space/trash/purge   {mount} 清空
     GET/POST /api/space/maint            回收站保留天数 / 增长提醒阈值 / 自动分析

   安全边界：只碰 /vol*，卷根、本应用数据目录拒绝；符号链接不动；还原时原位置有同名文件就报错不覆盖。 */

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

/* ---------------- 数据结构 ---------------- */

type spNode struct {
	N  string    `json:"n"`
	S  int64     `json:"s"`
	F  int64     `json:"f"`
	D  int       `json:"d"`
	W  int64     `json:"w,omitempty"`
	WOK bool     `json:"w_ok,omitempty"`
	Ch []*spNode `json:"ch,omitempty"`

	directS int64 // 本目录直属文件字节，聚合用
	directF int64
}

type spFile struct {
	Path  string `json:"path"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Cat   string `json:"cat,omitempty"`
	MTime string `json:"mtime,omitempty"`
	Keep  bool   `json:"keep,omitempty"`
}

type spDupGroup struct {
	Size    int64    `json:"size"`
	Count   int      `json:"count"`
	Waste   int64    `json:"waste"`
	SameDir bool     `json:"same_dir"`
	Files   []spFile `json:"files"`
}

type spCat struct {
	Key   string  `json:"key"`
	Name  string  `json:"name"`
	Bytes int64   `json:"bytes"`
	Files int64   `json:"files"`
	Pct   float64 `json:"pct"`
}

type spOther struct {
	Ext   string `json:"ext"`
	Bytes int64  `json:"bytes"`
	Files int64  `json:"files"`
}

type spSummary struct {
	Path        string  `json:"path"`
	ScannedAt   string  `json:"scanned_at"`
	ElapsedMS   int64   `json:"elapsed_ms"`
	Truncated   bool    `json:"truncated"`
	Stale       bool    `json:"stale"`
	Never       bool    `json:"never"`
	Files       int64   `json:"files"`
	Dirs        int64   `json:"dirs"`
	TotalBytes  int64   `json:"total_bytes"`
	Tree        *spNode `json:"tree"`

	EmptyFiles     []spFile `json:"empty_files"`
	EmptyFileCount int      `json:"empty_file_count"`
	EmptyDirs      []string `json:"empty_dirs"`
	EmptyDirCount  int      `json:"empty_dir_count"`

	Extracted      []spFile `json:"extracted"`
	ExtractedCount int      `json:"extracted_count"`
	ExtractedBytes int64    `json:"extracted_bytes"`

	DupGroups     []spDupGroup `json:"dup_groups"`
	DupGroupCount int          `json:"dup_group_count"`
	DupExtraCount int          `json:"dup_extra_count"`
	DupWaste      int64        `json:"dup_waste"`
	DupTruncated  bool         `json:"dup_truncated"`

	FSUsed           int64 `json:"fs_used"`
	FSTotal          int64 `json:"fs_total"`
	BaseBytes        int64 `json:"base_bytes"`
	UnaccountedBytes int64 `json:"unaccounted_bytes"`

	Categories []spCat            `json:"categories"`
	Others     []spOther          `json:"others"`
	TopFiles   []spFile           `json:"top_files"`
	CatFiles   map[string][]spFile `json:"cat_files"`
}

type spVol struct {
	Mount        string  `json:"mount"`
	Name         string  `json:"name"`
	Total        int64   `json:"total"`
	Used         int64   `json:"used"`
	Avail        int64   `json:"avail"`
	Pct          float64 `json:"pct"`
	State        string  `json:"state"` // never / scanning / fresh / stale
	Progress     int     `json:"progress,omitempty"`
	ProgressText string  `json:"progress_text,omitempty"`
	ScannedAt    string  `json:"scanned_at,omitempty"`
}

type spCacheFile struct {
	Sum  *spSummary `json:"sum"`
	Prev *spNode    `json:"prev"`
}

/* ---------------- 扫描进度 ---------------- */

type spProg struct {
	Progress int
	Text     string
	Started  int64
}

var (
	spMu      sync.Mutex
	spRunning = map[string]*spProg{}
)

func spSetProg(mount string, pct int, text string) {
	spMu.Lock()
	if p, ok := spRunning[mount]; ok {
		if pct > 0 {
			p.Progress = pct
		}
		if text != "" {
			p.Text = text
		}
	}
	spMu.Unlock()
}

func spProgOf(mount string) (int, string, bool) {
	spMu.Lock()
	defer spMu.Unlock()
	p, ok := spRunning[mount]
	if !ok {
		return 0, "", false
	}
	return p.Progress, p.Text, true
}

/* ---------------- 卷 ---------------- */

var spVolRe = regexp.MustCompile(`^vol([0-9]+)$`)

func spIsVol(mount string) bool {
	if mount == "/" {
		return false
	}
	for _, v := range clVolumes() {
		if v == mount {
			return true
		}
	}
	return false
}

func spVolName(mount string) string {
	base := filepath.Base(mount)
	if m := spVolRe.FindStringSubmatch(base); m != nil {
		return "存储 " + m[1]
	}
	return base
}

// 各卷用量：已用按 total - Bfree 算（和 df 一致），剩余用 Bavail（普通用户真能写的量）
func spVolList() []spVol {
	out := []spVol{}
	for _, m := range clVolumes() {
		var st syscall.Statfs_t
		if err := syscall.Statfs(m, &st); err != nil {
			continue
		}
		total := int64(st.Blocks) * int64(st.Bsize)
		free := int64(st.Bfree) * int64(st.Bsize)
		avail := int64(st.Bavail) * int64(st.Bsize)
		used := total - free
		v := spVol{Mount: m, Name: spVolName(m), Total: total, Used: used, Avail: avail}
		if total > 0 {
			v.Pct = float64(used) / float64(total) * 100
		}
		out = append(out, v)
	}
	return out
}

/* ---------------- 缓存文件 ---------------- */

func spCachePath(mount string) string {
	return dataPath(filepath.Join("space", filepath.Base(mount)+".json"))
}

func spLoadCache(mount string) *spCacheFile {
	b, err := os.ReadFile(spCachePath(mount))
	if err != nil {
		return nil
	}
	var cf spCacheFile
	if json.Unmarshal(b, &cf) != nil || cf.Sum == nil {
		return nil
	}
	return &cf
}

func spSaveCache(mount string, cf *spCacheFile) error {
	p := spCachePath(mount)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return writeFileJSON(p, cf)
}

func writeFileJSON(p string, v any) error {
	tmp := p + ".tmp"
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

/* ---------------- 类型归类 ---------------- */

type spCatDef struct {
	Key  string
	Name string
	Ext  string
}

// 顺序就是按类型表的展示顺序
var spCatDefs = []spCatDef{
	{"video", "影音", "mp4 mkv avi mov wmv flv webm m4v ts m2ts rmvb rm 3gp mpg mpeg vob mts f4v"},
	{"photo", "图片", "jpg jpeg png gif bmp webp svg heic heif avif tif tiff ico psd raw cr2 cr3 nef arw dng xcf jfif"},
	{"audio", "音乐", "mp3 flac wav aac ogg m4a wma ape cue opus mid midi amr"},
	{"ebook", "电子书", "pdf epub mobi azw azw3 fb2 djvu cbz cbr"},
	{"doc", "文档", "doc docx odt rtf wps pages xls xlsx csv ods numbers ppt pptx odp key txt md markdown rst"},
	{"archive", "压缩包", "zip rar 7z tar tgz gz bz2 xz zst lz lzh cab arj lz4"},
	{"program", "程序与镜像", "exe msi apk deb rpm appimage dmg pkg snap flatpak iso img vmdk vdi qcow2 vhd vhdx bin"},
	{"backup", "备份镜像", "bak backup old orig save"},
	{"cache", "缓存与索引", "db sqlite sqlite3 db3 wal shm idx log cache tmp part"},
	{"other", "其它", ""},
}

var (
	spExtCat  = map[string]string{}
	spCatName = map[string]string{}
	spCatIdx  = map[string]int{}
	spArchExt = map[string]bool{}
)

func init() {
	for i, d := range spCatDefs {
		spCatName[d.Key] = d.Name
		spCatIdx[d.Key] = i
		for _, e := range strings.Fields(d.Ext) {
			if e != "" {
				spExtCat[e] = d.Key
			}
		}
	}
	for _, e := range strings.Fields(spCatDefs[5].Ext) {
		spArchExt[e] = true
	}
}

func spFileExt(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return strings.ToLower(name[i+1:])
}

func spCatOf(name string) string {
	if c, ok := spExtCat[spFileExt(name)]; ok {
		return c
	}
	return "other"
}

/* ---------------- 扫描 ---------------- */

// 顶层系统目录不进分析（和牛管家一致：@appcenter/@appdata 等不统计，占用算进「快照与系统」）
func spSkipTop(name string) bool {
	switch name {
	case "@appcenter", "@appdata", "@appconf", "@apphome", "@appmeta", "@apptemp",
		"thumb", "mediasrv.transcode":
		return true
	}
	return false
}

// 卷内部那些「文件系统类型和卷本身不一样」的挂载点（典型就是 docker 的 overlay merged）。
// 走进去等于把容器里看到的东西再加一遍，数据会翻倍。
func spForeignMounts(mount string) map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile("/proc/mounts")
	if err != nil {
		return out
	}
	rootType := ""
	lines := strings.Split(string(b), "\n")
	for _, ln := range lines {
		f := strings.Fields(ln)
		if len(f) >= 3 && spUnescapeMount(f[1]) == mount {
			rootType = f[2]
			break
		}
	}
	if rootType == "" {
		return out
	}
	for _, ln := range lines {
		f := strings.Fields(ln)
		if len(f) < 3 {
			continue
		}
		target := spUnescapeMount(f[1])
		if target != mount && strings.HasPrefix(target, mount+"/") && f[2] != rootType {
			out[target] = true
		}
	}
	return out
}

func spUnescapeMount(s string) string {
	r := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return r.Replace(s)
}

func spScanAsync(mount string) error {
	if !spIsVol(mount) {
		return errors.New("只能分析存储卷（/vol*）")
	}
	spMu.Lock()
	if _, ok := spRunning[mount]; ok {
		spMu.Unlock()
		return errors.New("这个卷正在分析中")
	}
	spRunning[mount] = &spProg{Progress: 1, Text: "正在统计文件构成", Started: time.Now().Unix()}
	spMu.Unlock()

	go func() {
		defer func() {
			spMu.Lock()
			delete(spRunning, mount)
			spMu.Unlock()
		}()
		sum, err := spScanVolume(mount)
		if err != nil {
			addNotify("warn", "空间分析失败", mount+" 分析没有完成："+err.Error(), "space", "sp-scan:"+mount)
			return
		}
		old := spLoadCache(mount)
		if old != nil && old.Sum != nil && old.Sum.Tree != nil && sum.Tree != nil {
			spDiff(sum.Tree, old.Sum.Tree)
		}
		_ = spSaveCache(mount, &spCacheFile{Sum: sum, Prev: sum.Tree})
		spGrowRecord(mount, sum.FSUsed)
		addNotify("ok", "空间分析完成", spVolName(mount)+" 共 "+fmtBytes(uint64(sum.TotalBytes))+" / "+strconv.FormatInt(sum.Files, 10)+" 个文件，点开看看谁占地方。", "space", "sp-done:"+mount)
	}()
	return nil
}

func spScanVolume(mount string) (*spSummary, error) {
	start := time.Now()
	sum := &spSummary{Path: mount, CatFiles: map[string][]spFile{}}
	var st syscall.Statfs_t
	if err := syscall.Statfs(mount, &st); err == nil {
		sum.FSTotal = int64(st.Blocks) * int64(st.Bsize)
		sum.FSUsed = sum.FSTotal - int64(st.Bfree)*int64(st.Bsize)
	}

	root := &spNode{N: filepath.Base(mount)}
	nodes := map[string]*spNode{mount: root}

	type catAcc struct{ bytes, files int64 }
	cats := map[string]*catAcc{}
	for _, d := range spCatDefs {
		cats[d.Key] = &catAcc{}
	}
	otherExt := map[string]*catAcc{}

	var topFiles []spFile
	var emptyFiles []spFile
	var emptyDirs []string
	var archives []spFile
	var dupCand []spFile
	var errCount int64
	walked := int64(0)
	seenInode := map[uint64]bool{}
	// docker 的 overlay2/<id>/merged 是 overlay 挂载，走进去会把容器文件系统再算一遍
	// （不去重时这个卷会算出 13.2GB，比 df 的 9.5GB 还多）。
	// 不能用设备号判断：btrfs 的每个子卷 st_dev 都不一样（/vol1/1000 就和 /vol1 不同）。
	foreign := spForeignMounts(mount)
	budget := sum.FSUsed
	if budget <= 0 {
		budget = 1
	}

	walkErr := filepath.WalkDir(mount, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			errCount++
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if p == mount {
			return nil
		}
		// 顶层系统目录整个跳过（只在第一层判断，避免深路径里同名目录被误跳）
		if d.IsDir() && filepath.Dir(p) == mount && spSkipTop(d.Name()) {
			return filepath.SkipDir
		}
		if d.IsDir() {
			if foreign[p] {
				return filepath.SkipDir
			}
			parent := nodes[filepath.Dir(p)]
			if parent == nil {
				return nil
			}
			n := &spNode{N: d.Name()}
			parent.Ch = append(parent.Ch, n)
			nodes[p] = n
			sum.Dirs++
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			errCount++
			return nil
		}
		// 硬链接只算一次：docker 的 overlay2 层之间有大量硬链接，不去重会把同一份数据算两遍
		// （不去重时这个卷会算出 13.2GB，比 df 的 9.5GB 还多）
		if stt, ok := info.Sys().(*syscall.Stat_t); ok && stt.Nlink > 1 {
			key := uint64(stt.Dev)<<32 ^ stt.Ino
			if seenInode[key] {
				return nil
			}
			seenInode[key] = true
		}
		size := info.Size()
		if parent := nodes[filepath.Dir(p)]; parent != nil {
			parent.directS += size
			parent.directF++
		}
		sum.Files++
		walked += size

		name := d.Name()
		cat := spCatOf(name)
		cats[cat].bytes += size
		cats[cat].files++
		if cat == "other" {
			e := spFileExt(name)
			a := otherExt[e]
			if a == nil {
				a = &catAcc{}
				otherExt[e] = a
			}
			a.bytes += size
			a.files++
		}
		f := spFile{Path: p, Name: name, Size: size, Cat: cat, MTime: info.ModTime().Format("2006-01-02 15:04")}
		if size >= 1<<20 {
			sum.CatFiles[cat] = append(sum.CatFiles[cat], f)
			dupCand = append(dupCand, f)
		}
		if size >= 100<<20 {
			topFiles = append(topFiles, f)
		}
		if size == 0 {
			if len(emptyFiles) < 4000 {
				emptyFiles = append(emptyFiles, f)
			}
		}
		if spArchExt[spFileExt(name)] && len(archives) < 20000 {
			archives = append(archives, f)
		}
		if sum.Files%512 == 0 {
			pct := int(walked * 88 / budget)
			if pct > 88 {
				pct = 88
			}
			spSetProg(mount, pct, "正在统计文件构成（已看 "+strconv.FormatInt(sum.Files/1000, 10)+" 千个文件）")
		}
		return nil
	})
	if walkErr != nil && sum.Files == 0 {
		return nil, walkErr
	}

	// 自底向上聚合目录大小 / 文件数 / 子目录数
	var agg func(n *spNode)
	agg = func(n *spNode) {
		n.S = n.directS
		n.F = n.directF
		for _, c := range n.Ch {
			agg(c)
			n.S += c.S
			n.F += c.F
		}
		n.D = len(n.Ch)
		sort.Slice(n.Ch, func(i, j int) bool { return n.Ch[i].S > n.Ch[j].S })
	}
	agg(root)
	sum.Tree = root
	sum.TotalBytes = root.S
	sum.Truncated = errCount > 0

	// 空目录：只看确实没有任何子项的
	spSetProg(mount, 90, "正在整理空目录与已解压的压缩包")
	var walkEmpty func(n *spNode, p string)
	walkEmpty = func(n *spNode, p string) {
		if len(n.Ch) == 0 && n.F == 0 && len(emptyDirs) < 2000 {
			emptyDirs = append(emptyDirs, p)
		}
		for _, c := range n.Ch {
			walkEmpty(c, p+"/"+c.N)
		}
	}
	walkEmpty(root, mount)

	// 已解压的压缩包：压缩包旁边有同名的目录
	var extracted []spFile
	var extractedBytes int64
	for _, a := range archives {
		if a.Size == 0 {
			continue
		}
		base := strings.TrimSuffix(a.Path, filepath.Ext(a.Path))
		if fi, err := os.Stat(base); err == nil && fi.IsDir() {
			extracted = append(extracted, a)
			extractedBytes += a.Size
		}
	}
	sort.Slice(extracted, func(i, j int) bool { return extracted[i].Size > extracted[j].Size })
	sum.ExtractedCount = len(extracted)
	sum.ExtractedBytes = extractedBytes
	if len(extracted) > 200 {
		extracted = extracted[:200]
	}
	sum.Extracted = extracted

	sort.Slice(emptyFiles, func(i, j int) bool { return emptyFiles[i].Path < emptyFiles[j].Path })
	sum.EmptyFileCount = len(emptyFiles)
	if len(emptyFiles) > 200 {
		emptyFiles = emptyFiles[:200]
	}
	sum.EmptyFiles = emptyFiles
	sum.EmptyDirCount = len(emptyDirs)
	if len(emptyDirs) > 200 {
		emptyDirs = emptyDirs[:200]
	}
	sum.EmptyDirs = emptyDirs

	sort.Slice(topFiles, func(i, j int) bool { return topFiles[i].Size > topFiles[j].Size })
	if len(topFiles) > 200 {
		topFiles = topFiles[:200]
	}
	sum.TopFiles = topFiles

	// 按类型的文件清单：每类留最大的 200 个
	for k, list := range sum.CatFiles {
		sort.Slice(list, func(i, j int) bool { return list[i].Size > list[j].Size })
		if len(list) > 200 {
			list = list[:200]
		}
		sum.CatFiles[k] = list
	}

	// 重复文件
	spSetProg(mount, 92, "正在比对重复文件")
	groups, extra, waste, dupTrunc := spDupDetect(mount, dupCand)
	sum.DupGroups = groups
	sum.DupGroupCount = len(groups)
	sum.DupExtraCount = extra
	sum.DupWaste = waste
	sum.DupTruncated = dupTrunc

	// 占比：分母取「卷已用」和「扫到的文件总量」较大者，差额就是快照与系统占用
	sum.BaseBytes = max64(sum.FSUsed, sum.TotalBytes)
	if sum.BaseBytes <= 0 {
		sum.BaseBytes = sum.TotalBytes
	}
	sum.UnaccountedBytes = sum.BaseBytes - sum.TotalBytes
	if sum.UnaccountedBytes < 0 {
		sum.UnaccountedBytes = 0
	}
	for _, d := range spCatDefs {
		a := cats[d.Key]
		c := spCat{Key: d.Key, Name: d.Name, Bytes: a.bytes, Files: a.files}
		if sum.BaseBytes > 0 {
			c.Pct = float64(a.bytes) / float64(sum.BaseBytes) * 100
		}
		sum.Categories = append(sum.Categories, c)
	}
	keys := make([]string, 0, len(otherExt))
	for k := range otherExt {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return otherExt[keys[i]].bytes > otherExt[keys[j]].bytes })
	for i, k := range keys {
		if i >= 15 {
			break
		}
		a := otherExt[k]
		sum.Others = append(sum.Others, spOther{Ext: k, Bytes: a.bytes, Files: a.files})
	}

	sum.ScannedAt = time.Now().Format("2006-01-02 15:04:05")
	sum.ElapsedMS = time.Since(start).Milliseconds()
	return sum, nil
}

// 和上一次的分析结果比，逐层算增减（w / w_ok）
func spDiff(cur, prev *spNode) {
	if cur == nil || prev == nil {
		return
	}
	m := make(map[string]*spNode, len(prev.Ch))
	for _, c := range prev.Ch {
		m[c.N] = c
	}
	for _, c := range cur.Ch {
		if p, ok := m[c.N]; ok {
			c.W = c.S - p.S
			c.WOK = true
			spDiff(c, p)
		}
	}
	cur.W = cur.S - prev.S
	cur.WOK = true
}

/* ---------------- 重复文件 ---------------- */

func spDupDetect(mount string, cands []spFile) ([]spDupGroup, int, int64, bool) {
	bySize := map[int64][]spFile{}
	for _, f := range cands {
		if f.Size >= 1<<20 {
			bySize[f.Size] = append(bySize[f.Size], f)
		}
	}
	sizes := make([]int64, 0, len(bySize))
	for s, l := range bySize {
		if len(l) >= 2 {
			sizes = append(sizes, s)
		}
	}
	sort.Slice(sizes, func(i, j int) bool { return sizes[i] > sizes[j] })

	const budget = int64(4) << 30 // 最多读 4GB 做比对，超了就标记「没比对完」
	used := int64(0)
	truncated := false
	out := []spDupGroup{}
	extra := 0
	var waste int64

	for _, sz := range sizes {
		if truncated {
			break
		}
		list := bySize[sz]
		if len(list) > 0 {
			spSetProg(mount, 92, "正在比对重复文件："+list[0].Name)
		}
		// 先用前 256KB 粗筛，能挡掉大部分「同大小不同内容」
		head := int64(256 << 10)
		if head > sz {
			head = sz
		}
		buckets := map[string][]spFile{}
		for _, f := range list {
			if used+head > budget {
				truncated = true
				break
			}
			h, err := spHash(f.Path, head, false)
			used += head
			if err != nil {
				continue
			}
			buckets[h] = append(buckets[h], f)
		}
		for _, b := range buckets {
			if len(b) < 2 {
				continue
			}
			final := b
			if head < sz {
				fb := map[string][]spFile{}
				for _, f := range b {
					if used+sz > budget {
						truncated = true
						break
					}
					h, err := spHash(f.Path, sz, true)
					used += sz
					if err != nil {
						continue
					}
					fb[h] = append(fb[h], f)
				}
				final = nil
				for _, x := range fb {
					if len(x) >= 2 {
						final = append(final, x...)
					}
				}
			}
			if len(final) < 2 {
				continue
			}
			sort.Slice(final, func(i, j int) bool {
				di, dj := strings.Count(final[i].Path, "/"), strings.Count(final[j].Path, "/")
				if di != dj {
					return di < dj
				}
				if len(final[i].Path) != len(final[j].Path) {
					return len(final[i].Path) < len(final[j].Path)
				}
				return final[i].Path < final[j].Path
			})
			dirs := map[string]bool{}
			for _, f := range final {
				dirs[filepath.Dir(f.Path)] = true
			}
			g := spDupGroup{Size: sz, Count: len(final), Waste: sz * int64(len(final)-1), SameDir: len(dirs) == 1}
			files := make([]spFile, 0, len(final))
			for i, f := range final {
				f.Cat = "" // 前端按名字认类型，不重复传
				if i == 0 {
					f.Keep = true // 路径最浅的一份默认保留
				}
				files = append(files, f)
			}
			g.Files = files
			out = append(out, g)
			extra += len(final) - 1
			waste += g.Waste
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Waste > out[j].Waste })
	if len(out) > 20 {
		out = out[:20]
	}
	return out, extra, waste, truncated
}

// 读文件前 n 字节（whole=true 时读满整个文件）算 sha256
func spHash(p string, n int64, whole bool) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 128<<10)
	if whole {
		if _, err := io.CopyBuffer(h, f, buf); err != nil {
			return "", err
		}
	} else {
		if _, err := io.CopyBuffer(h, io.LimitReader(f, n), buf); err != nil {
			return "", err
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

/* ---------------- 增长记录 ---------------- */

type spGrowPoint struct {
	Week string           `json:"week"`
	At   string           `json:"at"`
	Vols map[string]int64 `json:"vols"`
}

type spGrowStore struct {
	Points []spGrowPoint `json:"points"`
}

type spGrowVolOut struct {
	Mount string `json:"mount"`
	Delta int64  `json:"delta"`
}

type spGrowOut struct {
	Week string         `json:"week"`
	At   string         `json:"at"`
	Vols []spGrowVolOut `json:"vols"`
}

func spGrowPath() string { return dataPath("space-growth.json") }

func spLoadGrow() *spGrowStore {
	g := &spGrowStore{}
	if b, err := os.ReadFile(spGrowPath()); err == nil {
		_ = json.Unmarshal(b, g)
	}
	return g
}

// 周一为一周起点
func spWeekOf(t time.Time) string {
	wd := int(t.Weekday())
	if wd == 0 {
		wd = 7
	}
	return t.AddDate(0, 0, -(wd - 1)).Format("2006-01-02")
}

func spGrowRecord(mount string, used int64) {
	g := spLoadGrow()
	week := spWeekOf(time.Now())
	found := false
	for i := range g.Points {
		if g.Points[i].Week == week {
			if g.Points[i].Vols == nil {
				g.Points[i].Vols = map[string]int64{}
			}
			g.Points[i].Vols[mount] = used
			g.Points[i].At = time.Now().Format("2006-01-02 15:04")
			found = true
			break
		}
	}
	if !found {
		g.Points = append(g.Points, spGrowPoint{
			Week: week, At: time.Now().Format("2006-01-02 15:04"),
			Vols: map[string]int64{mount: used},
		})
	}
	sort.Slice(g.Points, func(i, j int) bool { return g.Points[i].Week < g.Points[j].Week })
	if len(g.Points) > 12 {
		g.Points = g.Points[len(g.Points)-12:]
	}
	_ = writeFileJSON(spGrowPath(), g)
}

func spGrowthOut() []spGrowOut {
	g := spLoadGrow()
	out := []spGrowOut{}
	for i, p := range g.Points {
		o := spGrowOut{Week: p.Week, At: p.At, Vols: []spGrowVolOut{}}
		for m, used := range p.Vols {
			var d int64
			if i > 0 {
				if prev, ok := g.Points[i-1].Vols[m]; ok {
					d = used - prev
				}
			}
			o.Vols = append(o.Vols, spGrowVolOut{Mount: m, Delta: d})
		}
		out = append(out, o)
	}
	return out
}

/* ---------------- 设置 ---------------- */

type spCfg struct {
	TrashAutoDays   int    `json:"trash_auto_days"`
	GrowthWarnGB    int    `json:"dir_growth_warn_gb"`
	AutoScan        bool   `json:"space_auto_scan"`
	LastScan        string `json:"space_last_scan"`
}

func spCfgPath() string { return dataPath("space-cfg.json") }

func spLoadCfg() spCfg {
	c := spCfg{TrashAutoDays: 30, GrowthWarnGB: 50}
	if b, err := os.ReadFile(spCfgPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.TrashAutoDays < 0 {
		c.TrashAutoDays = 0
	}
	if c.GrowthWarnGB < 0 {
		c.GrowthWarnGB = 0
	}
	return c
}

func spSaveCfg(c spCfg) error { return writeFileJSON(spCfgPath(), c) }

/* ---------------- 回收站 ---------------- */

type spTrashItem struct {
	ID         string `json:"trash"`
	Vol        string `json:"vol"`
	Name       string `json:"name"`
	Original   string `json:"original"`
	Size       int64  `json:"size"`
	IsDir      bool   `json:"is_dir"`
	At         string `json:"at"`
	AtUnix     int64  `json:"at_unix"`
	Notified   bool   `json:"notified"`
	NotifiedAt int64  `json:"notified_at"`
}

type spTrashStore struct {
	Items []spTrashItem `json:"items"`
}

var (
	spTrashMu sync.Mutex
	spTrashOK bool
	spTrashD  = &spTrashStore{}
)

func spTrashIndexPath() string { return dataPath("space-trash.json") }

func spTrashDir(id string) string { return dataPath(filepath.Join("space-trash", id)) }

func spTrashLoad() {
	if spTrashOK {
		return
	}
	if b, err := os.ReadFile(spTrashIndexPath()); err == nil {
		_ = json.Unmarshal(b, spTrashD)
	}
	spTrashOK = true
}

func spTrashSave() error { return writeFileJSON(spTrashIndexPath(), spTrashD) }

func spTrashStat() (int, int64) {
	spTrashLoad()
	n := len(spTrashD.Items)
	var b int64
	for _, it := range spTrashD.Items {
		b += it.Size
	}
	return n, b
}

func spPathAllowed(p string, mount string) error {
	if !strings.HasPrefix(p, mount+"/") {
		return errors.New("只能操作这个存储卷里的文件")
	}
	if p == mount {
		return errors.New("不能对整个存储卷操作")
	}
	if strings.Count(strings.Trim(p, "/"), "/") < 1 {
		return errors.New("路径不合法")
	}
	// 本应用自己的数据目录（分析缓存、回收站）不参与
	if strings.HasPrefix(p, dataDir) {
		return errors.New("这是XPanel自己的数据目录，不能动")
	}
	return nil
}

// 目录体积（限流：最多看 5 万个文件或 3 秒，够用来显示）
func spDirSize(p string) int64 {
	var total int64
	var n int
	deadline := time.Now().Add(3 * time.Second)
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		n++
		if n > 50000 || time.Now().After(deadline) {
			return errors.New("stop")
		}
		if fi, e := d.Info(); e == nil {
			total += fi.Size()
		}
		return nil
	})
	return total
}

func spCopyRec(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if fi.IsDir() {
		if err := os.MkdirAll(dst, fi.Mode().Perm()); err != nil {
			return err
		}
		ents, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if err := spCopyRec(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
	}
	if !fi.Mode().IsRegular() {
		return errors.New("只移动普通文件与目录")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

// 跨设备（EXDEV）时 rename 会失败，退化成复制 + 删除
func spMove(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	err := os.Rename(src, dst)
	if err == nil {
		return nil
	}
	var le *os.LinkError
	if errors.As(err, &le) && errors.Is(le.Err, syscall.EXDEV) {
		if err := spCopyRec(src, dst); err != nil {
			_ = os.RemoveAll(dst)
			return err
		}
		return os.RemoveAll(src)
	}
	return err
}

func spTrashMove(paths []string) (int, []string) {
	spTrashLoad()
	moved := 0
	skipped := []string{}
	vols := clVolumes()
	for i, raw := range paths {
		p := filepath.Clean(strings.TrimSpace(raw))
		okPath := false
		for _, v := range vols {
			if spPathAllowed(p, v) == nil {
				okPath = true
				break
			}
		}
		if !okPath {
			skipped = append(skipped, filepath.Base(p)+"：路径不在允许范围")
			continue
		}
		fi, err := os.Lstat(p)
		if err != nil {
			skipped = append(skipped, filepath.Base(p)+"：文件不存在")
			continue
		}
		vol := ""
		for _, v := range vols {
			if strings.HasPrefix(p, v+"/") {
				vol = v
				break
			}
		}
		id := fmt.Sprintf("%d-%d", time.Now().Unix(), i)
		size := fi.Size()
		if fi.IsDir() {
			size = spDirSize(p)
		}
		dst := filepath.Join(spTrashDir(id), "payload")
		if err := spMove(p, dst); err != nil {
			_ = os.RemoveAll(spTrashDir(id))
			skipped = append(skipped, filepath.Base(p)+"："+spErrText(err))
			continue
		}
		now := time.Now()
		spTrashD.Items = append(spTrashD.Items, spTrashItem{
			ID: id, Vol: vol, Name: fi.Name(), Original: p, Size: size,
			IsDir: fi.IsDir(), At: now.Format("2006-01-02 15:04"), AtUnix: now.Unix(),
		})
		moved++
	}
	if moved > 0 {
		_ = spTrashSave()
	}
	return moved, skipped
}

func spErrText(err error) string {
	s := err.Error()
	switch {
	case strings.Contains(s, "permission denied"):
		return "没有权限"
	case strings.Contains(s, "device or resource busy"):
		return "文件正在被使用"
	case strings.Contains(s, "no space left"):
		return "磁盘空间不足"
	}
	if len(s) > 80 {
		s = s[:80]
	}
	return s
}

func spTrashRestore(id string) (string, error) {
	spTrashLoad()
	idx := -1
	for i, it := range spTrashD.Items {
		if it.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", errors.New("回收站里没有这一项（可能已经清空）")
	}
	it := spTrashD.Items[idx]
	src := filepath.Join(spTrashDir(it.ID), "payload")
	if _, err := os.Lstat(src); err != nil {
		// 内容已经不在了，顺手把记录清掉
		spTrashD.Items = append(spTrashD.Items[:idx], spTrashD.Items[idx+1:]...)
		_ = spTrashSave()
		return "", errors.New("回收站里的文件已经不在了，记录已清理")
	}
	if _, err := os.Lstat(it.Original); err == nil {
		return "", errors.New("原位置已经有同名文件了，先处理它再还原")
	}
	if err := os.MkdirAll(filepath.Dir(it.Original), 0o755); err != nil {
		return "", err
	}
	if err := spMove(src, it.Original); err != nil {
		return "", err
	}
	_ = os.RemoveAll(spTrashDir(it.ID))
	spTrashD.Items = append(spTrashD.Items[:idx], spTrashD.Items[idx+1:]...)
	if err := spTrashSave(); err != nil {
		return "", err
	}
	return "已还原到 " + it.Original, nil
}

func spTrashPurge(mount string) (int, int64) {
	spTrashLoad()
	keep := spTrashD.Items[:0]
	var n int
	var freed int64
	for _, it := range spTrashD.Items {
		if mount == "" || it.Vol == mount {
			_ = os.RemoveAll(spTrashDir(it.ID))
			n++
			freed += it.Size
			continue
		}
		keep = append(keep, it)
	}
	spTrashD.Items = keep
	_ = spTrashSave()
	return n, freed
}

// 回收站保留策略：超期先标记通知一次，12 小时后再删（和牛管家一致，不留「已经删了才发现」）
func spTrashAuto() {
	c := spLoadCfg()
	if c.TrashAutoDays <= 0 {
		return
	}
	spTrashLoad()
	now := time.Now()
	changed := false
	keep := spTrashD.Items[:0]
	for _, it := range spTrashD.Items {
		age := now.Sub(time.Unix(it.AtUnix, 0))
		limit := time.Duration(c.TrashAutoDays) * 24 * time.Hour
		if age <= limit {
			keep = append(keep, it)
			continue
		}
		if !it.Notified {
			it.Notified = true
			it.NotifiedAt = now.Unix()
			keep = append(keep, it)
			changed = true
			addNotify("warn", "回收站要自动清理了",
				"「"+it.Name+"」在回收站已超过 "+strconv.Itoa(c.TrashAutoDays)+" 天，明天会自动删除，要留就现在还原。",
				"space", "sp-trash:"+it.ID)
			continue
		}
		if now.Unix()-it.NotifiedAt < 12*3600 {
			keep = append(keep, it)
			continue
		}
		_ = os.RemoveAll(spTrashDir(it.ID))
		changed = true
	}
	spTrashD.Items = keep
	if changed {
		_ = spTrashSave()
	}
}

/* ---------------- 接口 ---------------- */

func apiSpOverview(w http.ResponseWriter, r *http.Request) {
	spTrashAuto()
	c := spLoadCfg()
	vols := spVolList()
	analyzed := false
	for i := range vols {
		if p, text, running := spProgOf(vols[i].Mount); running {
			vols[i].State = "scanning"
			vols[i].Progress = p
			vols[i].ProgressText = text
			continue
		}
		cf := spLoadCache(vols[i].Mount)
		if cf == nil || cf.Sum == nil {
			vols[i].State = "never"
			continue
		}
		analyzed = true
		vols[i].ScannedAt = cf.Sum.ScannedAt
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", cf.Sum.ScannedAt, time.Local); err == nil && time.Since(t) > 24*time.Hour {
			vols[i].State = "stale"
		} else {
			vols[i].State = "fresh"
		}
	}
	n, b := spTrashStat()
	ok(w, map[string]any{
		"vols":            vols,
		"analyzed_before": analyzed,
		"keep_days":       c.TrashAutoDays,
		"growth_warn_gb":  c.GrowthWarnGB,
		"trash":           map[string]any{"count": n, "bytes": b},
	})
}

func apiSpSummary(w http.ResponseWriter, r *http.Request) {
	mount := filepath.Clean(r.URL.Query().Get("path"))
	if mount == "" || mount == "." {
		vols := clVolumes()
		if len(vols) == 0 {
			fail(w, errString("没有识别到存储卷"))
			return
		}
		mount = vols[0]
	}
	if !spIsVol(mount) {
		fail(w, errString("只能分析存储卷"))
		return
	}
	cf := spLoadCache(mount)
	prog, text, running := spProgOf(mount)
	if cf == nil || cf.Sum == nil {
		ok(w, map[string]any{"need_scan": true, "scanning": running, "progress": prog, "progress_text": text})
		return
	}
	sum := cf.Sum
	sum.Never = false
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", sum.ScannedAt, time.Local); err == nil {
		sum.Stale = time.Since(t) > 24*time.Hour
	}
	if sum.CatFiles == nil {
		sum.CatFiles = map[string][]spFile{}
	}
	ok(w, sum)
}

func apiSpScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, errString("请用 POST"))
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	mount := filepath.Clean(strings.TrimSpace(body.Path))
	if mount == "" || mount == "." {
		if vols := clVolumes(); len(vols) > 0 {
			mount = vols[0]
		}
	}
	if err := spScanAsync(mount); err != nil {
		fail(w, err)
		return
	}
	ok(w, map[string]any{"started": true, "path": mount})
}

func apiSpTrash(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, errString("请求格式不对"))
			return
		}
		if len(body.Paths) == 0 {
			fail(w, errString("没有选中任何文件"))
			return
		}
		if len(body.Paths) > 500 {
			body.Paths = body.Paths[:500]
		}
		moved, skipped := spTrashMove(body.Paths)
		ok(w, map[string]any{"moved": moved, "skipped": skipped})
		return
	}
	mount := filepath.Clean(r.URL.Query().Get("mount"))
	spTrashLoad()
	list := []spTrashItem{}
	var sum int64
	for _, it := range spTrashD.Items {
		if mount != "" && mount != "." && it.Vol != mount {
			continue
		}
		list = append(list, it)
		sum += it.Size
	}
	sort.Slice(list, func(i, j int) bool { return list[i].AtUnix > list[j].AtUnix })
	ok(w, map[string]any{"list": list, "count": len(list), "bytes": sum})
}

func apiSpTrashRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, errString("请用 POST"))
		return
	}
	var body struct {
		Trash string `json:"trash"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	msg, err := spTrashRestore(body.Trash)
	if err != nil {
		fail(w, err)
		return
	}
	ok(w, map[string]any{"message": msg})
}

func apiSpTrashPurge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		fail(w, errString("请用 POST"))
		return
	}
	var body struct {
		Mount string `json:"mount"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	n, freed := spTrashPurge(filepath.Clean(body.Mount))
	ok(w, map[string]any{"message": "已永久删除 " + strconv.Itoa(n) + " 项，释放 " + fmtBytes(uint64(freed)), "count": n, "bytes": freed})
}

func apiSpMaint(w http.ResponseWriter, r *http.Request) {
	spTrashAuto()
	c := spLoadCfg()
	if r.Method == http.MethodPost {
		var body struct {
			TrashAutoDays *int  `json:"trash_auto_days"`
			GrowthWarnGB  *int  `json:"dir_growth_warn_gb"`
			AutoScan      *bool `json:"space_auto_scan"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, errString("请求格式不对"))
			return
		}
		if body.TrashAutoDays != nil {
			if *body.TrashAutoDays < 0 {
				*body.TrashAutoDays = 0
			}
			c.TrashAutoDays = *body.TrashAutoDays
		}
		if body.GrowthWarnGB != nil {
			if *body.GrowthWarnGB < 0 {
				*body.GrowthWarnGB = 0
			}
			c.GrowthWarnGB = *body.GrowthWarnGB
		}
		if body.AutoScan != nil {
			c.AutoScan = *body.AutoScan
		}
		if err := spSaveCfg(c); err != nil {
			fail(w, err)
			return
		}
	}
	ok(w, map[string]any{
		"trash_auto_days":    c.TrashAutoDays,
		"dir_growth_warn_gb": c.GrowthWarnGB,
		"space_auto_scan":    c.AutoScan,
		"growth":             spGrowthOut(),
	})
}

/* ---------------- 后台：自动分析 + 增长提醒 ---------------- */

// 每周一 03:00 之后自动分析一遍（只有开关打开才跑）；同时检查一周增长有没有超过阈值
func startSpaceCron() {
	go func() {
		time.Sleep(5 * time.Second)
		for {
			func() {
				c := spLoadCfg()
				now := time.Now()
				week := spWeekOf(now)
				if c.AutoScan && now.Weekday() == time.Monday && now.Hour() >= 3 && c.LastScan != week {
					for _, m := range clVolumes() {
						if err := spScanAsync(m); err == nil {
							// 同一个卷扫完再扫下一个，别同时读盘
							for i := 0; i < 300; i++ {
								if _, _, running := spProgOf(m); !running {
									break
								}
								time.Sleep(2 * time.Second)
							}
						}
					}
					c.LastScan = week
					_ = spSaveCfg(c)
				}
				// 增长提醒：本周比上周涨过阈值就写一条通知
				if c.GrowthWarnGB > 0 {
					out := spGrowthOut()
					if len(out) >= 2 {
						last := out[len(out)-1]
						for _, v := range last.Vols {
							if v.Delta >= int64(c.GrowthWarnGB)<<30 {
								addNotify("warn", "存储增长偏快",
									spVolName(v.Mount)+" 本周涨了 "+fmtBytes(uint64(v.Delta))+"，超过提醒线 "+strconv.Itoa(c.GrowthWarnGB)+" GB，去空间分析看看是谁。",
									"space?tab=grow", "sp-grow:"+v.Mount+":"+last.Week)
							}
						}
					}
				}
			}()
			time.Sleep(30 * time.Minute)
		}
	}()
}
