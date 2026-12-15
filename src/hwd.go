package main

import (
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 硬件信息：概览（CPU / 内存 / 主板 / 网卡 / 风扇 / 传感器 / 显卡）
// 数据全部来自 sysfs、/proc、dmidecode（有就用），拿不到就返回空，前端整块不渲染。

type HwModule struct {
	Locator      string `json:"locator"`
	SizeMB       int64  `json:"size_mb"`
	Type         string `json:"type"`
	SpeedMHz     int    `json:"speed_mhz"`
	RatedMHz     int    `json:"rated_mhz"`
	Manufacturer string `json:"manufacturer"`
	PartNumber   string `json:"part_number"`
	Rank         string `json:"rank"`
	ECC          bool   `json:"ecc"`
}

type HwMemDetail struct {
	Modules     []HwModule `json:"modules"`
	TotalMB     int64      `json:"total_mb"`
	UsedSlots   int        `json:"used_slots"`
	TotalSlots  int        `json:"total_slots"`
	ECC         bool       `json:"ecc"`
	Channels    string     `json:"channels"`
	ChannelList []string   `json:"channel_list"`
}

type HwTemp struct {
	Name     string  `json:"name"`
	Chip     string  `json:"chip"`
	Celsius  float64 `json:"celsius"`
	High     float64 `json:"high"`
	Critical float64 `json:"critical"`
}

type HwFan struct {
	Name string `json:"name"`
	Chip string `json:"chip"`
	RPM  int    `json:"rpm"`
	Note string `json:"note"`
}

type HwVolt struct {
	Name string  `json:"name"`
	Chip string  `json:"chip"`
	Volt float64 `json:"volt"`
}

type HwSensors struct {
	Fans      []HwFan  `json:"fans"`
	Temps     []HwTemp `json:"temps"`
	Voltages  []HwVolt `json:"voltages"`
	Available bool     `json:"available"`
}

type HwNic struct {
	Name    string `json:"name"`
	IP      string `json:"ip"`
	IPv6    string `json:"ipv6"`
	MAC     string `json:"mac"`
	MTU     int    `json:"mtu"`
	Speed   int    `json:"speed"`
	Duplex  string `json:"duplex"`
	RxBytes uint64 `json:"rx_bytes"`
	TxBytes uint64 `json:"tx_bytes"`
	Vendor  string `json:"vendor"`
	Model   string `json:"model"`
	Driver  string `json:"driver"`
	PCI     string `json:"pci"`
	Slot    string `json:"slot"`
	LinkUp  bool   `json:"link_up"`
	Virtual bool   `json:"virtual"`
}

func readTrim(path string) string {
	b, err := hostReadFile(path)
	if err != nil {
		return ""
	}
	return strings.Trim(string(b), "\x00\n\t ")
}

// cpuPhysCores 物理核心数：同核的兄弟线程共享 thread_siblings_list
func cpuPhysCores(threads int) int {
	set := map[string]bool{}
	paths := hostPrefetchGlob("/sys/devices/system/cpu/cpu[0-9]*/topology/thread_siblings_list")
	for _, p := range paths {
		if s := readTrim(p); s != "" {
			set[s] = true
		}
	}
	if len(set) > 0 && len(set) <= threads {
		return len(set)
	}
	return threads
}

func cleanCpuModel(s string) string {
	if s == "" {
		return ""
	}
	for _, bad := range []string{"(R)", "(TM)", "(r)", "(tm)"} {
		s = strings.ReplaceAll(s, bad, "")
	}
	if i := strings.Index(s, "CPU @"); i > 0 {
		s = strings.TrimSpace(s[:i])
	}
	if i := strings.Index(s, "@"); i > 0 && strings.Contains(s[i:], "GHz") {
		s = strings.TrimSpace(s[:i])
	}
	return strings.Join(strings.Fields(s), " ")
}

func hwCPUMhz() float64 {
	if v := cpuFreq(); v > 0 {
		return v
	}
	// ARM / 部分内核没有 cpufreq，退到 cpuinfo 的 BogoMIPS 折算（约 2 倍主频）
	if b, err := hostReadFile("/proc/cpuinfo"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.SplitN(line, ":", 2)
			if len(f) != 2 {
				continue
			}
			switch strings.TrimSpace(f[0]) {
			case "cpu MHz":
				if v, err := strconv.ParseFloat(strings.TrimSpace(f[1]), 64); err == nil {
					return round2(v)
				}
			case "BogoMIPS":
				if v, err := strconv.ParseFloat(strings.TrimSpace(f[1]), 64); err == nil && v > 0 {
					return round2(v / 2)
				}
			}
		}
	}
	return 0
}

