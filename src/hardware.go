package main

import (
	"os"
	"strconv"
	"strings"
)

func cpuCache() string {
	paths, _ := os.ReadDir("/sys/devices/system/cpu/cpu0/cache")
	var size uint64
	for _, p := range paths {
		b, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cache/" + p.Name() + "/size")
		if err != nil {
			continue
		}
		s := strings.TrimSpace(string(b))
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
	paths, _ := os.ReadDir("/sys/devices/system/cpu/cpu0/cpufreq")
	for _, p := range paths {
		if p.Name() == "cpuinfo_max_freq" {
			b, err := os.ReadFile("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")
			if err == nil {
				if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
					return round2(v / 1000)
				}
			}
		}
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

