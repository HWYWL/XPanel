package main

/* macOS 上那些「Linux 靠 /proc、它靠 sysctl」的基础读数。
   面板的所有采集都写在 Linux 的假设上（/proc/stat、/proc/meminfo、/proc/<pid>），
   在 Mac 上这些路径根本不存在，于是页面会静默显示 0。这里把最常用的几项
   用 BSD 工具补出来，其余的（单进程 IO、进程网络速率）Mac 上拿不到就显示空，
   不编数字。 */

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// bsdCPUStat macOS 没有 /proc/stat，也没有 FreeBSD 那个 kern.cp_time，
// 拿不到真正的「累计 tick」。调用方要的是两次采样的差值，所以这里造一条
// 单调递增的伪累计序列：总时间 = 进程启动以来的毫秒数，空闲部分按最近一次
// 测到的空闲比例折算。差值算出来的占比就是真占用率。
func bsdCPUStat() cpuStat {
	bsdCPUMu.Lock()
	defer bsdCPUMu.Unlock()
	if time.Since(bsdCPUAt) > 3*time.Second {
		if idle, ok := bsdIdlePercent(); ok {
			bsdIdlePct = idle
		}
		bsdCPUAt = time.Now()
	}
	total := uint64(time.Since(bsdCPUStart).Milliseconds())
	return cpuStat{total: total, idle: uint64(float64(total) * bsdIdlePct / 100)}
}

var (
	bsdCPUMu    sync.Mutex
	bsdCPUStart = time.Now()
	bsdIdlePct  = 100.0
	bsdCPUAt    time.Time
)

// bsdIdlePercent 用 ps 的每进程 %cpu 之和除以核数估算整机占用，
// 比 top -l 2（要等两秒）快得多，够画进度条用。
func bsdIdlePercent() (float64, bool) {
	out, err := runCmd("ps", "-A", "-o", "pcpu=")
	if err != nil {
		return 0, false
	}
	sum := 0.0
	for _, line := range strings.Split(out, "\n") {
		v, err := strconv.ParseFloat(strings.TrimSpace(line), 64)
		if err == nil {
			sum += v
		}
	}
	cores := float64(bsdCores())
	if cores <= 0 {
		cores = 1
	}
	busy := sum / cores
	if busy < 0 {
		busy = 0
	}
	if busy > 100 {
		busy = 100
	}
	return 100 - busy, true
}

// bsdMemInfo 总量来自 hw.memsize，可用内存按 macOS 自己的口径算：
// free + inactive + speculative + purgeable（wired 与 compressed 不能算可用）
func bsdMemInfo() MemInfo {
	var m MemInfo
	if out, err := runCmd("sysctl", "-n", "hw.memsize"); err == nil {
		m.Total, _ = strconv.ParseUint(strings.TrimSpace(out), 10, 64)
	}
	out, err := runCmd("vm_stat")
	if err != nil {
		return m
	}
	pageSize := uint64(4096)
	vals := map[string]uint64{}
	for i, line := range strings.Split(out, "\n") {
		if i == 0 {
			if j := strings.Index(line, "page size of "); j >= 0 {
				rest := line[j+len("page size of "):]
				if k := strings.Index(rest, " bytes"); k > 0 {
					if v, err := strconv.ParseUint(rest[:k], 10, 64); err == nil && v > 0 {
						pageSize = v
					}
				}
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		num := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "."))
		if n, err := strconv.ParseUint(num, 10, 64); err == nil {
			vals[strings.TrimSpace(k)] = n
		}
	}
	free := vals["Pages free"]
	m.Free = free * pageSize
	m.Available = (free + vals["Pages inactive"] + vals["Pages speculative"] + vals["Pages purgeable"]) * pageSize
	m.Cached = vals["Pages purgeable"] * pageSize
	if m.Total > 0 {
		if m.Available > m.Total {
			m.Available = m.Total
		}
		m.Used = m.Total - m.Available
		m.Percent = round2(float64(m.Used) / float64(m.Total) * 100)
	}
	// 交换分区：vm.swapusage 是 "total = 2048.00M  used = 0.00M  free = ..."
	if sw, err := runCmd("sysctl", "-n", "vm.swapusage"); err == nil {
		m.SwapTotal = bsdSwapBytes(sw, "total")
		m.SwapUsed = bsdSwapBytes(sw, "used")
	}
	return m
}