func hwCPU() map[string]any {
	threads := cpuCores()
	model := cleanCpuModel(cpuModel())
	if model == "—" {
		model = ""
	}
	ls := loadAvgSlice()
	return map[string]any{
		"model":    model,
		"cores":    cpuPhysCores(threads),
		"threads":  threads,
		"mhz":      hwCPUMhz(),
		"freq_max": cpuMaxFreq(),
		"cache":    cpuCache(),
		"usage":    lastSample().CPU,
		"load":     ls,
	}
}

func hwMemory() map[string]any {
	m := readMemInfo()
	totalMB := int64(m.Total / (1024 * 1024))
	usedMB := int64(m.Used / (1024 * 1024))
	return map[string]any{
		"total_mb":  totalMB,
		"used_mb":   usedMB,
		"used_pct":  m.Percent,
		"speed_mhz": "",
		"cache_mb":  int64(m.Cached / (1024 * 1024)),
		"swap_mb":   int64(m.SwapTotal / (1024 * 1024)),
	}
}

// hwMemModules 用 dmidecode 读内存条（需要 root；没有这个命令就返回空，前端只显示总量）
func hwMemModules() *HwMemDetail {
	det := &HwMemDetail{Modules: []HwModule{}}
	if !hasCmd("dmidecode") {
		return det
	}
	out, err := runCmd("dmidecode", "-t", "memory")
	if err != nil && out == "" {
		return det
	}
	blocks := strings.Split(out, "Memory Device")
	for _, b := range blocks[1:] {
		if i := strings.Index(b, "Handle "); i >= 0 {
			b = b[:i]
		}
		get := func(key string) string {
			for _, line := range strings.Split(b, "\n") {
				kv := strings.SplitN(strings.TrimSpace(line), ":", 2)
				if len(kv) == 2 && strings.EqualFold(strings.TrimSpace(kv[0]), key) {
					return strings.TrimSpace(kv[1])
				}
			}
			return ""
		}
		sizeRaw := get("Size")
		if sizeRaw == "" || strings.Contains(sizeRaw, "No Module") || strings.Contains(sizeRaw, "Unknown") {
			det.TotalSlots++
			continue
		}
		mb := parseDmiSizeMB(sizeRaw)
		if mb <= 0 {
			det.TotalSlots++
			continue
		}
		mo := HwModule{
			Locator:      get("Locator"),
			SizeMB:       mb,
			Type:         get("Type"),
			SpeedMHz:     atoiSafe(strings.Fields(get("Speed") + " ")[0]),
			RatedMHz:     atoiSafe(strings.Fields(get("Configured Memory Speed") + " ")[0]),
			Manufacturer: get("Manufacturer"),
			PartNumber:   get("Part Number"),
			Rank:         get("Rank"),
		}
		if mo.SpeedMHz == 0 {
			mo.SpeedMHz = mo.RatedMHz
			mo.RatedMHz = 0
		}
		if strings.Contains(get("Type"), "DDR") {
			mo.ECC = strings.Contains(strings.ToLower(get("Type")), "ecc")
		}
		det.Modules = append(det.Modules, mo)
		det.TotalMB += mb
		det.UsedSlots++
		det.TotalSlots++
	}
	if strings.Contains(strings.ToLower(out), "error correction type: single-bit ecc") ||
		strings.Contains(strings.ToLower(out), "error correction type: multi-bit ecc") {
		det.ECC = true
	}
	return det
}

func parseDmiSizeMB(s string) int64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	unit := ""
	if len(f) > 1 {
		unit = strings.ToUpper(f[1])
	}
	switch {
	case strings.HasPrefix(unit, "GB"):
		return int64(v * 1024)
	case strings.HasPrefix(unit, "MB"):
		return int64(v)
	case strings.HasPrefix(unit, "KB"):
		return int64(v / 1024)
	}
	return 0
}

