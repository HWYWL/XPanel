package main

import (
	"bufio"
	"net/http"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type DiskUsage struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	FSType  string  `json:"fstype"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Avail   uint64  `json:"avail"`
	Percent float64 `json:"percent"`
	Kind    string  `json:"kind"`
}

type DiskDev struct {
	Name       string  `json:"name"`
	Model      string  `json:"model"`
	Serial     string  `json:"serial"`
	Size       uint64  `json:"size"`
	Rotational bool    `json:"rotational"`
	Kind       string  `json:"kind"`
	Temp       float64 `json:"temp"`
	Health     string  `json:"health"`
	HealthNote string  `json:"health_note"`
	Wear       string  `json:"wear"`
	Mounts     string  `json:"mounts"`
	FSType     string  `json:"fstype"`
}

var realFS = map[string]bool{
	"ext4": true, "ext3": true, "xfs": true, "btrfs": true, "f2fs": true,
	"trimafs": true, "vfat": true, "ntfs": true, "exfat": true, "zfs": true,
}

func diskUsages() []DiskUsage {
	f, err := hostOpen("/proc/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []DiskUsage
	type cand struct{ dev, mount, fstype string }
	var cands []cand
	seen := map[string]bool{}
	seenDev := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		dev, mount, fstype := fields[0], fields[1], fields[2]
		if !realFS[fstype] || seen[mount] {
			continue
		}
		// 容器 overlay 挂载不该出现在「磁盘」列表里
		if strings.HasPrefix(mount, filepath.Join(plat.DockerDir, "overlay2")) ||
			strings.HasPrefix(mount, plat.DockerDir+"/") {
			continue
		}
		seen[mount] = true
		cands = append(cands, cand{dev, mount, fstype})
	}
	if len(cands) == 0 {
		return nil
	}
	// 容量一次问完：远端每条 df/stat 都是一次网络往返，逐个问会明显拖慢磁盘页
	mounts := make([]string, 0, len(cands))
	for _, c := range cands {
		mounts = append(mounts, c.mount)
	}
	stats := hostFSStats(mounts)
	for _, c := range cands {
		st, ok := stats[c.mount]
		if !ok || st.Total == 0 {
			continue
		}
		d := DiskUsage{
			Mount: c.mount, Device: c.dev, FSType: c.fstype,
			Total: st.Total, Used: st.Used, Avail: st.Avail,
			Percent: round2(float64(st.Used) / float64(st.Total) * 100),
			Kind:    mountKind(c.mount),
		}
		if prev, exists := seenDev[c.dev]; exists {
			// 同一设备重复挂载：优先保留 /vol* 这种短路径
			if len(c.mount) < len(prev) {
				for i := range out {
					if out[i].Mount == prev {
						out[i].Mount = c.mount
						out[i].Percent = round2(float64(out[i].Used) / float64(out[i].Total) * 100)
					}
				}
				seenDev[c.dev] = c.mount
			}
			continue
		}
		seenDev[c.dev] = c.mount
		out = append(out, d)
	}
	// trimafs 是部分 NAS 系统给存储卷做的 fuse 视图（/fs 与真实卷同容量同用量）。
	// /proc/mounts 里两者的先后顺序不固定，因此统一在收集完后按容量去重，
	// 避免汇总容量时把同一块卷算两遍。
	out = dropFuseMirror(out)
	// 系统盘排前面，其余按挂载点
	sortDisks(out)
	return out
}

// dropFuseMirror 去掉与真实块设备容量相同的 fuse 镜像挂载（如 trimafs 的 /fs）。
func dropFuseMirror(l []DiskUsage) []DiskUsage {
	if len(l) < 2 {
		return l
	}
	keep := make([]DiskUsage, 0, len(l))
	for i, d := range l {
		mirror := false
		if d.FSType == "trimafs" || d.FSType == "fuse.trimafs" {
			for j, o := range l {
				if i == j || o.FSType == "trimafs" || o.FSType == "fuse.trimafs" {
					continue
				}
				if o.Total == d.Total {
					mirror = true
					break
				}
			}
		}
		if !mirror {
			keep = append(keep, d)
		}
	}
	return keep
}

func sortDisks(l []DiskUsage) {
	for i := 0; i < len(l); i++ {
		for j := i + 1; j < len(l); j++ {
			if l[j].Kind < l[i].Kind || (l[j].Kind == l[i].Kind && l[j].Mount < l[i].Mount) {
				l[i], l[j] = l[j], l[i]
			}
		}
	}
}

func mountKind(mount string) string {
	switch {
	case mount == "/" || mount == "/boot" || mount == "/boot/efi":
		return "0-system"
	case strings.HasPrefix(mount, "/vol"):
		return "1-storage"
	default:
		return "2-other"
	}
}

func diskDevices() []DiskDev {
	return diskDevicesWith(diskUsages())
}

// diskDevicesWith 用已经取好的挂载容量拼物理盘列表，避免 apiDisk 里重复统计 df。
func diskDevicesWith(mounts []DiskUsage) []DiskDev {
	entries, _ := hostReadDir("/sys/block")
	var names []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "zram") ||
			strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "dm-") ||
			strings.HasPrefix(name, "md") || strings.HasPrefix(name, "sr") ||
			strings.HasSuffix(name, "boot0") || strings.HasSuffix(name, "boot1") ||
			strings.HasSuffix(name, "rpmb") {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		// 容器/虚拟化环境兜底
		var out []DiskDev
		for _, m := range mounts {
			out = append(out, DiskDev{Name: m.Device, Kind: "disk", Mounts: m.Mount, FSType: m.FSType, Health: "ok"})
		}
		return out
	}
	// 一次问完哪些带 device 目录，再把每块盘要读的 sysfs 小文件合成一条 cat
	probe := make([]string, 0, len(names))
	for _, name := range names {
		probe = append(probe, filepath.Join("/sys/block", name, "device"))
	}
	has := hostExistsMany(probe)
	var real []string
	for _, name := range names {
		if has[filepath.Join("/sys/block", name, "device")] {
			real = append(real, name)
		}
	}
	var pf []string
	for _, name := range real {
		base := filepath.Join("/sys/block", name)
		for _, f := range []string{
			"size", "queue/rotational",
			"device/model", "device/name", "device/serial",
			"device/life_time", "device/health", "device/pre_eol_info",
		} {
			pf = append(pf, base+"/"+f)
		}
	}
	hostPrefetch(pf...)
	temps := stBlockTemps(real)

	var out []DiskDev
	for _, name := range real {
		base := filepath.Join("/sys/block", name)
		d := DiskDev{Name: name, Kind: "disk"}
		if b, err := hostReadFile(filepath.Join(base, "size")); err == nil {
			if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil {
				d.Size = v * 512
			}
		}
		if b, err := hostReadFile(filepath.Join(base, "queue/rotational")); err == nil {
			d.Rotational = strings.TrimSpace(string(b)) == "1"
		}
		switch {
		case strings.HasPrefix(name, "nvme"):
			d.Kind = "nvme"
		case strings.HasPrefix(name, "mmc"):
			d.Kind = "emmc"
		case strings.HasPrefix(name, "sd"):
			if d.Rotational {
				d.Kind = "hdd"
			} else {
				d.Kind = "ssd"
			}
		}
		for _, f := range []string{"device/model", "device/name"} {
			if b, err := hostReadFile(filepath.Join(base, f)); err == nil {
				if s := strings.TrimSpace(string(b)); s != "" {
					d.Model = s
					break
				}
			}
		}
		if b, err := hostReadFile(filepath.Join(base, "device/serial")); err == nil {
			d.Serial = strings.TrimSpace(string(b))
		}
		// eMMC 寿命（JEDEC 0x01-0x0A → 10%-100%，0x0B 表示超出额定寿命）
		for _, f := range []string{"device/life_time", "device/health"} {
			if b, err := hostReadFile(filepath.Join(base, f)); err == nil {
				raw := strings.TrimSpace(string(b))
				if f == "device/life_time" {
					parts := strings.Fields(raw)
					if len(parts) >= 2 {
						if v, err := strconv.ParseUint(parts[1], 16, 8); err == nil {
							if v >= 0x0B {
								d.Wear = "已超出额定寿命"
								d.HealthNote = "eMMC 写入寿命已耗尽，建议尽快备份重要数据"
							} else if v >= 0x01 && v <= 0x0A {
								pct := int(v) * 10
								d.Wear = strconv.Itoa(pct) + "% 寿命已用"
								if pct >= 80 {
									d.HealthNote = "eMMC 寿命消耗较高"
								}
							}
						}
					}
				}
			}
		}
		if b, err := hostReadFile(filepath.Join(base, "device/pre_eol_info")); err == nil {
			if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 16, 8); err == nil && v > 1 {
				d.HealthNote = "eMMC 已进入寿命预警状态"
			}
		}
		fsSet := []string{}
		for _, m := range mounts {
			if strings.Contains(m.Device, name) {
				if d.Mounts != "" {
					d.Mounts += " · "
				}
				d.Mounts += m.Mount
				dupFS := false
				for _, f := range fsSet {
					if f == m.FSType {
						dupFS = true
						break
					}
				}
				if !dupFS {
					fsSet = append(fsSet, m.FSType)
				}
			}
		}
		if len(fsSet) > 0 {
			d.FSType = strings.Join(fsSet, " · ")
		}
		d.Temp = temps[name]
		if d.HealthNote != "" {
			d.Health = "warn"
		} else {
			d.Health = "ok"
		}
		out = append(out, d)
	}
	if len(out) == 0 {
		for _, m := range mounts {
			out = append(out, DiskDev{Name: m.Device, Kind: "disk", Mounts: m.Mount, FSType: m.FSType, Health: "ok"})
		}
	}
	return out
}

func blockTemp(name string) float64 {
	paths, _ := hostGlob("/sys/block/" + name + "/device/hwmon/hwmon*/temp1_input")
	var max float64
	for _, p := range paths {
		if b, err := hostReadFile(p); err == nil {
			if v, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil {
				if v/1000 > max {
					max = v / 1000
				}
			}
		}
	}
	return round2(max)
}

type SmartInfo struct {
	Available bool              `json:"available"`
	Error     string            `json:"error,omitempty"`
	Model     string            `json:"model"`
	Serial    string            `json:"serial"`
	Firmware  string            `json:"firmware"`
	Health    string            `json:"health"`
	Temp      float64           `json:"temp"`
	PowerOn   string            `json:"power_on"`
	Attrs     map[string]string `json:"attrs"`
}

func readSmart(dev string) SmartInfo {
	si := SmartInfo{Attrs: map[string]string{}}
	if _, err := exec.LookPath("smartctl"); err != nil {
		si.Error = "系统未安装 smartctl，无法读取 SMART"
		return si
	}
	out, err := hostCommand("smartctl", "-a", "-j", "/dev/"+dev).Output()
	if err != nil && len(out) == 0 {
		si.Error = err.Error()
		return si
	}
	si.Available = true
	s := string(out)
	if v := jsonString(s, "model_name"); v != "" {
		si.Model = v
	}
	if v := jsonString(s, "serial_number"); v != "" {
		si.Serial = v
	}
	if v := jsonString(s, "firmware_version"); v != "" {
		si.Firmware = v
	}
	if v := jsonString(s, "power_on_time"); v != "" {
		si.PowerOn = v
	}
	if strings.Contains(s, "\"passed\": true") || strings.Contains(s, "PASSED") {
		si.Health = "ok"
	} else if strings.Contains(s, "\"passed\": false") || strings.Contains(s, "FAILED") {
		si.Health = "fail"
	}
	return si
}

func jsonString(s, key string) string {
	i := strings.Index(s, "\""+key+"\"")
	if i < 0 {
		return ""
	}
	rest := s[i+len(key)+2:]
	c := strings.Index(rest, ":")
	if c < 0 {
		return ""
	}
	rest = strings.TrimSpace(rest[c+1:])
	if strings.HasPrefix(rest, "\"") {
		end := strings.Index(rest[1:], "\"")
		if end > 0 {
			return rest[1 : end+1]
		}
	}
	f := strings.FieldsFunc(rest, func(r rune) bool { return r == ',' || r == '\n' || r == '}' })
	if len(f) > 0 {
		return strings.TrimSpace(f[0])
	}
	return ""
}

type DiskIO struct {
	Name  string  `json:"name"`
	Read  float64 `json:"read"`
	Write float64 `json:"write"`
}

func diskIO() []DiskIO {
	b, err := hostReadFile("/proc/diskstats")
	if err != nil {
		return nil
	}
	var out []DiskIO
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		name := f[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		r, _ := strconv.ParseFloat(f[5], 64)
		w, _ := strconv.ParseFloat(f[9], 64)
		out = append(out, DiskIO{Name: name, Read: r * 512, Write: w * 512})
	}
	return out
}

func apiDisk(w http.ResponseWriter, r *http.Request) {
	dev := strings.TrimPrefix(r.URL.Query().Get("smart"), "")
	usages := diskUsages()
	resp := map[string]any{
		"usages":  usages,
		"devices": diskDevicesWith(usages),
		"io":      diskIO(),
		"fs":      fsOverviewWith(usages),
	}
	if dev != "" {
		resp["smart"] = readSmart(dev)
	}
	ok(w, resp)
}

type FsRow struct {
	Mount   string  `json:"mount"`
	Device  string  `json:"device"`
	FSType  string  `json:"fstype"`
	Total   uint64  `json:"total"`
	Used    uint64  `json:"used"`
	Percent float64 `json:"percent"`
	Inodes  string  `json:"inodes"`
}

func fsOverview() []FsRow {
	return fsOverviewWith(diskUsages())
}

// fsOverviewWith 容量已经算过一次，这里只补 inode：所有挂载点合到一条远端命令里问。
func fsOverviewWith(usages []DiskUsage) []FsRow {
	if len(usages) == 0 {
		return nil
	}
	mounts := make([]string, 0, len(usages))
	for _, d := range usages {
		mounts = append(mounts, d.Mount)
	}
	stats := hostFSStats(mounts)
	var out []FsRow
	for _, d := range usages {
		row := FsRow{Mount: d.Mount, Device: d.Device, FSType: d.FSType, Total: d.Total, Used: d.Used, Percent: d.Percent}
		if st, ok := stats[d.Mount]; ok && st.Files > 0 {
			row.Inodes = strconv.FormatUint(st.Files-st.FilesFree, 10) + " / " + strconv.FormatUint(st.Files, 10)
		}
		out = append(out, row)
	}
	return out
}
