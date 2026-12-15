package main

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ================= 硬盘与存储 =================
   数据来源全部是本机：/sys/block、/proc/diskstats、/proc/mdstat、
   btrfs / zfs 命令行、smartctl（装了才有）。没有的就说没有，不编。 */

type stDev struct {
	Name       string  `json:"name"`
	Path       string  `json:"path"`
	Kind       string  `json:"kind"`
	TypeShort  string  `json:"type_short"`
	Model      string  `json:"model"`
	ModelFull  string  `json:"model_full"`
	Serial     string  `json:"serial"`
	Firmware   string  `json:"firmware"`
	Interface  string  `json:"interface"`
	Rotational bool    `json:"rotational"`
	Size       uint64  `json:"size"`
	Temp       float64 `json:"temp"`
	Idx        int     `json:"idx"`
}

type stSmartAttr struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Value      int    `json:"value"`
	Worst      int    `json:"worst"`
	Thresh     int    `json:"thresh"`
	Raw        uint64 `json:"raw"`
	RawStr     string `json:"raw_str"`
	WhenFailed string `json:"when_failed"`
	Level      string `json:"level"`
}

type stSmart struct {
	Available bool          `json:"available"`
	Error     string        `json:"error,omitempty"`
	Health    string        `json:"health"`   // PASSED / FAILED / WARNING / ""
	Protocol  string        `json:"protocol"` // ATA / NVMe
	Temp      float64       `json:"temp"`
	PowerOn   int           `json:"power_on"`
	Wear      int           `json:"wear"`       // SSD 已用寿命 %
	WrittenGB float64       `json:"written_gb"` // 累计写入
	Firmware  string        `json:"firmware"`
	Attrs     []stSmartAttr `json:"attrs"`
	Message   string        `json:"message"`
}

type stKPI struct {
	K  string `json:"k"`
	V  string `json:"v"`
	T  string `json:"t"`
	Lv string `json:"lv"`
}

type stMember struct {
	Name   string `json:"name"`
	Model  string `json:"model"`
	Serial string `json:"serial"`
	Size   uint64 `json:"size"`
	SizeTx string `json:"size_text"`
	Rota   bool   `json:"rota"`
}

type stDiskRow struct {
	Idx        int      `json:"idx"`
	Name       string   `json:"name"`
	Path       string   `json:"path"`
	Kind       string   `json:"kind"`
	TypeShort  string   `json:"type_short"`
	TypeTitle  string   `json:"type_title"`
	ModelFull  string   `json:"model_full"`
	Interface  string   `json:"interface"`
	SizeText   string   `json:"size_text"`
	Temp       string   `json:"temp"`
	ReadText   string   `json:"read_text"`
	WriteText  string   `json:"write_text"`
	Hours      string   `json:"hours"`
	Status     string   `json:"status"`
	StatusText string   `json:"status_text"`
	MountText  string   `json:"mount_text"`
	MountTitle string   `json:"mount_title"`
	Serial     string   `json:"serial"`
	Wear       int      `json:"wear"`
	Asleep     bool     `json:"asleep"`
	Reading    bool     `json:"reading"`
	Diag       stDiag   `json:"diag"`
	Smart      *stSmart `json:"smart,omitempty"`
}

type stDiag struct {
	Level string   `json:"level"`
	Title string   `json:"title"`
	Body  string   `json:"body"`
	Extra []string `json:"extra"`
}

type stOverview struct {
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Avail        uint64  `json:"avail"`
	UsedPct      float64 `json:"used_pct"`
	TotalText    string  `json:"total_text"`
	UsedText     string  `json:"used_text"`
	AvailText    string  `json:"avail_text"`
	VolCount     int     `json:"vol_count"`
	DiskCount    int     `json:"disk_count"`
	DiskText     string  `json:"disk_text"`
	HealthLevel  string  `json:"health_level"`
	HealthText   string  `json:"health_text"`
	MaxTemp      float64 `json:"max_temp"`
	MaxTempName  string  `json:"max_temp_name"`
	ArrayCount   int     `json:"array_count"`
	ArrayMembers int     `json:"array_members"`
}

type stArray struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"` // md / zfs
	Level     string   `json:"level"`
	State     string   `json:"state"`
	Members   []string `json:"members"`
	Total     int      `json:"total"`
	Active    int      `json:"active"`
	Failed    bool     `json:"failed"`
	Action    string   `json:"action"`
	Percent   float64  `json:"percent"`
	Speed     string   `json:"speed"`
	FinishMin float64  `json:"finish_min"`
}

type stSpace struct {
	Name       string     `json:"name"`
	Mount      string     `json:"mount"`
	MountText  string     `json:"mount_text"`
	Device     string     `json:"device"`
	Mode       string     `json:"mode"`
	ModeNote   string     `json:"mode_note"`
	FSType     string     `json:"fstype"`
	Total      uint64     `json:"total"`
	Used       uint64     `json:"used"`
	Free       uint64     `json:"free"`
	TotalText  string     `json:"total_text"`
	UsedText   string     `json:"used_text"`
	FreeText   string     `json:"free_text"`
	Pct        float64    `json:"pct"`
	Status     string     `json:"status"`
	StatusText string     `json:"status_text"`
	DiskKind   string     `json:"disk_kind"`
	Transport  string     `json:"transport"`
	Disks      []stMember `json:"disks"`
	Pool       string     `json:"pool"`
	Scrub      string     `json:"scrub"`
}

type stSnap struct {
	Path string `json:"path"`
	Sub  string `json:"sub"`
	When string `json:"when"`
	At   int64  `json:"at"`
	Size string `json:"size"`
}

type stSnapGroup struct {
	Volume string   `json:"volume"`
	Mount  string   `json:"mount"`
	FS     string   `json:"fs"`
	Count  int      `json:"count"`
	Note   string   `json:"note"`
	Items  []stSnap `json:"items"`
}

/* ---------------- 采样：每块盘的实时读写 ---------------- */

var (
	stIOMu     sync.Mutex
	stIOPrev   = map[string][2]uint64{}
	stIORate   = map[string][2]float64{}
	stIOPrevAt time.Time
)