func hwBoard() map[string]any {
	vendor := readTrim("/sys/class/dmi/id/board_vendor")
	model := readTrim("/sys/class/dmi/id/board_name")
	product := readTrim("/sys/class/dmi/id/product_name")
	if model == "" {
		model = product
	}
	if model == "" {
		model = readTrim("/sys/firmware/devicetree/base/model")
	}
	if vendor == "" {
		compat := readTrim("/proc/device-tree/compatible")
		if compat != "" {
			first := strings.Split(compat, ",")[0]
			if first != "" {
				vendor = first
			}
		}
	}
	return map[string]any{"vendor": vendor, "model": model, "product": product}
}

func hwBIOS() map[string]any {
	return map[string]any{
		"vendor":  readTrim("/sys/class/dmi/id/bios_vendor"),
		"version": readTrim("/sys/class/dmi/id/bios_version"),
		"date":    readTrim("/sys/class/dmi/id/bios_date"),
	}
}

func hwSystem() map[string]any {
	ls := loadAvgSlice()
	nproc := 0
	if entries, err := hostReadDir("/proc"); err == nil {
		for _, e := range entries {
			if e.IsDir() && isDigits(e.Name()) {
				nproc++
			}
		}
	}
	units := systemdUnits()
	active := 0
	for _, u := range units {
		if u.Active == "active" {
			active++
		}
	}
	get3 := func(i int) float64 {
		if i < len(ls) {
			return ls[i]
		}
		return 0
	}
	return map[string]any{
		"hostname":    hostname(),
		"os_version":  osPrettyName(),
		"kernel":      kernelRelease(),
		"arch":        archName(),
		"uptime_text": uptimeText(),
		"load1":       get3(0),
		"load5":       get3(1),
		"load15":      get3(2),
		"proc_num":    nproc,
		"service_num": active,
		"machine_id":  readTrim("/etc/machine-id"),
		"boot_time":   bootTimeText(),
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func bootTimeText() string {
	b, err := hostReadFile("/proc/stat")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "btime ") {
			v, _ := strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "btime ")), 10, 64)
			if v > 0 {
				return time.Unix(v, 0).Format("2006-01-02 15:04")
			}
		}
	}
	return ""
}

func hwGPUModel() string {
	drivers := hostPrefetchGlob("/sys/class/drm/card[0-9]*/device/uevent")
	for _, p := range drivers {
		for _, line := range strings.Split(readTrim(p), "\n") {
			if strings.HasPrefix(line, "DRIVER=") {
				d := strings.TrimPrefix(line, "DRIVER=")
				if d != "" {
					return d
				}
			}
		}
	}
	// ARM 平台常见：/sys/class/misc/mali0 或 device-tree 里的 gpu 节点
	if _, err := hostStat("/sys/class/misc/mali0"); err == nil {
		return "Mali GPU（板载）"
	}
	if m := readTrim("/sys/firmware/devicetree/base/gpu/compatible"); m != "" {
		return strings.Split(m, ",")[0]
	}
	return ""
}