func bsdSwapBytes(s, key string) uint64 {
	i := strings.Index(s, key+" = ")
	if i < 0 {
		return 0
	}
	f := strings.Fields(s[i+len(key)+3:])
	if len(f) == 0 {
		return 0
	}
	mult := uint64(1)
	switch {
	case strings.HasSuffix(f[0], "G"):
		mult, f[0] = 1<<30, strings.TrimSuffix(f[0], "G")
	case strings.HasSuffix(f[0], "M"):
		mult, f[0] = 1<<20, strings.TrimSuffix(f[0], "M")
	case strings.HasSuffix(f[0], "K"):
		mult, f[0] = 1<<10, strings.TrimSuffix(f[0], "K")
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return uint64(v * float64(mult)) // 512.50M 要先乘再取整，先取整会把 .5 丢掉
}

func bsdCores() int {
	if out, err := runCmd("sysctl", "-n", "hw.ncpu"); err == nil {
		if v, e := strconv.Atoi(strings.TrimSpace(out)); e == nil && v > 0 {
			return v
		}
	}
	return 0
}

func bsdCPUModel() string {
	if out, err := runCmd("sysctl", "-n", "machdep.cpu.brand_string"); err == nil {
		if s := strings.TrimSpace(out); s != "" {
			return s
		}
	}
	// Apple Silicon 没有 brand_string，用芯片型号 + 核数
	chip, _ := runCmd("sysctl", "-n", "machdep.cpu.brand")
	chip = strings.TrimSpace(chip)
	if chip == "" {
		if out, err := runCmd("sysctl", "-n", "hw.model"); err == nil {
			chip = strings.TrimSpace(out)
		}
	}
	if chip == "" {
		return "—"
	}
	return chip
}

func bsdUptime() float64 {
	out, err := runCmd("sysctl", "-n", "kern.boottime")
	if err != nil {
		return 0
	}
	i := strings.Index(out, "sec = ")
	if i < 0 {
		return 0
	}
	rest := out[i+len("sec = "):]
	end := strings.IndexAny(rest, ", ")
	if end > 0 {
		rest = rest[:end]
	}
	boot, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
	if err != nil || boot <= 0 {
		return 0
	}
	now, err := runCmd("date", "+%s")
	if err != nil {
		return 0
	}
	cur, _ := strconv.ParseInt(strings.TrimSpace(now), 10, 64)
	if cur <= boot {
		return 0
	}
	return float64(cur - boot)
}

// bsdProcs 用 ps 列进程。macOS 的 ps 没有 /proc 那样的累计 tick 与 starttime，
// CPU 直接用 ps 自己算好的 pcpu（它的口径也是「自进程启动以来的平均」，
// 与 Linux 侧两帧差值的瞬时值不完全一致，但排序够用）。
func bsdProcs(limit int) []ProcRow {
	out, err := runCmd("ps", "-axo", "pid=,ppid=,user=,pcpu=,pmem=,rss=,state=,comm=")
	if err != nil {
		return nil
	}
	rows := make([]ProcRow, 0, 128)
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 8 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		ppid, _ := strconv.Atoi(f[1])
		cpu, _ := strconv.ParseFloat(f[3], 64)
		memPct, _ := strconv.ParseFloat(f[4], 64)
		rssKB, _ := strconv.ParseUint(f[5], 10, 64)
		comm := strings.Join(f[7:], " ")
		rows = append(rows, ProcRow{
			PID: pid, PPID: ppid, User: f[2], CPU: round2(cpu), MemPct: round2(memPct),
			MemRSS: rssKB * 1024, State: bsdProcState(f[6]), Comm: comm, Args: comm,
		})
	}
	sortProcsByCPU(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

// bsdProcState ps 的 state 是 Ss+/R 这类组合字母，取首字母对齐 Linux 的 R/S/D/Z/T
func bsdProcState(s string) string {
	if s == "" {
		return "?"
	}
	switch c := s[0]; c {
	case 'R', 'S', 'D', 'Z', 'T', 'I':
		return string(c)
	}
	return "S"
}

// sortProcsByCPU 与 topProcs 的排序口径一致：CPU 高的在前，其次吃内存多的
func sortProcsByCPU(rows []ProcRow) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].CPU != rows[j].CPU {
			return rows[i].CPU > rows[j].CPU
		}
		return rows[i].MemRSS > rows[j].MemRSS
	})
}
