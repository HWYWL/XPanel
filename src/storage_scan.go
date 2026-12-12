package main

import (
	"encoding/json"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

/* ================= 磁盘工具：坏道扫描 / 测速 / 文件校验 =================
   全部只读，不改动盘上的数据。 */

type stScan struct {
	Dev       string   `json:"dev"`
	DevLabel  string   `json:"dev_label"`
	BlockSize int64    `json:"block_size"`
	Total     int64    `json:"total"`
	Scanned   int64    `json:"scanned"`
	Running   bool     `json:"running"`
	Paused    bool     `json:"paused"`
	Done      bool     `json:"done"`
	Stopped   bool     `json:"stopped"`
	Pct       float64  `json:"pct"`
	Levels    [5]int64 `json:"levels"`
	Cells     []int    `json:"cells"`
	BadList   []string `json:"bad_list"`
	WorstMs   float64  `json:"worst_ms"`
	AvgMs     float64  `json:"avg_ms"`
	Speed     float64  `json:"speed"`
	Elapsed   float64  `json:"elapsed"`
	ETA       float64  `json:"eta"`
	Err       string   `json:"err"`
	RangeMode string   `json:"range_mode"`
	RangeFrom int64    `json:"range_from"`
	RangeTo   int64    `json:"range_to"`
	StartedAt int64    `json:"started_at"`
}

var (
	stScanMu    sync.Mutex
	stScanCur   = stScan{Levels: [5]int64{}, Cells: make([]int, 0), BadList: []string{}}
	stScanStop  bool
	stScanPause bool
	stScanGen   int
)

const stScanCells = 160

func stDevSizeBytes(dev string) int64 {
	s := stReadStr(filepath.Join("/sys/block", dev, "size"))
	v, _ := strconv.ParseInt(s, 10, 64)
	return v * 512
}

func stLevelOfMBps(mbps float64) int {
	switch {
	case mbps >= 100:
		return 0
	case mbps >= 50:
		return 1
	case mbps >= 20:
		return 2
	case mbps >= 5:
		return 3
	}
	return 4
}

func apiStScan(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("磁盘扫描"); err != nil {
		fail(w, err)
		return
	}
	if r.Method == "POST" {
		var in struct {
			Action    string `json:"action"`
			Dev       string `json:"dev"`
			Block     int64  `json:"block"`
			RangeMode string `json:"range_mode"`
			StartGb   int64  `json:"start_gb"`
			EndGb     int64  `json:"end_gb"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch in.Action {
		case "start":
			if err := stScanStart(in.Dev, in.Block, in.RangeMode, in.StartGb, in.EndGb); err != nil {
				fail(w, err)
				return
			}
		case "pause":
			stScanMu.Lock()
			stScanPause = true
			stScanCur.Paused = true
			stScanMu.Unlock()
		case "resume":
			stScanMu.Lock()
			stScanPause = false
			stScanCur.Paused = false
			stScanMu.Unlock()
		case "stop":
			stScanMu.Lock()
			stScanStop = true
			stScanPause = false
			stScanMu.Unlock()
		}
	}
	stScanMu.Lock()
	out := stScanCur
	out.Cells = append([]int{}, stScanCur.Cells...)
	out.BadList = append([]string{}, stScanCur.BadList...)
	stScanMu.Unlock()
	ok(w, out)
}

func stScanStart(dev string, block int64, rangeMode string, startGb, endGb int64) error {
	if dev == "" {
		return errText("请选择要检测的磁盘")
	}
	if block < 512*1024 {
		block = 4 * 1024 * 1024
	}
	size := stDevSizeBytes(dev)
	if size <= 0 {
		return errText("读不到这块盘的容量")
	}
	from, to := int64(0), size
	if rangeMode == "custom" {
		from = startGb * 1024 * 1024 * 1024
		to = endGb * 1024 * 1024 * 1024
		if to <= 0 || to > size {
			to = size
		}
		if from < 0 || from >= to {
			return errText("指定的范围不对，起始要小于结束")
		}
		// 按块对齐
		from = from / block * block
	}
	stScanMu.Lock()
	if stScanCur.Running {
		stScanMu.Unlock()
		return errText("已经有一个检测在跑，先停掉它")
	}
	stScanGen++
	gen := stScanGen
	stScanStop = false
	stScanPause = false
	empty := make([]int, stScanCells)
	for i := range empty {
		empty[i] = -1 // -1 = 还没扫到，前端画灰色；0 是「优秀」，不能混
	}
	stScanCur = stScan{
		Dev: dev, DevLabel: dev, BlockSize: block,
		Total: to - from, Running: true, Cells: empty,
		BadList: []string{}, Levels: [5]int64{}, RangeMode: rangeMode,
		RangeFrom: from, RangeTo: to, StartedAt: time.Now().Unix(),
	}
	stScanMu.Unlock()
	go stScanRun(gen, dev, block, from, to)
	return nil
}

func stScanRun(gen int, dev string, block, from, to int64) {
	f, err := os.Open("/dev/" + dev)
	if err != nil {
		stScanMu.Lock()
		stScanCur.Running = false
		stScanCur.Err = "打不开设备：" + err.Error() + "（多半是权限不够）"
		stScanMu.Unlock()
		return
	}
	defer f.Close()

	buf := make([]byte, block)
	pos := from
	start := time.Now()
	var pausedAt time.Time
	var pausedTotal time.Duration
	var totalMs, worstMs float64
	var samples int64
	var lastUpd = time.Now()
	var lastPos = pos

	for pos < to {
		stScanMu.Lock()
		stop := stScanStop
		pause := stScanPause
		genOK := gen == stScanGen
		stScanMu.Unlock()
		if !genOK {
			return
		}
		if stop {
			stScanMu.Lock()
			stScanCur.Running = false
			stScanCur.Stopped = !stScanCur.Done
			stScanMu.Unlock()
			return
		}
		if pause {
			if pausedAt.IsZero() {
				pausedAt = time.Now()
			}
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if !pausedAt.IsZero() {
			pausedTotal += time.Since(pausedAt)
			pausedAt = time.Time{}
		}

		want := block
		if to-pos < want {
			want = to - pos
		}
		t0 := time.Now()
		n, rerr := f.ReadAt(buf[:want], pos)
		dur := time.Since(t0)
		if n <= 0 {
			stScanMu.Lock()
			stScanCur.Running = false
			stScanCur.Err = "读取中断：" + stErrStr(rerr)
			stScanMu.Unlock()
			return
		}
		pos += int64(n)

		ms := float64(dur.Microseconds()) / 1000
		mbps := float64(n) / dur.Seconds() / (1024 * 1024)
		lv := stLevelOfMBps(mbps)
		totalMs += ms
		samples++
		if ms > worstMs {
			worstMs = ms
		}

		stScanMu.Lock()
		stScanCur.Scanned = pos - from
		stScanCur.Levels[lv]++
		cell := int(float64(pos-from) / float64(to-from) * float64(stScanCells))
		if cell >= stScanCells {
			cell = stScanCells - 1
		}
		if lv > stScanCur.Cells[cell] {
			stScanCur.Cells[cell] = lv
		}
		if lv >= 4 && len(stScanCur.BadList) < 20 {
			gb := float64(pos-from) / (1024 * 1024 * 1024)
			stScanCur.BadList = append(stScanCur.BadList,
				"第 "+strconv.FormatFloat(gb, 'f', 1, 64)+" GB 处读取只有 "+
					strconv.FormatFloat(mbps, 'f', 1, 64)+" MB/s")
		}
		if time.Since(lastUpd) > 400*time.Millisecond {
			el := time.Since(start) - pausedTotal
			if pausedAt.IsZero() {
				stScanCur.Elapsed = el.Seconds()
				if el.Seconds() > 0 {
					sp := float64(pos-lastPos) / el.Seconds()
					_ = sp
				}
				avgBytes := float64(stScanCur.Scanned) / el.Seconds()
				stScanCur.Speed = avgBytes / (1024 * 1024)
				if avgBytes > 0 {
					stScanCur.ETA = float64(to-pos) / avgBytes
				}
			}
			stScanCur.Pct = round2(float64(stScanCur.Scanned) / float64(stScanCur.Total) * 100)
			stScanCur.AvgMs = totalMs / float64(samples)
			stScanCur.WorstMs = worstMs
			lastUpd = time.Now()
			lastPos = pos
		}
		stScanMu.Unlock()
	}

	stScanMu.Lock()
	el := time.Since(start) - pausedTotal
	stScanCur.Running = false
	stScanCur.Done = true
	stScanCur.Pct = 100
	stScanCur.Elapsed = el.Seconds()
	stScanCur.AvgMs = totalMs / float64(max64(samples, 1))
	stScanCur.WorstMs = worstMs
	if el.Seconds() > 0 {
		stScanCur.Speed = float64(stScanCur.Scanned) / el.Seconds() / (1024 * 1024)
	}
	if stScanCur.Cells == nil {
		stScanCur.Cells = make([]int, stScanCells)
	}
	stScanMu.Unlock()
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func stErrStr(e error) string {
	if e == nil {
		return "设备提前结束"
	}
	return e.Error()
}

/* ---------------- 测速 ---------------- */

type stSpeed struct {
	Dev         string    `json:"dev"`
	Kind        string    `json:"kind"`
	Running     bool      `json:"running"`
	Done        bool      `json:"done"`
	MBps        float64   `json:"mbps"`
	Peak        float64   `json:"peak"`
	Avg         float64   `json:"avg"`
	Read        int64     `json:"read"`
	Target      int64     `json:"target"`
	IOPS        float64   `json:"iops"`
	LatencyMs   float64   `json:"latency_ms"`
	Count       int       `json:"count"`
	TargetCount int       `json:"target_count"`
	Elapsed     float64   `json:"elapsed"`
	Curve       []float64 `json:"curve"`
	Direct      bool      `json:"direct"`
	Err         string    `json:"err"`
	Message     string    `json:"message"`
	StartedAt   int64     `json:"started_at"`
}

var (
	stSpMu  sync.Mutex
	stSpCur = stSpeed{Curve: []float64{}}
	stSpGen int
)

func apiStSpeed(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var in struct {
			Action string `json:"action"`
			Dev    string `json:"dev"`
			Kind   string `json:"kind"`
			SizeMb int64  `json:"size_mb"`
			Count  int    `json:"count"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Action == "start" {
			if err := stSpeedStart(in.Dev, in.Kind, in.SizeMb, in.Count); err != nil {
				fail(w, err)
				return
			}
		}
	}
	stSpMu.Lock()
	out := stSpCur
	out.Curve = append([]float64{}, stSpCur.Curve...)
	stSpMu.Unlock()
	ok(w, out)
}

func stSpeedStart(dev, kind string, sizeMb int64, count int) error {
	if dev == "" {
		return errText("请选择要测速的磁盘")
	}
	if kind == "" {
		kind = "seq_read"
	}
	if sizeMb <= 0 {
		sizeMb = 512
	}
	if count <= 0 {
		count = 2000
	}
	stSpMu.Lock()
	if stSpCur.Running {
		stSpMu.Unlock()
		return errText("测速正在跑，等它结束")
	}
	stSpGen++
	gen := stSpGen
	stSpCur = stSpeed{
		Dev: dev, Kind: kind, Running: true, Curve: []float64{},
		Target: sizeMb * 1024 * 1024, TargetCount: count, StartedAt: time.Now().Unix(),
	}
	stSpMu.Unlock()
	go stSpeedRun(gen, dev, kind, sizeMb*1024*1024, count)
	return nil
}

func stOpenDirect(path string) (*os.File, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECT, 0)
	if err != nil {
		f, err2 := os.Open(path)
		if err2 != nil {
			return nil, false
		}
		return f, false
	}
	return os.NewFile(uintptr(fd), path), true
}

func stAligned(n int) ([]byte, []byte) {
	raw := make([]byte, n+4096)
	p := uintptr(unsafe.Pointer(&raw[0]))
	off := int((4096 - p%4096) % 4096)
	return raw, raw[off : off+n]
}

func stSpeedRun(gen int, dev, kind string, target int64, count int) {
	f, direct := stOpenDirect("/dev/" + dev)
	if f == nil {
		stSpMu.Lock()
		stSpCur.Running = false
		stSpCur.Err = "打不开设备（多半是权限不够）"
		stSpMu.Unlock()
		return
	}
	defer f.Close()
	stSpMu.Lock()
	stSpCur.Direct = direct
	stSpMu.Unlock()

	size := stDevSizeBytes(dev)
	if size <= 0 {
		stSpMu.Lock()
		stSpCur.Running = false
		stSpCur.Err = "读不到设备容量"
		stSpMu.Unlock()
		return
	}
	if target > size {
		target = size
	}

	start := time.Now()
	if kind == "rand4k" {
		const bs = 4096
		raw, buf := stAligned(bs)
		_ = raw
		maxOff := size - bs
		if maxOff < bs {
			maxOff = bs
		}
		var latTotal float64
		for i := 0; i < count; i++ {
			stSpMu.Lock()
			okRun := gen == stSpGen && stSpCur.Running
			stSpMu.Unlock()
			if !okRun {
				return
			}
			off := rand.Int63n(maxOff/bs) * bs
			t0 := time.Now()
			n, err := f.ReadAt(buf, off)
			d := time.Since(t0)
			if n <= 0 {
				stSpMu.Lock()
				stSpCur.Running = false
				stSpCur.Err = "读取失败：" + stErrStr(err)
				stSpMu.Unlock()
				return
			}
			latTotal += float64(d.Microseconds()) / 1000
			if i%50 == 0 || i == count-1 {
				el := time.Since(start).Seconds()
				stSpMu.Lock()
				stSpCur.Count = i + 1
				stSpCur.Elapsed = el
				if el > 0 {
					stSpCur.IOPS = float64(i+1) / el
					stSpCur.LatencyMs = latTotal / float64(i+1)
				}
				stSpMu.Unlock()
			}
		}
		stSpMu.Lock()
		el := time.Since(start).Seconds()
		stSpCur.Running = false
		stSpCur.Done = true
		stSpCur.Elapsed = el
		if el > 0 {
			stSpCur.IOPS = float64(count) / el
		}
		stSpCur.LatencyMs = latTotal / float64(count)
		stSpCur.Message = stSpeedVerdict("rand4k", stSpCur.IOPS)
		stSpMu.Unlock()
		return
	}

	const chunk = 1024 * 1024
	raw, buf := stAligned(chunk)
	_ = raw
	var read int64
	var peak, sum float64
	var samples int
	lastSample := time.Now()
	lastBytes := int64(0)
	pos := int64(0)

	for read < target {
		stSpMu.Lock()
		okRun := gen == stSpGen && stSpCur.Running
		stSpMu.Unlock()
		if !okRun {
			return
		}
		want := int64(chunk)
		if target-read < want {
			want = target - read
		}
		if pos+want > size {
			pos = 0
		}
		n, err := f.ReadAt(buf[:want], pos)
		if n <= 0 {
			stSpMu.Lock()
			stSpCur.Running = false
			stSpCur.Err = "读取失败：" + stErrStr(err)
			stSpMu.Unlock()
			return
		}
		pos += int64(n)
		read += int64(n)

		if time.Since(lastSample) >= 200*time.Millisecond {
			dt := time.Since(lastSample).Seconds()
			inst := float64(read-lastBytes) / dt / (1024 * 1024)
			if inst > peak {
				peak = inst
			}
			sum += inst
			samples++
			stSpMu.Lock()
			stSpCur.MBps = inst
			stSpCur.Peak = peak
			stSpCur.Read = read
			stSpCur.Elapsed = time.Since(start).Seconds()
			if len(stSpCur.Curve) < 240 {
				stSpCur.Curve = append(stSpCur.Curve, round1(inst))
			}
			stSpMu.Unlock()
			lastSample = time.Now()
			lastBytes = read
		}
	}

	el := time.Since(start).Seconds()
	stSpMu.Lock()
	stSpCur.Running = false
	stSpCur.Done = true
	stSpCur.Read = read
	stSpCur.Elapsed = el
	if el > 0 {
		stSpCur.Avg = float64(read) / el / (1024 * 1024)
		stSpCur.MBps = stSpCur.Avg
	}
	if samples > 0 && sum/float64(samples) > peak {
		peak = sum / float64(samples)
	}
	stSpCur.Peak = peak
	stSpCur.Message = stSpeedVerdict("seq", stSpCur.Avg)
	stSpMu.Unlock()
}

func stSpeedVerdict(kind string, v float64) string {
	if kind == "rand4k" {
		switch {
		case v >= 20000:
			return "4K 随机读很快，属于主流 NVMe 水平"
		case v >= 5000:
			return "4K 随机读正常，日常小文件够用"
		case v >= 800:
			return "4K 随机读偏慢，小文件多时会有感知"
		default:
			return "4K 随机读很慢，可能不是 SSD，或者链路有问题"
		}
	}
	switch {
	case v >= 400:
		return "顺序读很快，属于 NVMe / 高速 SSD 水平"
	case v >= 120:
		return "顺序读正常，符合 SATA SSD 的预期"
	case v >= 60:
		return "顺序读一般，接近机械盘或低速盘的水平"
	case v > 0:
		return "顺序读偏慢，建议检查链路或盘的健康状况"
	}
	return ""
}

/* ---------------- 文件校验（btrfs scrub / zfs scrub） ---------------- */

type stScrub struct {
	Mount    string `json:"mount"`
	FS       string `json:"fs"`
	State    string `json:"state"`
	Duration string `json:"duration"`
	Total    string `json:"total"`
	Rate     string `json:"rate"`
	Errors   string `json:"errors"`
	Started  string `json:"started"`
	Err      string `json:"err"`
}

func stScrubStatus(mount string) stScrub {
	out := stScrub{Mount: mount}
	spaces := stSpaces()
	for _, s := range spaces {
		if s.Mount == mount {
			out.FS = s.FSType
		}
	}
	switch out.FS {
	case "btrfs":
		txt, err := runCmd("btrfs", "scrub", "status", "-d", mount)
		if err != nil && strings.TrimSpace(txt) == "" {
			out.Err = "读取校验状态失败"
			return out
		}
		for _, line := range strings.Split(txt, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "Status:"):
				out.State = strings.TrimSpace(strings.TrimPrefix(line, "Status:"))
			case strings.HasPrefix(line, "Duration:"):
				out.Duration = strings.TrimSpace(strings.TrimPrefix(line, "Duration:"))
			case strings.HasPrefix(line, "Total to scrub:"):
				out.Total = strings.TrimSpace(strings.TrimPrefix(line, "Total to scrub:"))
			case strings.HasPrefix(line, "Rate:"):
				out.Rate = strings.TrimSpace(strings.TrimPrefix(line, "Rate:"))
			case strings.HasPrefix(line, "Error summary:"):
				out.Errors = strings.TrimSpace(strings.TrimPrefix(line, "Error summary:"))
			case strings.HasPrefix(line, "Scrub started:"):
				out.Started = strings.TrimSpace(strings.TrimPrefix(line, "Scrub started:"))
			}
		}
		if out.State == "" {
			out.State = "未做过校验"
		}
	case "zfs":
		ds := strings.TrimPrefix(mount, "/")
		txt, err := runCmd("zpool", "status", "-P", ds)
		if err != nil {
			out.Err = "读取 ZFS 校验状态失败"
			return out
		}
		for _, line := range strings.Split(txt, "\n") {
			if strings.Contains(line, "scan:") {
				out.State = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "scan:"))
			}
		}
		if out.State == "" {
			out.State = "从未做过校验"
		}
	default:
		out.Err = out.FS + " 不支持在线校验"
	}
	return out
}