func hwNetworks() []HwNic {
	var out []HwNic
	ifaces := interfaces()
	// 每块网卡的 mtu/duplex/vendor/device 先合成一条 cat 取回来
	var pf []string
	for _, i := range ifaces {
		base := "/sys/class/net/" + i.Name
		pf = append(pf, base+"/mtu", base+"/duplex", base+"/device/vendor", base+"/device/device")
	}
	hostPrefetch(pf...)
	for _, i := range ifaces {
		n := HwNic{
			Name: i.Name, IP: i.IP, IPv6: i.IP6, MAC: i.MAC,
			RxBytes: i.RxBytes, TxBytes: i.TxBytes,
			// 有的驱动 / OVS 端口只报 unknown，但已经拿到地址就是通的
			LinkUp: i.State == "up" || (i.IP != "" && i.State != "down"),
		}
		if i.Speed != "" {
			n.Speed = atoiSafe(strings.Fields(i.Speed)[0])
		}
		base := "/sys/class/net/" + i.Name
		if b, err := hostReadFile(base + "/mtu"); err == nil {
			n.MTU, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if b, err := hostReadFile(base + "/duplex"); err == nil {
			n.Duplex = strings.TrimSpace(string(b))
		}
		if link, err := os.Readlink(base + "/device/driver"); err == nil {
			n.Driver = link[strings.LastIndex(link, "/")+1:]
		}
		if link, err := os.Readlink(base + "/device"); err == nil {
			n.PCI = link[strings.LastIndex(link, "/")+1:]
			n.Slot = n.PCI
		}
		if vendor, err := hostReadFile(base + "/device/vendor"); err == nil {
			n.Vendor = strings.TrimSpace(string(vendor))
		}
		if dev, err := hostReadFile(base + "/device/device"); err == nil {
			n.Model = strings.TrimSpace(string(dev))
		}
		kind := ifaceKind(i.Name)
		// OVS 上行口（eth0-ovs）就是物理口的另一张脸，管理 IP 通常挂在它上面，当成物理网卡展示
		n.Virtual = kind == "bridge" || kind == "veth" || kind == "vpn" || kind == "other" || i.Name == "ovs-system"
		if n.Virtual {
			n.Vendor, n.Model, n.PCI = "", "", ""
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if out[a].Virtual != out[b].Virtual {
			return !out[a].Virtual
		}
		return out[a].Name < out[b].Name
	})
	return out
}

// hwSensorSet 读 /sys/class/hwmon：温度、风扇、电压。
// 远端模式下先把所有要读的小文件合并成一条 cat 再解析，避免几十次 SFTP 往返。
func hwSensorSet() HwSensors {
	s := HwSensors{Fans: []HwFan{}, Temps: []HwTemp{}, Voltages: []HwVolt{}}
	dirs, _ := hostGlob("/sys/class/hwmon/hwmon*")
	type hwDir struct {
		dir   string
		files []string
	}
	var list []hwDir
	var pf []string
	for _, d := range dirs {
		pf = append(pf, d+"/name")
		ents, err := hostReadDir(d)
		if err != nil {
			continue
		}
		hd := hwDir{dir: d}
		for _, f := range ents {
			name := f.Name()
			hd.files = append(hd.files, name)
			switch {
			case strings.HasPrefix(name, "temp") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "temp"), "_input")
				pf = append(pf, d+"/"+name, d+"/temp"+idx+"_label", d+"/temp"+idx+"_max", d+"/temp"+idx+"_crit")
			case strings.HasPrefix(name, "fan") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "fan"), "_input")
				pf = append(pf, d+"/"+name, d+"/fan"+idx+"_label")
			case strings.HasPrefix(name, "in") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "in"), "_input")
				pf = append(pf, d+"/"+name, d+"/in"+idx+"_label")
			}
		}
		list = append(list, hd)
	}
	hostPrefetch(pf...)
	for _, hd := range list {
		d := hd.dir
		chip := readTrim(d + "/name")
		for _, name := range hd.files {
			switch {
			case strings.HasPrefix(name, "temp") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "temp"), "_input")
				v, err := strconv.ParseFloat(readTrim(d+"/"+name), 64)
				if err != nil || v <= 0 || v > 150000 {
					continue
				}
				label := readTrim(d + "/temp" + idx + "_label")
				if label == "" {
					label = chip
				}
				if label == "" {
					label = "温度 " + idx
				}
				t := HwTemp{Name: label, Chip: chip, Celsius: round2(v / 1000)}
				if h, err := strconv.ParseFloat(readTrim(d+"/temp"+idx+"_max"), 64); err == nil && h > 0 {
					t.High = round2(h / 1000)
				}
				if c, err := strconv.ParseFloat(readTrim(d+"/temp"+idx+"_crit"), 64); err == nil && c > 0 {
					t.Critical = round2(c / 1000)
				}
				s.Temps = append(s.Temps, t)
			case strings.HasPrefix(name, "fan") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "fan"), "_input")
				v := atoiSafe(readTrim(d + "/" + name))
				label := readTrim(d + "/fan" + idx + "_label")
				if label == "" {
					label = "风扇 " + idx
				}
				s.Fans = append(s.Fans, HwFan{Name: label, Chip: chip, RPM: v})
			case strings.HasPrefix(name, "in") && strings.HasSuffix(name, "_input"):
				idx := strings.TrimSuffix(strings.TrimPrefix(name, "in"), "_input")
				v, err := strconv.ParseFloat(readTrim(d+"/"+name), 64)
				if err != nil || v <= 0 {
					continue
				}
				label := readTrim(d + "/in" + idx + "_label")
				if label == "" {
					label = "电压 " + idx
				}
				s.Voltages = append(s.Voltages, HwVolt{Name: label, Chip: chip, Volt: round2(v / 1000)})
			}
		}
	}
	if len(s.Temps) > 0 {
		sort.SliceStable(s.Temps, func(a, b int) bool { return strings.ToLower(s.Temps[a].Name) < strings.ToLower(s.Temps[b].Name) })
	}
	s.Available = len(s.Temps) > 0 || len(s.Fans) > 0 || len(s.Voltages) > 0
	return s
}

