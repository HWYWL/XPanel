package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 监控大屏专用接口：一次把「总览 + 块设备 + 磁盘实时读写 + 体检告警 + 事件流 + 归属地」
// 打包给前端，避免大屏每 5 秒打四五个接口。整包缓存 2.5 秒。

type DiskIOSpeed struct {
	Name  string  `json:"name"`
	Read  float64 `json:"read"`  // B/s
	Write float64 `json:"write"` // B/s
}

type GeoInfo struct {
	OK      bool    `json:"ok"`
	IP      string  `json:"ip"`
	Country string  `json:"country"`
	Region  string  `json:"region"`
	City    string  `json:"city"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
	Note    string  `json:"note"`
}

type ScreenData struct {
	Ov      *OverviewResp  `json:"ov"`
	Devices []DiskDev      `json:"devices"`
	IO      []DiskIOSpeed  `json:"io"`
	Check   *CheckupResult `json:"check"`
	Events  []NotifyEvent  `json:"events"`
	Geo     GeoInfo        `json:"geo"`
	Version string         `json:"version"`
	Build   string         `json:"build"`
}

var (
	scrMu  sync.Mutex
	scrAt  time.Time
	scrRaw []byte
	ioPrev map[string]DiskIO
	ioAt   time.Time
	geoTry time.Time
	geoVal GeoInfo
)

func apiScreen(w http.ResponseWriter, r *http.Request) {
	scrMu.Lock()
	if scrRaw != nil && time.Since(scrAt) < 2500*time.Millisecond {
		b := scrRaw
		scrMu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(b)
		return
	}
	scrMu.Unlock()

	data := buildScreen()

	payload, err := json.Marshal(map[string]any{"ok": true, "data": data})
	if err != nil {
		http.Error(w, "encode failed", 500)
		return
	}
	scrMu.Lock()
	scrRaw, scrAt = payload, time.Now()
	scrMu.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(payload)
}

func buildScreen() ScreenData {
	ov := overviewGet()

	checkMu.RLock()
	var ck *CheckupResult
	if lastCheck != nil {
		cp := *lastCheck
		cp.Items = nil // 大屏只要分数与告警条目，明细不上车
		if len(cp.Groups) > 0 {
			groups := make([]CheckGroup, 0, len(cp.Groups))
			for _, g := range cp.Groups {
				g.Issues = nil
				groups = append(groups, g)
			}
			cp.Groups = groups
		}
		ck = &cp
	}
	checkMu.RUnlock()

	notifyMu.Lock()
	events := make([]NotifyEvent, len(notifyEvents))
	copy(events, notifyEvents)
	notifyMu.Unlock()
	sort.SliceStable(events, func(i, j int) bool { return events[i].Time > events[j].Time })
	if len(events) > 8 {
		events = events[:8]
	}

	geo := geoOf(ov.PublicIP)

	return ScreenData{
		Ov:      &ov,
		Devices: blockDevicesAll(),
		IO:      diskRates(),
		Check:   ck,
		Events:  events,
		Geo:     geo,
		Version: version,
		Build:   buildNum,
	}
}

// diskRates 把 /proc/diskstats 的累计字节换成 B/s（两次调用之间的差值）。
func diskRates() []DiskIOSpeed {
	cur := diskIO()
	now := time.Now()
	dt := now.Sub(ioAt).Seconds()

	out := make([]DiskIOSpeed, 0, len(cur))
	prev := ioPrev
	for _, d := range cur {
		s := DiskIOSpeed{Name: d.Name}
		if p, ok := prev[d.Name]; ok && dt > 0.2 {
			if d.Read >= p.Read {
				s.Read = (d.Read - p.Read) / dt
			}
			if d.Write >= p.Write {
				s.Write = (d.Write - p.Write) / dt
			}
		}
		out = append(out, s)
	}
	ioPrev, ioAt = map[string]DiskIO{}, now
	for _, d := range cur {
		ioPrev[d.Name] = d
	}
	return out
}

// blockDevicesAll 比硬盘页那份更全：带上 eMMC 的 boot0/boot1 与阵列，
// 大屏的「硬盘状态」表才有内容可列（与牛管家一致）。
func blockDevicesAll() []DiskDev {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return nil
	}
	var out []DiskDev
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") ||
			strings.HasPrefix(name, "zram") || strings.HasPrefix(name, "sr") ||
			strings.HasPrefix(name, "dm-") {
			continue
		}
		base := filepath.Join("/sys/block", name)
		d := DiskDev{Name: name, Kind: "disk"}
		if b, err := os.ReadFile(filepath.Join(base, "size")); err == nil {
			if v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64); err == nil {
				d.Size = v * 512
			}
		}
		if d.Size < 1<<20 {
			continue
		}
		parent := name
		if i := strings.Index(name, "boot"); i > 0 {
			parent = name[:i]
		}
		for _, f := range []string{"device/model", "device/name"} {
			if b, err := os.ReadFile(filepath.Join(base, f)); err == nil {
				if s := strings.TrimSpace(string(b)); s != "" {
					d.Model = s
					break
				}
			}
		}
		if d.Model == "" && parent != name {
			for _, f := range []string{"device/model", "device/name"} {
				if b, err := os.ReadFile(filepath.Join("/sys/block", parent, f)); err == nil {
					if s := strings.TrimSpace(string(b)); s != "" {
						d.Model = s
						break
					}
				}
			}
		}
		switch {
		case strings.HasPrefix(name, "nvme"):
			d.Kind = "SSD"
		case strings.HasPrefix(name, "mmc"):
			d.Kind = "SSD"
		case strings.HasPrefix(name, "md"):
			d.Kind = "阵列"
		case strings.HasPrefix(name, "sd"), strings.HasPrefix(name, "hd"):
			if b, err := os.ReadFile(filepath.Join(base, "queue/rotational")); err == nil && strings.TrimSpace(string(b)) == "1" {
				d.Kind = "HDD"
			} else {
				d.Kind = "SSD"
			}
		}
		out = append(out, d)
	}
	rank := func(name string) int {
		switch {
		case strings.HasPrefix(name, "md"):
			return 2 // 阵列排在最后，先列物理盘
		case strings.Contains(name, "boot"):
			return 1
		}
		return 0
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := rank(out[i].Name), rank(out[j].Name)
		if ri != rj {
			return ri < rj
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// ---- TCP 连接计数（给采样器用，读 /proc/net/tcp 比 ss 便宜得多） ----

func tcpEstablished() (all, ext int) {
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(string(b), "\n")
		// 先收监听端口：只有「连到本机监听端口」的才算外部访问，
		// 否则会把 NAS 自己出网的连接也算成外部来访（CowButler 就常连着云端）。
		listen := map[string]bool{}
		for i := 1; i < len(lines); i++ {
			f := strings.Fields(lines[i])
			if len(f) < 4 {
				continue
			}
			if f[3] == "0A" {
				listen[localPort(f[1])] = true
			}
		}
		for i := 1; i < len(lines); i++ {
			f := strings.Fields(lines[i])
			if len(f) < 4 || f[3] != "01" { // 01 = ESTABLISHED
				continue
			}
			all++
			if !listen[localPort(f[1])] {
				continue
			}
			if ip := hexAddr(f[2]); ip != nil && !isPrivateIP(ip.String()) {
				ext++
			}
		}
	}
	return
}

func localPort(s string) string {
	if i := strings.LastIndexByte(s, ':'); i >= 0 {
		return strings.TrimLeft(s[i+1:], "0")
	}
	return s
}

func hexAddr(s string) net.IP {
	if i := strings.IndexByte(s, ':'); i > 0 {
		s = s[:i]
	}
	switch len(s) {
	case 8:
		v, err := strconv.ParseUint(s, 16, 32)
		if err != nil {
			return nil
		}
		return net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
	case 32:
		b := make([]byte, 16)
		for i := 0; i < 4; i++ {
			v, err := strconv.ParseUint(s[i*8:(i+1)*8], 16, 32)
			if err != nil {
				return nil
			}
			b[i*4+0], b[i*4+1], b[i*4+2], b[i*4+3] = byte(v), byte(v>>8), byte(v>>16), byte(v>>24)
		}
		return net.IP(b)
	}
	return nil
}

// ---- 公网出口归属地（大屏地图上的「本机」标记） ----
// 只用公开 IP 查一次、缓存 12 小时；查不到就空着，前端会显示「位置未知」。

func geoOf(ip string) GeoInfo {
	if ip == "" {
		return GeoInfo{}
	}
	scrMu.Lock()
	cached := geoVal
	fresh := cached.IP == ip && cached.OK && time.Since(geoTry) < 12*time.Hour
	scrMu.Unlock()
	if fresh {
		return cached
	}
	// 后台刷新，别把这次请求挂住
	go refreshGeo(ip)
	return cached
}

var geoMu sync.Mutex

func geoFetch(url string) ([]byte, error) {
	client := &http.Client{Timeout: 6 * time.Second}
	req, _ := http.NewRequest("GET", url, nil)
	req.Header.Set("User-Agent", "xpanel/"+version)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("status %s", resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4096))
}

func refreshGeo(ip string) {
	geoMu.Lock()
	defer geoMu.Unlock()
	scrMu.Lock()
	if geoVal.IP == ip && (geoVal.OK && time.Since(geoTry) < 12*time.Hour || !geoVal.OK && time.Since(geoTry) < 10*time.Minute) {
		scrMu.Unlock()
		return
	}
	scrMu.Unlock()

	g := GeoInfo{IP: ip}
	const api = "http://ip-api.com/json/%s?lang=zh-CN&fields=status,country,regionName,city,lat,lon"
	url := fmt.Sprintf(api, ip)
	body, err := geoFetch(url)
	if err != nil {
		// Go 的 http 在某些 fnOS 环境里连上却不回包（curl 却正常），兜一层 curl
		body, err = exec.Command("curl", "-s", "-m", "6", "--max-time", "6", url).Output()
	}
	if err != nil {
		g.Note = "定位请求失败：" + err.Error()
	} else {
		var r struct {
			Status  string  `json:"status"`
			Country string  `json:"country"`
			Region  string  `json:"regionName"`
			City    string  `json:"city"`
			Lat     float64 `json:"lat"`
			Lon     float64 `json:"lon"`
		}
		if json.Unmarshal(body, &r) == nil && r.Status == "success" {
			g.OK, g.Country, g.Region, g.City, g.Lat, g.Lon = true, r.Country, r.Region, r.City, r.Lat, r.Lon
		} else if g.Note == "" {
			g.Note = "定位接口未返回结果"
		}
	}
	if !g.OK && g.Note == "" {
		g.Note = "出口 IP 未定位"
	}
	scrMu.Lock()
	geoVal, geoTry = g, time.Now()
	scrMu.Unlock()
}