func startStorageSampler() {
	go func() {
		for {
			stSampleIO()
			time.Sleep(2 * time.Second)
		}
	}()
}

func stSampleIO() {
	b, err := hostReadFile("/proc/diskstats")
	if err != nil {
		return
	}
	cur := map[string][2]uint64{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		name := f[2]
		sr, _ := strconv.ParseUint(f[5], 10, 64)
		sw, _ := strconv.ParseUint(f[9], 10, 64)
		cur[name] = [2]uint64{sr * 512, sw * 512}
	}
	now := time.Now()
	stIOMu.Lock()
	defer stIOMu.Unlock()
	if !stIOPrevAt.IsZero() {
		dt := now.Sub(stIOPrevAt).Seconds()
		if dt <= 0 {
			dt = 1
		}
		for name, v := range cur {
			p, has := stIOPrev[name]
			if !has {
				continue
			}
			var r, w float64
			if v[0] >= p[0] {
				r = float64(v[0]-p[0]) / dt
			}
			if v[1] >= p[1] {
				w = float64(v[1]-p[1]) / dt
			}
			stIORate[name] = [2]float64{r, w}
		}
	}
	stIOPrev = cur
	stIOPrevAt = now
}

func stRate(name string) (float64, float64) {
	stIOMu.Lock()
	defer stIOMu.Unlock()
	v := stIORate[name]
	return v[0], v[1]
}

/* ---------------- 物理设备 ---------------- */

func stDeviceList() []stDev {
	entries, err := hostReadDir("/sys/block")
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if stSkipDev(name) {
			continue
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return nil
	}
	// 一次问完哪些是真物理盘（带 device、不是分区）：远端逐个 stat 要 2×N 跳
	probe := make([]string, 0, len(names)*2)
	for _, name := range names {
		base := filepath.Join("/sys/block", name)
		probe = append(probe, base+"/device", base+"/partition")
	}
	has := hostExistsMany(probe)
	var real []string
	for _, name := range names {
		base := filepath.Join("/sys/block", name)
		if !has[base+"/device"] || has[base+"/partition"] {
			continue
		}
		real = append(real, name)
	}
	if len(real) == 0 {
		return nil
	}
	// 每块盘要读七八个 sysfs 小文件，合成一条 cat 一起取回来再解析
	var pf []string
	for _, name := range real {
		base := filepath.Join("/sys/block", name)
		for _, f := range []string{
			"size", "queue/rotational",
			"device/model", "device/name", "device/type",
			"device/serial", "device/firmware_rev", "device/life_time",
		} {
			pf = append(pf, base+"/"+f)
		}
	}
	hostPrefetch(pf...)
	temps := stBlockTemps(real)

	var out []stDev
	for _, name := range real {
		out = append(out, stDevRead(name, temps[name]))
	}
	sort.Slice(out, func(i, j int) bool { return stNaturalLess(out[i].Name, out[j].Name) })
	for i := range out {
		out[i].Idx = i + 1
	}
	return out
}

// stBlockTemps 一次取回所有磁盘的 sysfs 温度（hwmon 下 temp1_input 取最大）。
// 远端模式合并成一条命令，避免每块盘各一次 glob + 读文件。
func stBlockTemps(names []string) map[string]float64 {
	out := make(map[string]float64, len(names))
	if len(names) == 0 {
		return out
	}
	if !srcIsRemote() {
		for _, name := range names {
			if t := blockTemp(name); t > 0 {
				out[name] = t
			}
		}
		return out
	}
	var sb strings.Builder
	for _, name := range names {
		sb.WriteString("printf '@@B %s\\n' " + shq(name) +
			"; for f in /sys/block/" + shq(name) +
			"/device/hwmon/hwmon*/temp1_input; do [ -f \"$f\" ] && cat \"$f\" 2>/dev/null && echo; done; ")
	}
	ctx, cancel := contextWithTimeout(6 * time.Second)
	defer cancel()
	raw, _, err := srcExec(ctx, sb.String())
	if err != nil && raw == "" {
		return out
	}
	cur := ""
	var max float64
	flush := func() {
		if cur != "" && max > 0 {
			out[cur] = round2(max)
		}
		cur, max = "", 0
	}
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "@@B ") {
			flush()
			cur = strings.TrimPrefix(line, "@@B ")
			continue
		}
		if v, err := strconv.ParseFloat(line, 64); err == nil && v/1000 > max {
			max = v / 1000
		}
	}
	flush()
	return out
}

func stSkipDev(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	if strings.HasSuffix(name, "boot0") || strings.HasSuffix(name, "boot1") || strings.HasSuffix(name, "rpmb") {
		return true
	}
	return false
}

func stReadStr(p string) string {
	b, err := hostReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func stDevRead(name string, temp float64) stDev {
	base := filepath.Join("/sys/block", name)
	d := stDev{Name: name, Path: "/dev/" + name}
	if b, err := hostReadFile(filepath.Join(base, "size")); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil {
			d.Size = v * 512
		}
	}
	d.Rotational = stReadStr(filepath.Join(base, "queue/rotational")) == "1"
	switch {
	case strings.HasPrefix(name, "nvme"):
		d.Kind, d.TypeShort = "nvme", "固态"
	case strings.HasPrefix(name, "mmc"):
		d.Kind, d.TypeShort = "emmc", "eMMC"
	case strings.HasPrefix(name, "sd"):
		if d.Rotational {
			d.Kind, d.TypeShort = "hdd", "机械"
		} else {
			d.Kind, d.TypeShort = "ssd", "固态"
		}
	default:
		d.Kind, d.TypeShort = "disk", "磁盘"
	}
	for _, f := range []string{"device/model", "device/name", "device/type"} {
		if s := stReadStr(filepath.Join(base, f)); s != "" {
			d.Model = s
			break
		}
	}
	d.ModelFull = d.Model
	if d.ModelFull == "" {
		d.ModelFull = name
	}
	d.Serial = stReadStr(filepath.Join(base, "device/serial"))
	d.Firmware = stReadStr(filepath.Join(base, "device/firmware_rev"))
	d.Interface = stInterface(name)
	d.Temp = temp
	return d
}

