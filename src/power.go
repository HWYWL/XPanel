package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 系统功耗：有 RAPL 就读真实 CPU 能耗，没有就按平台估算（ARM / 低功耗 x86 / 桌面 x86 三档系数）。
// 采样点存在 hw-trend.json 里（和传感器趋势共用一份），5 分钟一个点，保留 35 天。

type PowerTier struct {
	UpTo  float64 `json:"up_to"`
	Price float64 `json:"price"`
}

type PowerRange struct {
	Start string  `json:"start"`
	End   string  `json:"end"`
	Price float64 `json:"price"`
	Kind  string  `json:"kind"`
}

type PowerCfg struct {
	Price  float64      `json:"price"`
	TierOn bool         `json:"tier_on"`
	Tiers  []PowerTier  `json:"tiers"`
	TouOn  bool         `json:"tou_on"`
	Ranges []PowerRange `json:"ranges"`
}

var (
	powerMu    sync.Mutex
	powerCfg   *PowerCfg
	raplPrev   uint64
	raplPrevAt time.Time
	raplLastW  float64
	lastPowerW float64
)

func defaultPowerCfg() PowerCfg {
	return PowerCfg{
		Price: 0.6,
		Tiers: []PowerTier{{UpTo: 180, Price: 0.5}, {UpTo: 400, Price: 0.55}, {UpTo: 0, Price: 0.8}},
		Ranges: []PowerRange{
			{Start: "08:00", End: "11:00", Price: 1, Kind: "peak"},
			{Start: "11:00", End: "18:00", Price: 0.55, Kind: "flat"},
			{Start: "18:00", End: "21:00", Price: 1, Kind: "peak"},
			{Start: "23:00", End: "07:00", Price: 0.3, Kind: "valley"},
		},
	}
}

func loadPowerCfg() {
	c := defaultPowerCfg()
	if b, err := hostReadFile(dataPath("hw-power.json")); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if len(c.Tiers) == 0 {
		c.Tiers = defaultPowerCfg().Tiers
	}
	if len(c.Ranges) == 0 {
		c.Ranges = defaultPowerCfg().Ranges
	}
	powerCfg = &c
}

func savePowerCfg() {
	b, _ := json.Marshal(powerCfg)
	_ = hostWriteFile(dataPath("hw-power.json"), b, 0o644)
}

// powerModel 平台系数：ARM / 低功耗 x86 / 桌面 x86 的待机与满载差别很大，
// 用桌面级系数估 ARM 会把整机算成几十瓦，看着就像出错了。
func powerModel() (model, label string, idle, full, base float64) {
	if envHasRAPL() {
		return "x86", "", 0, 0, 0
	}
	switch archName() {
	case "aarch64", "arm":
		return "arm", "ARM 平台：CPU 待机 1W、满载 6W，主板 2.5W（整机通常几瓦到十几瓦，硬盘另算）", 1, 6, 2.5
	}
	m := strings.ToLower(cpuModel())
	for _, kw := range []string{"atom", "celeron", "pentium", "n100", "n5105", "j4125", "j1900", "n305", "n100"} {
		if strings.Contains(m, kw) {
			return "lowpower-x86", "低功耗 x86：CPU 待机 4W、满载 15W，主板 8W", 4, 15, 8
		}
	}
	return "x86", "桌面级 x86：CPU 待机 12W、满载 65W，主板 18W（不含独显）", 12, 65, 18
}

var (
	raplEnvMu  sync.Mutex
	raplEnvKey string
	raplEnvOK  bool
	raplEnvAt  time.Time
)

func envHasRAPL() bool {
	key := strconv.FormatInt(srcGen(), 10)
	raplEnvMu.Lock()
	if raplEnvKey == key && time.Since(raplEnvAt) < 60*time.Second {
		v := raplEnvOK
		raplEnvMu.Unlock()
		return v
	}
	raplEnvMu.Unlock()
	_, err := hostStat("/sys/class/powercap/intel-rapl:0/energy_uj")
	good := err == nil
	raplEnvMu.Lock()
	raplEnvKey, raplEnvOK, raplEnvAt = key, good, time.Now()
	raplEnvMu.Unlock()
	return good
}

func raplEnergy() uint64 {
	b, err := hostReadFile("/sys/class/powercap/intel-rapl:0/energy_uj")
	if err != nil {
		return 0
	}
	v, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return v
}

