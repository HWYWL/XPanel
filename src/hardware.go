package main

import (
	"strconv"
	"strings"
)

func cpuCache() string {
	// 缓存层级固定在 cpu0/cache/index0..4；这几个路径已在 hwPrefetchStatic 里一起预取了，
	// 省掉一次 readdir，也省掉本地再发一条 cat 命令
	paths := make([]string, 0, 5)
	for i := 0; i < 5; i++ {
		paths = append(paths, "/sys/devices/system/cpu/cpu0/cache/index"+strconv.Itoa(i)+"/size")
	}
	var size uint64
	for _, p := range paths {
		b, err := hostReadFile(p)
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
		if s == "" {
			continue
		}
		mult := uint64(1)
		if strings.HasSuffix(s, "K") {
			mult, s = 1024, strings.TrimSuffix(s, "K")
		} else if strings.HasSuffix(s, "M") {
			mult, s = 1024*1024, strings.TrimSuffix(s, "M")
		}
		if v, err := strconv.ParseUint(s, 10, 64); err == nil {
			size += v * mult
		}
	}
	if size == 0 {
		return "—"
	}
	return fmtBytes(size)
}

func cpuMaxFreq() float64 {
	b, err := hostReadFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")
	if err != nil {
		return 0
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
		return round2(v / 1000)
	}
	return 0
}

// ---------------- 服务进程 ----------------

type Unit struct {
	Name   string `json:"name"`
	Load   string `json:"load"`
	Active string `json:"active"`
	Sub    string `json:"sub"`
	Desc   string `json:"desc"`
}

func systemdUnits() []Unit {
	out, err := runCmd("systemctl", "list-units", "--type=service", "--all", "--no-legend", "--no-pager", "--plain")
	if err != nil && out == "" {
		return nil
	}
	var rows []Unit
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		name := strings.TrimPrefix(f[0], "●")
		if !strings.Contains(name, ".") {
			continue
		}
		desc := strings.Join(f[4:], " ")
		rows = append(rows, Unit{Name: name, Load: f[1], Active: f[2], Sub: f[3], Desc: desc})
	}
	return rows
}