// stInterface 从 sysfs 真实路径判断总线类型，比猜设备名前缀可靠
func stInterface(name string) string {
	real, err := filepath.EvalSymlinks(filepath.Join("/sys/block", name))
	if err != nil {
		real = "/sys/block/" + name
	}
	switch {
	case strings.Contains(real, "/nvme"):
		return "NVMe"
	case strings.Contains(real, "/mmc"):
		return "MMC"
	case strings.Contains(real, "/usb"):
		return "USB"
	case strings.Contains(real, "/ata"):
		return "SATA"
	case strings.Contains(real, "/virtio"):
		return "virtio"
	case strings.Contains(real, "/scsi"):
		return "SAS / SCSI"
	}
	return "—"
}

func stNaturalLess(a, b string) bool {
	na, nb := stNumTail(a), stNumTail(b)
	if na != nb {
		return na < nb
	}
	return a < b
}

func stNumTail(s string) int {
	i := len(s)
	for i > 0 && s[i-1] >= '0' && s[i-1] <= '9' {
		i--
	}
	v, _ := strconv.Atoi(s[i:])
	return v
}

/* ---------------- SMART ---------------- */

func stSmartOf(dev string) stSmart {
	sm := stSmart{}
	if !hasCmd("smartctl") {
		sm.Message = "系统没有 smartctl，读不到 SMART（装 smartmontools 后可用）"
		return sm
	}
	out, _ := runCmd("smartctl", "-a", "-j", "/dev/"+dev)
	if strings.TrimSpace(out) == "" {
		sm.Message = "smartctl 没有返回数据，这块盘可能不支持 SMART"
		return sm
	}
	var raw struct {
		ModelName    string `json:"model_name"`
		SerialNumber string `json:"serial_number"`
		Firmware     string `json:"firmware_version"`
		SmartStatus  *struct {
			Passed bool `json:"passed"`
		} `json:"smart_status"`
		Temperature struct {
			Current int `json:"current"`
		} `json:"temperature"`
		PowerOnTime struct {
			Hours int `json:"hours"`
		} `json:"power_on_time"`
		Device struct {
			Protocol string `json:"protocol"`
		} `json:"device"`
		Smartctl struct {
			Messages []stSmartMsg `json:"messages"`
		} `json:"smartctl"`
		Nvme struct {
			PercentageUsed   int    `json:"percentage_used"`
			DataUnitsWritten uint64 `json:"data_units_written"`
			PowerOnHours     int    `json:"power_on_hours"`
		} `json:"nvme_smart_health_information_log"`
		Ata struct {
			Table []struct {
				ID     int    `json:"id"`
				Name   string `json:"name"`
				Value  int    `json:"value"`
				Worst  int    `json:"worst"`
				Thresh int    `json:"thresh"`
				Raw    struct {
					Value  uint64 `json:"value"`
					String string `json:"string"`
				} `json:"raw"`
				WhenFailed string `json:"when_failed"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		sm.Message = "SMART 输出解析失败：" + err.Error()
		return sm
	}
	sm.Available = true
	sm.Protocol = strings.ToUpper(raw.Device.Protocol)
	if sm.Protocol == "" {
		sm.Protocol = "ATA"
	}
	sm.Firmware = raw.Firmware
	sm.Temp = float64(raw.Temperature.Current)
	if raw.SmartStatus == nil {
		// eMMC / 虚拟盘常见：smartctl 认不出设备类型，压根没有自检结果。
		// 这时候不能当成「自检失败」，否则整台机器会被误报成有盘异常。
		sm.Available = false
		sm.Message = stSmartFailMsg(raw.Smartctl.Messages)
		return sm
	}
	if raw.SmartStatus.Passed {
		sm.Health = "PASSED"
	} else {
		sm.Health = "FAILED"
	}
	sm.PowerOn = raw.PowerOnTime.Hours
	if raw.Nvme.PowerOnHours > 0 {
		sm.PowerOn = raw.Nvme.PowerOnHours
	}
	if raw.Nvme.PercentageUsed > 0 {
		sm.Wear = raw.Nvme.PercentageUsed
	}
	if raw.Nvme.DataUnitsWritten > 0 {
		sm.WrittenGB = float64(raw.Nvme.DataUnitsWritten) * 512000 / 1e9
	}
	for _, a := range raw.Ata.Table {
		it := stSmartAttr{
			ID: a.ID, Name: a.Name, Value: a.Value, Worst: a.Worst, Thresh: a.Thresh,
			Raw: a.Raw.Value, RawStr: a.Raw.String,
		}
		if a.WhenFailed != "" && a.WhenFailed != "past" {
			it.WhenFailed = a.WhenFailed
		}
		it.Level = stAttrLevel(it)
		if a.ID == 9 && sm.PowerOn == 0 {
			sm.PowerOn = int(a.Raw.Value)
		}
		if (a.ID == 241 || a.ID == 246) && sm.WrittenGB == 0 {
			sm.WrittenGB = float64(a.Raw.Value) * 512 / 1e9
		}
		// 177/231/233：值 100 = 全新，用 100-值 得到「已用百分比」
		if a.ID == 177 || a.ID == 231 || a.ID == 233 {
			if a.Value > 0 && a.Value <= 100 && sm.Wear == 0 {
				sm.Wear = 100 - a.Value
			}
		}
		sm.Attrs = append(sm.Attrs, it)
	}
	if sm.Health == "FAILED" {
		sm.Message = "SMART 自检结果为失败，这块盘可能随时掉线"
	}
	return sm
}

// stSmartCached 给 SMART 结果加一层短缓存：smartctl -a 对机械盘常常要唤醒盘片，
// 一次几百毫秒到一两秒，而盘的健康/寿命/温度不会每两秒就变。
var (
	stSmartMu    sync.Mutex
	stSmartCache = map[string]stSmartEntry{}
)

type stSmartEntry struct {
	sm stSmart
	at time.Time
}

const stSmartTTL = 30 * time.Second

func stSmartCached(dev string, force bool) stSmart {
	key := strconv.FormatInt(srcGen(), 10) + "|" + dev
	if !force {
		stSmartMu.Lock()
		if e, ok := stSmartCache[key]; ok && time.Since(e.at) < stSmartTTL {
			sm := e.sm
			stSmartMu.Unlock()
			return sm
		}
		stSmartMu.Unlock()
	}
	sm := stSmartOf(dev)
	stSmartMu.Lock()
	stSmartCache[key] = stSmartEntry{sm: sm, at: time.Now()}
	stSmartMu.Unlock()
	return sm
}

type stSmartMsg struct {
	String string `json:"string"`
}

func stSmartFailMsg(msgs []stSmartMsg) string {
	for _, m := range msgs {
		switch {
		case strings.Contains(m.String, "Unable to detect device type"):
			return "这块盘不支持 SMART 协议（smartctl 认不出设备类型），温度、通电时间读不到"
		case strings.Contains(m.String, "Permission denied"):
			return "没有权限读 SMART，需要 root 运行"
		case strings.Contains(m.String, "Unknown USB bridge"):
			return "USB 硬盘盒的桥接芯片不认，读不到 SMART"
		}
	}
	return "这块盘没有返回 SMART 数据"
}

func stAttrLevel(a stSmartAttr) string {
	if a.WhenFailed != "" {
		return "danger"
	}
	name := strings.ToLower(a.Name)
	if strings.Contains(name, "reallocated") || strings.Contains(name, "pending") ||
		strings.Contains(name, "uncorrectable") {
		if a.Raw > 0 {
			return "danger"
		}
	}
	if strings.Contains(name, "crc") && a.Raw > 0 {
		return "warn"
	}
	if a.Thresh > 0 && a.Value > 0 && a.Value <= a.Thresh {
		return "danger"
	}
	return ""
}

func stSmartKPIs(sm *stSmart) []stKPI {
	if sm == nil || !sm.Available {
		return nil
	}
	var k []stKPI
	pick := func(names ...string) *stSmartAttr {
		for i := range sm.Attrs {
			n := strings.ToLower(sm.Attrs[i].Name)
			for _, want := range names {
				if strings.Contains(n, strings.ToLower(want)) {
					return &sm.Attrs[i]
				}
			}
		}
		return nil
	}
	add := func(kk, vv, tt, lv string) {
		if vv != "" {
			k = append(k, stKPI{K: kk, V: vv, T: tt, Lv: lv})
		}
	}
	if sm.Temp > 0 {
		add("温度", strconv.FormatFloat(sm.Temp, 'f', 0, 64)+"℃", "", "")
	}
	if sm.PowerOn > 0 {
		add("通电", stHoursText(sm.PowerOn), "累计运行时间", "")
	}
	if a := pick("Power_Cycle_Count"); a != nil {
		add("通电次数", strconv.FormatUint(a.Raw, 10)+" 次", "", "")
	}
	if a := pick("Reallocated_Sector"); a != nil {
		lv := ""
		if a.Raw > 0 {
			lv = "danger"
		}
		add("重映射扇区", strconv.FormatUint(a.Raw, 10), "硬盘把坏扇区换成备用扇区的次数，不为 0 要留意", lv)
	}
	if a := pick("Current_Pending_Sector"); a != nil {
		lv := ""
		if a.Raw > 0 {
			lv = "danger"
		}
		add("待映射扇区", strconv.FormatUint(a.Raw, 10), "读不出来的扇区，等硬盘决定是否替换", lv)
	}
	if a := pick("Offline_Uncorrectable"); a != nil {
		lv := ""
		if a.Raw > 0 {
			lv = "danger"
		}
		add("无法纠正", strconv.FormatUint(a.Raw, 10), "", lv)
	}
	if a := pick("UDMA_CRC_Error"); a != nil {
		lv := ""
		if a.Raw > 0 {
			lv = "warn"
		}
		add("接口 CRC 错误", strconv.FormatUint(a.Raw, 10), "数据线或接口接触不良时会涨", lv)
	}
	if sm.WrittenGB > 0 {
		add("累计写入", strconv.FormatFloat(sm.WrittenGB/1024, 'f', 2, 64)+" TB", "", "")
	}
	if sm.Wear > 0 {
		lv := ""
		if sm.Wear >= 80 {
			lv = "warn"
		}
		add("寿命已用", strconv.Itoa(sm.Wear)+"%", "", lv)
	}
	return k
}

func stHoursText(h int) string {
	if h <= 0 {
		return "—"
	}
	if h < 24 {
		return strconv.Itoa(h) + " 小时"
	}
	d := h / 24
	if d < 365 {
		return strconv.Itoa(d) + " 天"
	}
	return strconv.FormatFloat(float64(d)/365, 'f', 1, 64) + " 年"
}

/* ---------------- 阵列 ---------------- */

func stArrays() ([]stArray, string) {
	var out []stArray
	b, err := hostReadFile("/proc/mdstat")
	if err == nil {
		lines := strings.Split(string(b), "\n")
		for i := 0; i < len(lines); i++ {
			line := lines[i]
			if !strings.HasPrefix(line, "md") || !strings.Contains(line, " : ") {
				continue
			}
			parts := strings.SplitN(line, " : ", 2)
			arr := stArray{Name: parts[0], Kind: "md"}
			f := strings.Fields(parts[1])
			if len(f) > 0 {
				arr.State = f[0]
			}
			if len(f) > 1 {
				arr.Level = strings.ToUpper(f[1])
			}
			for _, tok := range f[2:] {
				name := tok
				if k := strings.Index(name, "["); k > 0 {
					name = name[:k]
				}
				if strings.Contains(tok, "(F)") {
					arr.Failed = true
					name += "（故障）"
				}
				if name != "" {
					arr.Members = append(arr.Members, name)
				}
			}
			// 第二行：块数 super 1.2 [1/1] [U]
			if i+1 < len(lines) {
				for _, seg := range strings.Fields(lines[i+1]) {
					if strings.HasPrefix(seg, "[") && strings.Contains(seg, "/") {
						nums := strings.Split(strings.Trim(seg, "[]"), "/")
						if len(nums) == 2 {
							arr.Total, _ = strconv.Atoi(nums[0])
							arr.Active, _ = strconv.Atoi(nums[1])
						}
					}
				}
			}
			for j := i + 1; j < len(lines) && j < i+4; j++ {
				l := lines[j]
				if !strings.Contains(l, "resync") && !strings.Contains(l, "recovery") &&
					!strings.Contains(l, "reshape") && !strings.Contains(l, "check") {
					continue
				}
				arr.Action = strings.Fields(l)[0]
				if k := strings.Index(l, "%"); k > 0 {
					if s := strings.LastIndex(l[:k], " "); s >= 0 {
						arr.Percent, _ = strconv.ParseFloat(strings.TrimSpace(l[s:k]), 64)
					}
				}
				if k := strings.Index(l, "finish="); k >= 0 {
					rest := strings.Fields(l[k+len("finish="):])
					if len(rest) > 0 {
						arr.FinishMin, _ = strconv.ParseFloat(strings.TrimSuffix(rest[0], "min"), 64)
					}
				}
				if k := strings.Index(l, "speed="); k >= 0 {
					rest := strings.Fields(l[k+len("speed="):])
					if len(rest) > 0 {
						arr.Speed = rest[0]
					}
				}
			}
			if arr.Total == 0 {
				arr.Total = len(arr.Members)
				arr.Active = len(arr.Members)
			}
			out = append(out, arr)
		}
	}
	if hasCmd("zpool") {
		if txt, err := runCmd("zpool", "list", "-H", "-o", "name,size,alloc,free,health"); err == nil {
			for _, line := range strings.Split(txt, "\n") {
				f := strings.Fields(line)
				if len(f) < 5 {
					continue
				}
				z := stArray{Name: f[0], Kind: "zfs", Level: "ZFS", State: f[4], Total: 1, Active: 1}
				if f[4] != "ONLINE" {
					z.Failed = true
				}
				out = append(out, z)
			}
		}
	}
	return out, time.Now().Format("15:04:05")
}

/* ---------------- 存储卷 ---------------- */

func stSpaces() []stSpace {
	return stSpacesWith(diskUsages(), stDeviceList())
}

// stSpacesWith 用已经取好的容量与物理盘列表拼存储空间，避免在 stBuild 里重复采集。
func stSpacesWith(usages []DiskUsage, devs []stDev) []stSpace {
	devMap := map[string]stDev{}
	for _, d := range devs {
		devMap[d.Name] = d
	}
	mdstat := ""
	if b, err := hostReadFile("/proc/mdstat"); err == nil {
		mdstat = string(b)
	}
	var out []stSpace
	for _, u := range usages {
		// 存储空间只统计数据卷：系统盘（/ 和 /boot）不算，
		// 否则「总容量」会把系统盘也算进去，跟面板上的存储容量对不上。
		if u.Kind == "0-system" {
			continue
		}
		sp := stSpace{
			Mount: u.Mount, Device: u.Device, FSType: u.FSType,
			Total: u.Total, Used: u.Used, Free: u.Avail,
			TotalText: fmtBytes(u.Total), UsedText: fmtBytes(u.Used), FreeText: fmtBytes(u.Avail),
			Pct: u.Percent,
		}
		if strings.HasPrefix(u.Mount, "/vol") {
			n := strings.TrimPrefix(u.Mount, "/vol")
			sp.Name = "存储空间 " + n
			sp.MountText = u.Mount
		} else {
			sp.Name = filepath.Base(u.Mount)
			sp.MountText = u.Mount
		}
		chain, mds := stChain(u.Device)
		for _, name := range chain {
			if d, ok := devMap[name]; ok {
				sp.Disks = append(sp.Disks, stMember{
					Name: d.Name, Model: d.Model, Serial: d.Serial,
					Size: d.Size, SizeTx: fmtBytes(d.Size), Rota: d.Rotational,
				})
			}
		}
		if len(sp.Disks) > 0 {
			switch {
			case sp.Disks[0].Rota:
				sp.DiskKind = "机械盘"
			case strings.HasPrefix(sp.Disks[0].Name, "mmc"):
				sp.DiskKind = "eMMC"
			default:
				sp.DiskKind = "固态盘"
			}
			sp.Transport = devMap[sp.Disks[0].Name].Interface
		}
		sp.Mode, sp.ModeNote = stModeWith(mds, len(sp.Disks), mdstat)
		switch {
		case u.Percent >= 95:
			sp.Status, sp.StatusText = "danger", "空间告急"
		case u.Percent >= 85:
			sp.Status, sp.StatusText = "warn", "空间偏紧"
		default:
			sp.Status, sp.StatusText = "ok", "正常"
		}
		out = append(out, sp)
	}
	// 数据卷排前面
	sort.SliceStable(out, func(i, j int) bool {
		return strings.HasPrefix(out[i].Mount, "/vol") && !strings.HasPrefix(out[j].Mount, "/vol")
	})
	return out
}

// stChain 顺着 dm → md → 分区 一路展开到物理盘
func stChain(dev string) ([]string, []string) {
	var chain, mds []string
	seen := map[string]bool{}
	var walk func(string)
	walk = func(d string) {
		name := filepath.Base(d)
		if seen[name] {
			return
		}
		seen[name] = true
		if strings.HasPrefix(name, "md") {
			mds = append(mds, name)
		}
		if slaves, err := hostReadDir(filepath.Join("/sys/block", name, "slaves")); err == nil && len(slaves) > 0 {
			for _, s := range slaves {
				walk(s.Name())
			}
			return
		}
		if p := stParentDisk(name); p != name {
			if _, err := hostStat(filepath.Join("/sys/block", p)); err == nil {
				walk(p)
				return
			}
		}
		if !strings.HasPrefix(name, "dm-") && !strings.HasPrefix(name, "md") {
			chain = append(chain, name)
		}
	}
	walk(dev)
	uniq := []string{}
	for _, n := range chain {
		dup := false
		for _, x := range uniq {
			if x == n {
				dup = true
			}
		}
		if !dup {
			uniq = append(uniq, n)
		}
	}
	return uniq, mds
}

func stParentDisk(name string) string {
	switch {
	case strings.HasPrefix(name, "nvme"):
		if i := strings.Index(name, "p"); i > 0 {
			return name[:i]
		}
	case strings.HasPrefix(name, "mmcblk"):
		if i := strings.Index(name, "p"); i > 6 {
			return name[:i]
		}
	}
	if len(name) > 0 && name[len(name)-1] >= '0' && name[len(name)-1] <= '9' {
		for i := len(name) - 1; i > 0; i-- {
			if name[i] < '0' || name[i] > '9' {
				return name[:i+1]
			}
		}
	}
	return name
}

func stModeWith(mds []string, diskCount int, mdstat string) (string, string) {
	if len(mds) > 0 {
		level := "RAID"
		for _, line := range strings.Split(mdstat, "\n") {
			if !strings.HasPrefix(line, mds[0]) || !strings.Contains(line, " : ") {
				continue
			}
			// md0 : active raid1 sda1[0] → 取「 : 」后半段，第 2 个字段才是级别
			rest := strings.Fields(strings.SplitN(line, " : ", 2)[1])
			if len(rest) > 1 {
				level = strings.ToUpper(rest[1])
			}
		}
		if diskCount <= 1 {
			return level, level + " 只挂了 1 块盘，等于没有冗余"
		}
		switch level {
		case "RAID0", "LINEAR":
			return level, level + " 没有冗余，任何一块盘坏都会丢整个卷"
		default:
			return level, "成员盘 " + strconv.Itoa(diskCount) + " 块，有冗余保护"
		}
	}
	if diskCount > 1 {
		return "多盘", "跨 " + strconv.Itoa(diskCount) + " 块盘"
	}
	return "Basic", "单盘，没有冗余；这块盘坏了数据就没了"
}

/* ---------------- 概览 ---------------- */

func stOverviewOf(spaces []stSpace, disks []stDiskRow, arrays []stArray) stOverview {
	var ov stOverview
	for _, s := range spaces {
		ov.Total += s.Total
		ov.Used += s.Used
		ov.Avail += s.Free
	}
	ov.VolCount = len(spaces)
	ov.DiskCount = len(disks)
	if ov.Total > 0 {
		ov.UsedPct = round2(float64(ov.Used) / float64(ov.Total) * 100)
	}
	ov.TotalText = fmtBytes(ov.Total)
	ov.UsedText = fmtBytes(ov.Used)
	ov.AvailText = fmtBytes(ov.Avail)
	ov.DiskText = strconv.Itoa(len(disks)) + " 块"
	lv := "ok"
	for _, d := range disks {
		switch d.Status {
		case "danger":
			lv = "danger"
		case "warn":
			if lv != "danger" {
				lv = "warn"
			}
		}
	}
	ov.HealthLevel = lv
	switch lv {
	case "ok":
		ov.HealthText = "全部正常"
	case "warn":
		ov.HealthText = "有盘需留意"
	default:
		ov.HealthText = "有盘异常"
	}
	for _, d := range disks {
		t := 0.0
		if d.Smart != nil && d.Smart.Temp > 0 {
			t = d.Smart.Temp
		} else if d.Temp != "—" {
			t, _ = strconv.ParseFloat(strings.TrimSuffix(d.Temp, "℃"), 64)
		}
		if t > ov.MaxTemp {
			ov.MaxTemp = t
			ov.MaxTempName = d.Name + " · " + d.ModelFull
		}
	}
	ov.ArrayCount = len(arrays)
	for _, a := range arrays {
		n := len(a.Members)
		if a.Total > n {
			n = a.Total
		}
		if n > ov.ArrayMembers {
			ov.ArrayMembers = n
		}
	}
	return ov
}

/* ---------------- 快照 ---------------- */

func stSnapshots() ([]stSnapGroup, int, string) {
	return stSnapshotsOf(stSpaces())
}

func stSnapshotsOf(spaces []stSpace) ([]stSnapGroup, int, string) {
	var groups []stSnapGroup
	total := 0
	for _, sp := range spaces {
		g := stSnapGroup{Volume: sp.Name, Mount: sp.Mount, FS: sp.FSType}
		switch sp.FSType {
		case "btrfs":
			g.Items, g.Note = stBtrfsSnaps(sp.Mount)
		case "zfs":
			g.Items, g.Note = stZfsSnaps(sp.Mount)
		default:
			g.Note = sp.FSType + " 不支持快照"
		}
		g.Count = len(g.Items)
		total += g.Count
		groups = append(groups, g)
	}
	return groups, total, time.Now().Format("15:04:05")
}

func stBtrfsSnaps(mount string) ([]stSnap, string) {
	if !hasCmd("btrfs") {
		return nil, "系统没有 btrfs 命令"
	}
	out, err := runCmd("btrfs", "subvolume", "list", "-s", "-u", "-t", mount)
	if err != nil && strings.TrimSpace(out) == "" {
		return nil, "读取快照失败：" + err.Error()
	}
	prefix := stSubvolPrefix(mount)
	var items []stSnap
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		// ID gen cgen top level otime(2) uuid path
		if len(f) < 9 || f[0] == "ID" || strings.HasPrefix(f[0], "--") {
			continue
		}
		when := f[5] + " " + f[6]
		path := strings.Join(f[8:], " ")
		rel := strings.TrimPrefix(path, prefix)
		if rel == "" {
			rel = path
		}
		it := stSnap{Path: rel, Sub: rel, When: when}
		if t, err := time.ParseInLocation("2006-01-02 15:04:05", when, time.Local); err == nil {
			it.At = t.Unix()
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].At > items[j].At })
	return items, ""
}

// stSubvolPrefix 返回挂载点自身在文件系统里的路径前缀（FS_TREE 时为空）
func stSubvolPrefix(mount string) string {
	out, err := runCmd("btrfs", "subvolume", "show", mount)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "Path:") {
			p := strings.TrimSpace(strings.TrimPrefix(line, "Path:"))
			if p == "/" || p == "" {
				return ""
			}
			return p + "/"
		}
	}
	return ""
}

func stZfsSnaps(mount string) ([]stSnap, string) {
	if !hasCmd("zfs") {
		return nil, "系统没有 zfs 命令"
	}
	ds := strings.TrimPrefix(mount, "/")
	out, err := runCmd("zfs", "list", "-H", "-p", "-t", "snapshot", "-o", "name,creation,used", "-r", ds)
	if err != nil {
		return nil, "读取 ZFS 快照失败"
	}
	var items []stSnap
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		ts, _ := strconv.ParseInt(f[1], 10, 64)
		used, _ := strconv.ParseUint(f[2], 10, 64)
		items = append(items, stSnap{
			Path: f[0], Sub: strings.TrimPrefix(f[0], ds+"@"),
			When: time.Unix(ts, 0).Format("2006-01-02 15:04:05"), At: ts, Size: fmtBytes(used),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].At > items[j].At })
	return items, ""
}

/* ---------------- 组装 ---------------- */

func stBuild(force bool) map[string]any {
	// 三件互不依赖的采集并行跑，远端模式下少等几轮 RTT
	var (
		usages   []DiskUsage
		devs     []stDev
		arrays   []stArray
		arraysAt string
	)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); usages = diskUsages() }()
	go func() { defer wg.Done(); devs = stDeviceList() }()
	go func() { defer wg.Done(); arrays, arraysAt = stArrays() }()
	wg.Wait()

	spaces := stSpacesWith(usages, devs)

	partOf := map[string][]string{}
	for _, sp := range spaces {
		for _, d := range sp.Disks {
			partOf[d.Name] = append(partOf[d.Name], sp.Mount)
		}
	}

	// SMART 每块盘一条 smartctl（可能要唤醒盘），并行问；结果另有 30 秒缓存
	hasSmart := hasCmd("smartctl")
	sms := make([]stSmart, len(devs))
	var swg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range devs {
		swg.Add(1)
		go func(i int) {
			defer swg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			sms[i] = stSmartCached(devs[i].Name, force)
		}(i)
	}
	var (
		groups []stSnapGroup
		total  int
		snapAt string
	)
	swg.Add(1)
	go func() {
		defer swg.Done()
		groups, total, snapAt = stSnapshotsOf(spaces)
	}()
	swg.Wait()

	var rows []stDiskRow
	for i, d := range devs {
		r := stDiskRow{
			Idx: d.Idx, Name: d.Name, Path: d.Path, Kind: d.Kind,
			TypeShort: d.TypeShort, TypeTitle: d.Kind + " · " + d.Interface,
			ModelFull: d.ModelFull, Interface: d.Interface,
			SizeText: fmtBytes(d.Size), Serial: d.Serial,
		}
		if d.Temp > 0 {
			r.Temp = strconv.FormatFloat(d.Temp, 'f', 0, 64) + "℃"
		} else {
			r.Temp = "—"
		}
		rd, wr := stRate(d.Name)
		r.ReadText = fmtRate(rd)
		r.WriteText = fmtRate(wr)
		r.Asleep = rd == 0 && wr == 0

		sm := sms[i]
		if sm.Temp > 0 {
			r.Temp = strconv.FormatFloat(sm.Temp, 'f', 0, 64) + "℃"
		}
		if sm.PowerOn > 0 {
			r.Hours = stHoursText(sm.PowerOn)
		} else {
			r.Hours = "—"
		}
		r.Smart = &sm
		if sm.Wear > 0 {
			r.Wear = sm.Wear
		}
		if r.Wear == 0 && d.Kind == "emmc" {
			r.Wear = stEmmcWear(d.Name)
		}
		if v := partOf[d.Name]; len(v) > 0 {
			r.MountText = strings.Join(v, "、")
			r.MountTitle = "挂载点 " + r.MountText
		} else {
			r.MountText = "未挂载"
		}
		r.Status, r.StatusText = stDiskStatus(r, sm)
		r.Diag = stDiagOf(r, sm, spaces)
		rows = append(rows, r)
	}

	ov := stOverviewOf(spaces, rows, arrays)

	return map[string]any{
		"overview":  ov,
		"disks":     rows,
		"spaces":    spaces,
		"arrays":    map[string]any{"list": arrays, "at": arraysAt},
		"snapshots": map[string]any{"groups": groups, "total": total, "at": snapAt},
		"tools": map[string]any{
			"smartctl": hasSmart,
			"btrfs":    hasCmd("btrfs"),
			"zfs":      hasCmd("zpool"),
			"mdadm":    hasCmd("mdadm"),
		},
		"at": time.Now().Format("15:04:05"),
	}
}

// 整页数据 10 秒内复用；硬盘的实时读写由 /api/st/live 单独叠加，不触发全量重建。
var (
	stCacheMu  sync.Mutex
	stCacheVal map[string]any
	stCacheAt  time.Time
	stCacheGen int64
	stBuildMu  sync.Mutex
)

const stCacheTTL = 10 * time.Second

func stStoreCache(v map[string]any, gen int64) {
	stCacheMu.Lock()
	stCacheVal, stCacheAt, stCacheGen = v, time.Now(), gen
	stCacheMu.Unlock()
}

func stGet(force bool) map[string]any {
	gen := srcGen()
	if !force {
		stCacheMu.Lock()
		if stCacheVal != nil && stCacheGen == gen && time.Since(stCacheAt) < stCacheTTL {
			v := stCacheVal
			stCacheMu.Unlock()
			return v
		}
		stCacheMu.Unlock()
	}
	stBuildMu.Lock()
	defer stBuildMu.Unlock()
	if !force {
		stCacheMu.Lock()
		if stCacheVal != nil && stCacheGen == gen && time.Since(stCacheAt) < stCacheTTL {
			v := stCacheVal
			stCacheMu.Unlock()
			return v
		}
		stCacheMu.Unlock()
	}
	v := stBuild(force)
	// 构建期间切了主机：这份是上一台机器的数据，不能按新代次缓存
	if srcGen() == gen {
		stStoreCache(v, gen)
	}
	return v
}

// stSnapshot 拿最近一次完整结果（不因过期而重建），给 2 秒一次的实时轮询叠加读写速率用。
func stSnapshot() map[string]any {
	stCacheMu.Lock()
	if stCacheVal != nil && stCacheGen == srcGen() {
		v := stCacheVal
		stCacheMu.Unlock()
		return v
	}
	stCacheMu.Unlock()
	return stGet(false)
}

func stResetCaches() {
	stSmartMu.Lock()
	stSmartCache = map[string]stSmartEntry{}
	stSmartMu.Unlock()
	stCacheMu.Lock()
	stCacheVal, stCacheAt, stCacheGen = nil, time.Time{}, 0
	stCacheMu.Unlock()
}

func stEmmcWear(name string) int {
	raw := stReadStr(filepath.Join("/sys/block", name, "device/life_time"))
	f := strings.Fields(raw)
	if len(f) >= 2 {
		if v, err := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 8); err == nil {
			if v >= 0x0B {
				return 100
			}
			if v >= 1 && v <= 0x0A {
				return int(v) * 10
			}
		}
	}
	return 0
}

func stDiskStatus(r stDiskRow, sm stSmart) (string, string) {
	if sm.Available && sm.Health == "FAILED" {
		return "danger", "SMART 失败"
	}
	for _, a := range sm.Attrs {
		if a.Level == "danger" {
			return "danger", "有坏扇区"
		}
	}
	if r.Wear >= 90 {
		return "danger", "寿命将尽"
	}
	if r.Wear >= 80 {
		return "warn", "寿命偏紧"
	}
	if sm.Available && sm.Temp >= 55 {
		return "warn", "温度偏高"
	}
	if sm.Available && sm.Health == "WARNING" {
		return "warn", "SMART 告警"
	}
	for _, a := range sm.Attrs {
		if a.Level == "warn" {
			return "warn", "接口有错"
		}
	}
	return "ok", "正常"
}

func stDiagOf(r stDiskRow, sm stSmart, spaces []stSpace) stDiag {
	d := stDiag{Level: "ok", Title: "这块盘状态正常", Extra: []string{}}
	if sm.Available {
		parts := []string{}
		if sm.Health == "PASSED" {
			parts = append(parts, "SMART 自检通过")
		}
		if sm.Temp > 0 {
			parts = append(parts, "当前 "+strconv.FormatFloat(sm.Temp, 'f', 0, 64)+"℃")
		}
		if sm.PowerOn > 0 {
			parts = append(parts, "累计通电 "+stHoursText(sm.PowerOn))
		}
		d.Body = strings.Join(parts, "，") + "。"
	} else {
		d.Body = sm.Message
		if d.Body == "" {
			d.Body = "读不到 SMART，只能用系统层面的数据判断这块盘。"
		}
	}
	switch r.Status {
	case "danger":
		d.Level = "danger"
		d.Title = "这块盘有硬伤，尽快备份并准备更换"
		if r.Wear >= 90 {
			d.Body = "写入寿命已经用掉 " + strconv.Itoa(r.Wear) + "%，闪存块随时可能开始失效。"
		} else {
			d.Body = "SMART 里出现了坏扇区或自检失败。坏道不会自己变好，只会越来越多。"
		}
		d.Extra = append(d.Extra, "先把这个卷里重要的数据拷到别的盘，再考虑换盘。")
	case "warn":
		d.Level = "warn"
		d.Title = "这块盘有值得留意的信号"
		if r.Wear >= 80 {
			d.Body = "写入寿命已用 " + strconv.Itoa(r.Wear) + "%，还够用一阵，但该准备替换了。"
		} else if sm.Temp >= 55 {
			d.Body = "温度到 " + strconv.FormatFloat(sm.Temp, 'f', 0, 64) + "℃，长期高温会让盘老得更快。"
		}
	}
	for _, sp := range spaces {
		for _, dd := range sp.Disks {
			if dd.Name == r.Name {
				d.Extra = append(d.Extra, "承载 "+sp.Mount+"（"+sp.Name+"），已用 "+strconv.FormatFloat(sp.Pct, 'f', 1, 64)+"%")
			}
		}
	}
	return d
}

func apiStorage(w http.ResponseWriter, r *http.Request) {
	fresh := r.URL.Query().Get("fresh") == "1" || r.URL.Query().Get("fresh") == "true"
	ok(w, stGet(fresh))
}

// apiStLive 只刷新硬盘的实时读写速率，复用最近一次完整快照里的其余字段，
// 不再每 2 秒跑一遍 smartctl / 存储卷 / 快照。
func apiStLive(w http.ResponseWriter, r *http.Request) {
	base := stSnapshot()
	out := make(map[string]any, len(base))
	for k, v := range base {
		out[k] = v
	}
	if rows, ok := base["disks"].([]stDiskRow); ok {
		cp := make([]stDiskRow, len(rows))
		copy(cp, rows)
		for i := range cp {
			rd, wr := stRate(cp[i].Name)
			cp[i].ReadText = fmtRate(rd)
			cp[i].WriteText = fmtRate(wr)
			cp[i].Asleep = rd == 0 && wr == 0
		}
		out["disks"] = cp
	}
	out["at"] = time.Now().Format("15:04:05")
	ok(w, out)
}

func apiStorageSmart(w http.ResponseWriter, r *http.Request) {
	dev := r.URL.Query().Get("dev")
	if dev == "" {
		fail(w, errText("缺少 dev 参数"))
		return
	}
	sm := stSmartOf(dev)
	ok(w, map[string]any{"smart": sm, "kpis": stSmartKPIs(&sm)})
}

func apiStSelfTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		fail(w, errText("需要 POST"))
		return
	}
	var in struct {
		Dev  string `json:"dev"`
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if in.Dev == "" || (in.Mode != "short" && in.Mode != "long") {
		fail(w, errText("参数不对"))
		return
	}
	if !hasCmd("smartctl") {
		fail(w, errText("系统没有 smartctl，跑不了自检"))
		return
	}
	out, err := runCmd("smartctl", "-t", in.Mode, "/dev/"+in.Dev)
	if err != nil && strings.TrimSpace(out) == "" {
		fail(w, errText("启动自检失败："+err.Error()))
		return
	}
	ok(w, map[string]any{"message": strings.TrimSpace(out)})
}

type errText string

func (e errText) Error() string { return string(e) }