// diskPowerStats 机械盘与固态盘的功耗差别很大：这里只统计整盘（不含分区）
func diskPowerStats() (total, spinning int) {
	entries, _ := hostReadDir("/sys/block")
	var names []string
	var pf []string
	for _, e := range entries {
		n := e.Name()
		if strings.HasPrefix(n, "loop") || strings.HasPrefix(n, "ram") || strings.HasPrefix(n, "zram") ||
			strings.HasPrefix(n, "dm-") || strings.HasPrefix(n, "md") || strings.HasPrefix(n, "sr") {
			continue
		}
		names = append(names, n)
		pf = append(pf, "/sys/block/"+n+"/queue/rotational")
	}
	hostPrefetch(pf...)
	total = len(names)
	for _, n := range names {
		if readTrim("/sys/block/"+n+"/queue/rotational") == "1" {
			spinning++
		}
	}
	return
}

func powerSample() float64 {
	if envHasRAPL() {
		cur := raplEnergy()
		now := time.Now()
		powerMu.Lock()
		if raplPrev > 0 && cur >= raplPrev && now.Sub(raplPrevAt).Seconds() >= 1 {
			dt := now.Sub(raplPrevAt).Seconds()
			w := float64(cur-raplPrev) / 1e6 / dt
			raplLastW = w
		}
		raplPrev, raplPrevAt = cur, now
		w := raplLastW
		powerMu.Unlock()
		if w > 0 {
			_, _, idle, full, base := powerModel()
			_ = idle
			_ = full
			dt, ds := diskPowerStats()
			total := w + base + float64(dt-ds)*1.2 + float64(ds)*4.5
			powerMu.Lock()
			lastPowerW = total
			powerMu.Unlock()
			return round2(total)
		}
	}
	usage := lastSample().CPU
	_, _, idle, full, base := powerModel()
	cpuW := idle + (full-idle)*usage/100
	dt, ds := diskPowerStats()
	total := cpuW + base + float64(dt-ds)*1.2 + float64(ds)*4.5
	powerMu.Lock()
	lastPowerW = total
	powerMu.Unlock()
	return round2(total)
}

func powerParts() (cpuW, diskW, baseW float64, spinning, total int) {
	dt, ds := diskPowerStats()
	diskW = float64(dt-ds)*1.2 + float64(ds)*4.5
	usage := lastSample().CPU
	_, _, idle, full, base := powerModel()
	cpuW = idle + (full-idle)*usage/100
	if envHasRAPL() {
		powerMu.Lock()
		w := raplLastW
		powerMu.Unlock()
		if w > 0 {
			cpuW = w
		}
	}
	return round2(cpuW), round2(diskW), base, ds, dt
}

// priceAt 当前小时单价（峰谷模式）
func priceAt(cfg PowerCfg, t time.Time) (float64, string) {
	if !cfg.TouOn {
		return cfg.Price, ""
	}
	hhmm := t.Format("15:04")
	for _, r := range cfg.Ranges {
		if inRange(hhmm, r.Start, r.End) {
			return r.Price, r.Kind
		}
	}
	return cfg.Price, ""
}

func inRange(v, start, end string) bool {
	if start == end {
		return true
	}
	if start < end {
		return v >= start && v < end
	}
	return v >= start || v < end
}

// tierCost 阶梯电价：按用电量分段累计
func tierCost(cfg PowerCfg, kwh float64) float64 {
	if !cfg.TierOn || len(cfg.Tiers) == 0 {
		p, _ := priceAt(cfg, time.Now())
		return kwh * p
	}
	rest := kwh
	prev := 0.0
	var cost float64
	for _, t := range cfg.Tiers {
		if t.UpTo <= 0 {
			cost += rest * t.Price
			rest = 0
			break
		}
		span := t.UpTo - prev
		if span <= 0 {
			continue
		}
		take := rest
		if take > span {
			take = span
		}
		cost += take * t.Price
		rest -= take
		prev = t.UpTo
		if rest <= 0 {
			break
		}
	}
	if rest > 0 {
		cost += rest * cfg.Price
	}
	return cost
}

func avgPrice(cfg PowerCfg) float64 {
	if !cfg.TouOn || len(cfg.Ranges) == 0 {
		return cfg.Price
	}
	// 按分钟覆盖算加权：跨午夜的时段也按实际长度算
	minutes := map[int]float64{}
	for _, r := range cfg.Ranges {
		s, ok1 := clockMinutes(r.Start)
		e, ok2 := clockMinutes(r.End)
		if !ok1 || !ok2 {
			continue
		}
		cur := s
		for i := 0; i < 24*60; i++ {
			if cur == e {
				break
			}
			minutes[cur] = r.Price
			cur = (cur + 1) % (24 * 60)
		}
	}
	if len(minutes) == 0 {
		return cfg.Price
	}
	var sum float64
	for _, p := range minutes {
		sum += p
	}
	return sum / float64(len(minutes))
}