// hwTempNamedOf 从已经读好的传感器集合里抽温度点，避免重复采集 hwmon。
func hwTempNamedOf(s HwSensors) []map[string]any {
	var out []map[string]any
	for _, t := range s.Temps {
		out = append(out, map[string]any{"name": t.Name, "temp": t.Celsius})
	}
	if len(out) == 0 {
		zones := hostPrefetchGlob("/sys/class/thermal/thermal_zone*/temp")
		for _, z := range zones {
			v, err := strconv.ParseFloat(readTrim(z), 64)
			if err != nil || v <= 0 {
				continue
			}
			out = append(out, map[string]any{"name": "thermal", "temp": round2(v / 1000)})
		}
	}
	return out
}

// hwTempNamed 温度点列表，给实时读数用（名字 + 摄氏）
func hwTempNamed() []map[string]any {
	return hwTempNamedOf(hwSensorSet())
}

// hwPrefetchStatic 把硬件页要读的一堆固定路径合并成一条远端命令：
// /proc、DMI、CPU 缓存这些文件本身很小，慢的是逐个 SFTP 往返。
func hwPrefetchStatic() {
	if !srcIsRemote() {
		return
	}
	paths := []string{
		"/proc/cpuinfo", "/proc/meminfo", "/proc/loadavg", "/proc/uptime", "/proc/stat", "/proc/net/dev",
		"/proc/sys/kernel/osrelease", "/etc/os-release", "/etc/machine-id",
		"/sys/class/dmi/id/board_vendor", "/sys/class/dmi/id/board_name", "/sys/class/dmi/id/product_name",
		"/sys/class/dmi/id/bios_vendor", "/sys/class/dmi/id/bios_version", "/sys/class/dmi/id/bios_date",
		"/sys/firmware/devicetree/base/model", "/proc/device-tree/compatible",
		"/sys/firmware/devicetree/base/gpu/compatible",
		"/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq",
	}
	for i := 0; i < 5; i++ {
		paths = append(paths, "/sys/devices/system/cpu/cpu0/cache/index"+strconv.Itoa(i)+"/size")
	}
	hostPrefetch(paths...)
}

// 硬件清单（型号、内存条、板卡、GPU、网卡）不会每几秒就变：整页结果缓存 30 秒，
// 与实时读数（/api/hardware/live 的利用率、温度、频率）分开。以前每次打开硬件页
// 都要在远端重新读一遍 DMI、hwmon、网卡 sysfs（约 1 秒）。
var (
	hwCacheMu  sync.Mutex
	hwCacheGen int64
	hwCacheAt  time.Time
	hwCacheVal map[string]any
)

func apiHardware(w http.ResponseWriter, r *http.Request) {
	fresh := r.URL.Query().Get("fresh") == "1"
	if !fresh {
		hwCacheMu.Lock()
		if hwCacheVal != nil && hwCacheGen == srcGen() && time.Since(hwCacheAt) < 30*time.Second {
			v := hwCacheVal
			hwCacheMu.Unlock()
			ok(w, v)
			return
		}
		hwCacheMu.Unlock()
	}
	hwPrefetchStatic()
	sensors := hwSensorSet()
	v := map[string]any{
		"cpu":           hwCPU(),
		"memory":        hwMemory(),
		"memory_detail": hwMemModules(),
		"board":         hwBoard(),
		"bios":          hwBIOS(),
		"system":        hwSystem(),
		"gpu":           map[string]any{"model": hwGPUModel()},
		"network":       hwNetworks(),
		"sensors":       sensors,
		"temps":         hwTempNamedOf(sensors),
		"power":         powerDetail(),
		"at":            time.Now().Format("15:04:05"),
	}
	hwCacheMu.Lock()
	hwCacheVal, hwCacheGen, hwCacheAt = v, srcGen(), time.Now()
	hwCacheMu.Unlock()
	ok(w, v)
}