func apiStScrub(w http.ResponseWriter, r *http.Request) {
	mount := r.URL.Query().Get("mount")
	if r.Method == "POST" {
		var in struct {
			Mount  string `json:"mount"`
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		if in.Mount != "" {
			mount = in.Mount
		}
		if !stKnownMount(mount) {
			fail(w, errText("挂载点不在本机存储卷里"))
			return
		}
		switch in.Action {
		case "start":
			fs := stFSOf(mount)
			if fs == "btrfs" {
				if _, err := runCmd("btrfs", "scrub", "start", "-d", mount); err != nil {
					fail(w, errText("启动校验失败："+err.Error()))
					return
				}
			} else if fs == "zfs" {
				if _, err := runCmd("zpool", "scrub", strings.TrimPrefix(mount, "/")); err != nil {
					fail(w, errText("启动校验失败："+err.Error()))
					return
				}
			} else {
				fail(w, errText(fs+" 不支持在线校验"))
				return
			}
		case "cancel":
			if stFSOf(mount) == "btrfs" {
				_, _ = runCmd("btrfs", "scrub", "cancel", mount)
			}
		}
	}
	ok(w, stScrubStatus(mount))
}

func stFSOf(mount string) string {
	for _, s := range stSpaces() {
		if s.Mount == mount {
			return s.FSType
		}
	}
	return ""
}

func stKnownMount(mount string) bool {
	for _, s := range stSpaces() {
		if s.Mount == mount {
			return true
		}
	}
	return false
}

/* ---------------- 快照删除 ---------------- */

func apiStSnapDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		fail(w, errText("需要 POST"))
		return
	}
	var in struct {
		Mount string `json:"mount"`
		Path  string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if !stKnownMount(in.Mount) {
		fail(w, errText("挂载点不在本机存储卷里"))
		return
	}
	if in.Path == "" || strings.Contains(in.Path, "..") {
		fail(w, errText("快照路径不合法"))
		return
	}
	fs := stFSOf(in.Mount)
	var out string
	var err error
	switch fs {
	case "btrfs":
		out, err = runCmd("btrfs", "subvolume", "delete", filepath.Join(in.Mount, in.Path))
	case "zfs":
		out, err = runCmd("zfs", "destroy", in.Path)
	default:
		fail(w, errText(fs+" 不支持删除快照"))
		return
	}
	if err != nil {
		fail(w, errText(strings.TrimSpace(out+" "+err.Error())))
		return
	}
	ok(w, map[string]any{"deleted": in.Path})
}