func clockMinutes(s string) (int, bool) {
	f := strings.SplitN(s, ":", 2)
	if len(f) != 2 {
		return 0, false
	}
	h, err1 := strconv.Atoi(f[0])
	m, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		return 0, false
	}
	return h*60 + m, true
}

// powerBuckets 把采样点聚合成小时 / 天两个粒度
func powerBuckets(samples []hwSample, from, to time.Time, byHour bool) []map[string]any {
	type bucket struct {
		sumW  float64
		n     int
		label string
	}
	bs := map[string]*bucket{}
	order := []string{}
	for _, s := range samples {
		t := time.Unix(s.T, 0)
		if t.Before(from) || !t.Before(to) {
			continue
		}
		var key, label string
		if byHour {
			key = t.Format("2006-01-02 15")
			label = t.Format("15") + ":00"
		} else {
			key = t.Format("2006-01-02")
			label = t.Format("01-02")
		}
		b := bs[key]
		if b == nil {
			b = &bucket{label: label}
			bs[key] = b
			order = append(order, key)
		}
		b.sumW += s.W
		b.n++
	}
	sort.Strings(order)
	out := make([]map[string]any, 0, len(order))
	for _, k := range order {
		b := bs[k]
		avg := b.sumW / float64(b.n)
		out = append(out, map[string]any{
			"label": b.label,
			"kwh":   round3(avg / 1000),
		})
	}
	return out
}

func round3(v float64) float64 {
	return float64(int(v*1000+0.5)) / 1000
}

func sumKWh(samples []hwSample, from, to time.Time) float64 {
	var total float64
	for i, s := range samples {
		t := time.Unix(s.T, 0)
		if t.Before(from) || !t.Before(to) {
			continue
		}
		// 每个采样点代表到下一个点的时长，最长按 5 分钟算
		span := 5.0
		if i+1 < len(samples) {
			d := (samples[i+1].T - s.T) / 60
			if d > 0 && d < 60 {
				span = float64(d)
			}
		}
		total += s.W / 1000 * span / 60
	}
	return total
}

func snapshotSamples() []hwSample {
	hwTrendMu.Lock()
	defer hwTrendMu.Unlock()
	out := make([]hwSample, len(hwTrendCache))
	copy(out, hwTrendCache)
	return out
}