func apiHwLive(w http.ResponseWriter, r *http.Request) {
	ls := loadAvgSlice()
	get3 := func(i int) float64 {
		if i < len(ls) {
			return ls[i]
		}
		return 0
	}
	temps := hwTempNamed()
	temp := 0.0
	for _, t := range temps {
		if v, okv := t["temp"].(float64); okv && v > temp {
			temp = v
		}
	}
	ok(w, map[string]any{
		"at":        time.Now().Format("15:04:05"),
		"cores":     cpuCores(),
		"cpu_usage": lastSample().CPU,
		"load1":     get3(0),
		"load5":     get3(1),
		"load15":    get3(2),
		"mhz":       hwCPUMhz(),
		"temp":      round2(temp),
		"temps":     temps,
	})
}

// ---------------- 传感器 / 功耗趋势采样 ----------------

type hwSample struct {
	T    int64   `json:"t"`
	Temp float64 `json:"temp"`
	Fan  int     `json:"fan"`
	W    float64 `json:"w"`
}

var (
	hwTrendMu    sync.Mutex
	hwTrendCache []hwSample
)

func hwTrendFile() string { return dataPath("hw-trend.json") }

func loadHwTrend() {
	b, err := hostReadFile(hwTrendFile())
	if err != nil {
		return
	}
	var pts []hwSample
	if json.Unmarshal(b, &pts) == nil {
		hwTrendCache = pts
	}
}

func saveHwTrend() {
	b, _ := json.Marshal(hwTrendCache)
	_ = hostWriteFile(hwTrendFile(), b, 0o644)
}

func appendHwSample() {
	sset := hwSensorSet()
	var temp float64
	for _, t := range sset.Temps {
		if strings.Contains(strings.ToLower(t.Name), "cpu") {
			temp = t.Celsius
			break
		}
	}
	if temp == 0 && len(sset.Temps) > 0 {
		temp = sset.Temps[0].Celsius
	}
	if temp == 0 {
		temp = maxTemp()
	}
	fan := 0
	if len(sset.Fans) > 0 {
		fan = sset.Fans[0].RPM
	}
	p := powerSample()

	hwTrendMu.Lock()
	defer hwTrendMu.Unlock()
	hwTrendCache = append(hwTrendCache, hwSample{T: time.Now().Unix(), Temp: round2(temp), Fan: fan, W: round2(p)})
	cut := time.Now().Add(-35 * 24 * time.Hour).Unix()
	if len(hwTrendCache) > 0 && hwTrendCache[0].T < cut {
		keep := hwTrendCache[:0]
		for _, s := range hwTrendCache {
			if s.T >= cut {
				keep = append(keep, s)
			}
		}
		hwTrendCache = keep
	}
	saveHwTrend()
}

func startHwSampler() {
	loadHwTrend()
	go func() {
		// 启动 20 秒后先采一次，之后每 5 分钟
		time.Sleep(20 * time.Second)
		appendHwSample()
		tick := time.NewTicker(5 * time.Minute)
		for range tick.C {
			appendHwSample()
		}
	}()
}

func apiHwTrend(w http.ResponseWriter, r *http.Request) {
	span := 24 * time.Hour
	switch r.URL.Query().Get("range") {
	case "1h":
		span = time.Hour
	case "7d":
		span = 7 * 24 * time.Hour
	}
	cut := time.Now().Add(-span).Unix()
	hwTrendMu.Lock()
	var pts []hwSample
	for _, s := range hwTrendCache {
		if s.T >= cut {
			pts = append(pts, s)
		}
	}
	hwTrendMu.Unlock()

	// 最多 96 个点，多了抽稀（保留首尾）
	if len(pts) > 96 {
		step := float64(len(pts)-1) / 95.0
		var out []hwSample
		for i := 0; i < 96; i++ {
			out = append(out, pts[int(float64(i)*step)])
		}
		pts = out
	}
	layout := "15:04"
	if span >= 7*24*time.Hour {
		layout = "01-02 15:04"
	}
	out := make([]map[string]any, 0, len(pts))
	for _, s := range pts {
		out = append(out, map[string]any{
			"at":       time.Unix(s.T, 0).Format(layout),
			"cpu_temp": s.Temp,
			"fan_rpm":  s.Fan,
		})
	}
	ok(w, map[string]any{"points": out, "range": r.URL.Query().Get("range")})
}