func powerDetail() map[string]any {
	powerMu.Lock()
	cfg := PowerCfg{}
	if powerCfg != nil {
		cfg = *powerCfg
	}
	lastW := lastPowerW
	powerMu.Unlock()
	if lastW == 0 {
		lastW = powerSample()
	}
	cpuW, diskW, baseW, spinning, total := powerParts()
	model, label, _, _, _ := powerModel()

	samples := snapshotSamples()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	monthStart := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	yearStart := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, now.Location())

	todayKWh := sumKWh(samples, dayStart, now)
	monthKWh := sumKWh(samples, monthStart, now)
	yearKWh := sumKWh(samples, yearStart, now)

	// 平均功率：优先今天有数据的区间，没有就用全部采样
	var sumW float64
	var nW int
	for _, s := range samples {
		if time.Unix(s.T, 0).After(dayStart) && s.W > 0 {
			sumW += s.W
			nW++
		}
	}
	avgW := 0.0
	if nW > 0 {
		avgW = sumW / float64(nW)
	} else if len(samples) > 0 {
		var s2 float64
		for _, s := range samples {
			s2 += s.W
		}
		avgW = s2 / float64(len(samples))
	}

	// 本月预估：按已过的天数比例外推（含今天）
	elapsedDays := float64(now.Day()-1) + float64(now.Hour())/24
	if elapsedDays < 0.5 {
		elapsedDays = 0.5
	}
	daysInMonth := float64(time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, now.Location()).Day())
	estMonthKWh := monthKWh / elapsedDays * daysInMonth
	if yearKWh > 0 && avgW > 0 {
		yearKWh = avgW * 8760 / 1000
	}

	nowP, nowKind := priceAt(cfg, now)
	ap := avgPrice(cfg)
	todayCost := 0.0
	if cfg.TouOn {
		// 分时：按每小时采样点的平均功率乘该小时单价
		byHour := powerBuckets(samples, dayStart, now, true)
		for _, b := range byHour {
			kwh, _ := b["kwh"].(float64)
			label, _ := b["label"].(string)
			p, _ := priceAt(cfg, time.Date(now.Year(), now.Month(), now.Day(), atoiSafe(strings.SplitN(label, ":", 2)[0]), 0, 0, 0, now.Location()))
			todayCost += kwh * p
		}
	} else if cfg.TierOn {
		before := monthKWh - todayKWh
		todayCost = tierCost(cfg, before+todayKWh) - tierCost(cfg, before)
	} else {
		todayCost = todayKWh * cfg.Price
	}
	monthCost := tierCost(cfg, monthKWh)
	estMonthCost := monthCost / elapsedDays * daysInMonth
	if monthKWh > 0 {
		estMonthCost = monthCost / monthKWh * estMonthKWh
	}
	yearCost := yearKWh * ap

	return map[string]any{
		"source":         map[bool]string{true: "rapl", false: "estimate"}[envHasRAPL()],
		"rapl_ok":        envHasRAPL(),
		"model":          model,
		"model_label":    label,
		"cpu_w":          cpuW,
		"disk_w":         diskW,
		"base_w":         baseW,
		"total_w":        round2(cpuW + diskW + baseW),
		"current_w":      round2(lastW),
		"disk_spinning":  spinning,
		"disk_total":     total,
		"price_per_kwh":  cfg.Price,
		"tier_on":        cfg.TierOn,
		"tiers":          cfg.Tiers,
		"tou_on":         cfg.TouOn,
		"ranges":         cfg.Ranges,
		"now_price":      nowP,
		"now_kind":       nowKind,
		"avg_price":      round2(ap),
		"today_kwh":      round3(todayKWh),
		"today_cost":     round3(todayCost),
		"month_kwh":      round3(monthKWh),
		"month_cost":     round3(monthCost),
		"est_month_kwh":  round3(estMonthKWh),
		"est_month_cost": round3(estMonthCost),
		"year_kwh":       round3(yearKWh),
		"year_cost":      round3(yearCost),
		"avg_w":          round2(avgW),
		"sample_count":   len(samples),
	}
}

func apiPower(w http.ResponseWriter, r *http.Request) {
	rng := r.URL.Query().Get("range")
	if rng == "" {
		rng = "today"
	}
	now := time.Now()
	loc := now.Location()
	var from, to time.Time
	byHour := true
	switch rng {
	case "today":
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		to = from.Add(24 * time.Hour)
	case "yesterday":
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -1)
		to = from.Add(24 * time.Hour)
	case "7d":
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -6)
		to = now.Add(time.Minute)
		byHour = false
	case "30d":
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -29)
		to = now.Add(time.Minute)
		byHour = false
	default:
		from = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
		to = from.Add(24 * time.Hour)
	}
	d := powerDetail()
	// 空桶补齐：小时维度补 24 个点、天维度补满区间，避免曲线只画一半
	buckets := powerBuckets(snapshotSamples(), from, to, byHour)
	var pts []map[string]any
	if byHour {
		for h := 0; h < 24; h++ {
			label := pad2(h) + ":00"
			found := false
			for _, b := range buckets {
				if b["label"] == label {
					pts = append(pts, b)
					found = true
					break
				}
			}
			if !found {
				pts = append(pts, map[string]any{"label": label, "kwh": 0})
			}
		}
	} else {
		for day := from; day.Before(to); day = day.AddDate(0, 0, 1) {
			label := day.Format("01-02")
			found := false
			for _, b := range buckets {
				if b["label"] == label {
					pts = append(pts, b)
					found = true
					break
				}
			}
			if !found {
				pts = append(pts, map[string]any{"label": label, "kwh": 0})
			}
		}
	}
	// 单价折算每个点的电费
	cfg := PowerCfg{}
	powerMu.Lock()
	if powerCfg != nil {
		cfg = *powerCfg
	}
	powerMu.Unlock()
	for _, p := range pts {
		kwh, _ := p["kwh"].(float64)
		p["cost"] = round3(tierCost(cfg, kwh))
	}
	d["points"] = pts
	d["range"] = rng
	ok(w, d)
}

func pad2(v int) string {
	if v < 10 {
		return "0" + strconv.Itoa(v)
	}
	return strconv.Itoa(v)
}

func apiPowerPrice(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		apiPower(w, r)
		return
	}
	var in PowerCfg
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if in.Price <= 0 {
		in.Price = 0.6
	}
	powerMu.Lock()
	powerCfg = &in
	savePowerCfg()
	powerMu.Unlock()
	ok(w, powerDetail())
}
