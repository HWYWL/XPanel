package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------- 设置 ----------------

type Settings struct {
	NavHidden    []string `json:"nav_hidden"`
	RefreshSec   int      `json:"refresh_sec"`
	NotifyOn     bool     `json:"notify_on"`
	TempWarn     float64  `json:"temp_warn"`
	DiskWarn     float64  `json:"disk_warn"`
	MemWarn      float64  `json:"mem_warn"`
	Compact      bool     `json:"compact"`
	ShowAiButton bool     `json:"show_ai_button"`

	// 监控大屏
	ScreenEnabled bool   `json:"screen_enabled"`
	ScreenOpen    string `json:"screen_open"` // embed / window
	ScreenPass    string `json:"screen_pass"`

	// 数据与维护
	EventKeep      int  `json:"event_keep_count"`
	AutoQuarantine bool `json:"auto_quarantine"`

	// 通知策略（渠道单独存 notify_channels.json）
	Policy NotifyPolicy `json:"notify_policy"`
	// AI 助手（Key 单独存 ai_key，不进这里）
	Ai AiSettings `json:"ai"`
	// 联网代理
	Proxy ProxySettings `json:"proxy"`

	// 局域网访问（桌面客户端）：打开后手机/平板能连这块面板，需要登录密码
	LanAccess bool `json:"lan_access"`

	// 旧字段：1.4.1 之前叫 bigscreen_pass，读的时候迁移到 ScreenPass
	BigscreenPass string `json:"bigscreen_pass,omitempty"`
}

func defaultSettings() Settings {
	return Settings{
		RefreshSec:    5,
		NotifyOn:      true,
		TempWarn:      70,
		DiskWarn:      85,
		MemWarn:       85,
		ShowAiButton:  true,
		ScreenEnabled: true,
		ScreenOpen:    "window",
		EventKeep:     200,
		Policy: NotifyPolicy{
			RealtimeOn:     true,
			MinLevel:       "warn",
			QuietStart:     "23:00",
			QuietEnd:       "07:00",
			RatePerHour:    20,
			DailyHour:      9,
			DailySkipEmpty: true,
			DailyOn:        true,
		},
		Ai: AiSettings{
			Preset:     "deepseek",
			BaseURL:    "https://api.deepseek.com/v1",
			Model:      "deepseek-chat",
			Mask:       true,
			DailyLimit: 50,
		},
	}
}

// normalizeSettings 兜底非法值，老配置读进来后补齐新字段
func normalizeSettings(s *Settings) {
	if s.RefreshSec < 2 {
		s.RefreshSec = 5
	}
	if s.ScreenOpen != "embed" && s.ScreenOpen != "window" {
		s.ScreenOpen = "window"
	}
	if s.EventKeep < 50 {
		s.EventKeep = 200
	}
	if s.EventKeep > 5000 {
		s.EventKeep = 5000
	}
	p := &s.Policy
	if p.MinLevel != "info" && p.MinLevel != "warn" && p.MinLevel != "danger" {
		p.MinLevel = "warn"
	}
	if p.QuietStart == "" {
		p.QuietStart = "23:00"
	}
	if p.QuietEnd == "" {
		p.QuietEnd = "07:00"
	}
	if p.RatePerHour <= 0 {
		p.RatePerHour = 20
	}
	if p.DailyHour < 0 || p.DailyHour > 23 {
		p.DailyHour = 9
	}
	if s.Ai.Preset == "" {
		s.Ai.Preset = "deepseek"
	}
	if s.Ai.BaseURL == "" {
		s.Ai.BaseURL = "https://api.deepseek.com/v1"
	}
	if s.Ai.Model == "" {
		s.Ai.Model = "deepseek-chat"
	}
	if s.Ai.DailyLimit <= 0 {
		s.Ai.DailyLimit = 50
	}
	// 旧字段迁移
	if s.ScreenPass == "" && s.BigscreenPass != "" {
		s.ScreenPass = s.BigscreenPass
	}
	s.BigscreenPass = ""
	if s.NavHidden == nil {
		s.NavHidden = []string{}
	}
}

var (
	settingsMu sync.RWMutex
	settings   = defaultSettings()
)

func loadSettings() {
	b, err := os.ReadFile(dataPath("settings.json"))
	settingsMu.Lock()
	defer settingsMu.Unlock()
	settings = defaultSettings()
	if err == nil {
		_ = json.Unmarshal(b, &settings)
	}
	normalizeSettings(&settings)
}

func getSettings() Settings {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	return settings
}

func saveSettings() {
	b, _ := json.MarshalIndent(settings, "", "  ")
	_ = os.WriteFile(dataPath("settings.json"), b, 0o644)
}

func apiSettings(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"settings": getSettings(),
		"version":  version,
		"build":    buildNum,
		"data_dir": dataDir,
	})
}

func apiSettingsSave(w http.ResponseWriter, r *http.Request) {
	var patch map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		fail(w, err)
		return
	}
	settingsMu.Lock()
	applySettingsPatch(&settings, patch)
	normalizeSettings(&settings)
	settingsMu.Unlock()
	saveSettings()
	ok(w, getSettings())
}

// ---------------- 通知 ----------------

type NotifyEvent struct {
	ID        string `json:"id"`
	Level     string `json:"level"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Page      string `json:"page"`
	Time      int64  `json:"time"`
	Read      bool   `json:"read"`
	Processed bool   `json:"processed"`
	Key       string `json:"key"`
	Count     int    `json:"count"`    // 同类事件合并次数（重复发生时累加，列表显示 ×N）
	Category  string `json:"category"` // 分类：温度 / 存储 / 内存 / 容器 / 安全防护 / 系统清理 / 其他
}

// 通知分类：按事件的 key 前缀归档，用于「可通知分类」与按类清理
func notifyCategory(key string) string {
	switch {
	case key == "temp":
		return "温度"
	case strings.HasPrefix(key, "disk:"):
		return "存储空间"
	case key == "mem":
		return "内存"
	case strings.HasPrefix(key, "ctr:"):
		return "容器"
	case strings.HasPrefix(key, "scan:") || strings.HasPrefix(key, "rt:") || key == "rt-on":
		return "安全防护"
	case key == "clean":
		return "系统清理"
	}
	return "其他"
}

var notifyCategories = []string{"温度", "存储空间", "内存", "容器", "安全防护", "系统清理", "其他"}

var (
	notifyMu     sync.Mutex
	notifyEvents []NotifyEvent
)

func loadNotify() {
	b, err := os.ReadFile(dataPath("notify.json"))
	if err != nil {
		return
	}
	notifyMu.Lock()
	defer notifyMu.Unlock()
	_ = json.Unmarshal(b, &notifyEvents)
	// 老数据没有 count / category：补成 1 次与按 key 推导的分类，列表才不会出现「×0」和空分类
	for i := range notifyEvents {
		if notifyEvents[i].Count < 1 {
			notifyEvents[i].Count = 1
		}
		if notifyEvents[i].Category == "" {
			notifyEvents[i].Category = notifyCategory(notifyEvents[i].Key)
		}
	}
}

func saveNotify() {
	b, _ := json.MarshalIndent(notifyEvents, "", "  ")
	_ = os.WriteFile(dataPath("notify.json"), b, 0o644)
}

func addNotify(level, title, body, page, key string) {
	notifyMu.Lock()
	now := time.Now().Unix()
	merged := false
	for i := range notifyEvents {
		if notifyEvents[i].Key == key && now-notifyEvents[i].Time < 6*3600 {
			// 同类事件又发生了一次：合并成一条，次数 +1、时间刷新，并重新变成「未处理」等人看
			notifyEvents[i].Count++
			notifyEvents[i].Time = now
			notifyEvents[i].Body = body
			notifyEvents[i].Level = level
			notifyEvents[i].Read = false
			notifyEvents[i].Processed = false
			merged = true
			break
		}
	}
	if !merged {
		notifyEvents = append([]NotifyEvent{{
			ID: randID(), Level: level, Title: title, Body: body, Page: page, Time: now, Key: key,
			Count: 1, Category: notifyCategory(key),
		}}, notifyEvents...)
	}
	// 事件保留条数：设置页可调（默认 200，最长 5000）
	keep := getSettings().EventKeep
	if keep < 50 {
		keep = 200
	}
	if len(notifyEvents) > keep {
		notifyEvents = notifyEvents[:keep]
	}
	saveNotify()
	notifyMu.Unlock()
	// 新事件才推外部渠道；合并的重复事件不再推，避免刷屏
	if !merged {
		notifyDispatch(level, title, body, key)
	}
}

func randID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func unreadCount() int {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	n := 0
	for _, e := range notifyEvents {
		if !e.Read {
			n++
		}
	}
	return n
}

func apiNotify(w http.ResponseWriter, r *http.Request) {
	notifyMu.Lock()
	list := make([]NotifyEvent, len(notifyEvents))
	copy(list, notifyEvents)
	notifyMu.Unlock()
	sort.SliceStable(list, func(i, j int) bool { return list[i].Time > list[j].Time })

	counts := map[string]int{"all": len(list), "unread": 0, "danger": 0, "warning": 0, "info": 0, "processed": 0, "todo": 0}
	seen := map[string]bool{}
	for _, e := range list {
		if !e.Read {
			counts["unread"]++
		}
		if e.Processed {
			counts["processed"]++
		}
		switch e.Level {
		case "danger":
			counts["danger"]++
		case "warn":
			counts["warning"]++
		default:
			counts["info"]++
		}
		if !e.Processed && (e.Level == "danger" || e.Level == "warn") {
			counts["todo"]++
		}
		if e.Category != "" {
			seen[e.Category] = true
		}
	}
	st := getSettings()
	chs := []map[string]any{{"name": "应用内通知中心", "on": true, "note": "只记录在本机，不推送到外部"}}
	for _, c := range chLoad() {
		note := chTypeName(c.Type)
		if !c.Enabled {
			note += " · 已停用"
		}
		chs = append(chs, map[string]any{"name": c.Name, "on": c.Enabled, "note": note})
	}
	ok(w, map[string]any{
		"events":          list,
		"unread":          counts["unread"],
		"counts":          counts,
		"categories":      notifyCategories,
		"seen_categories": len(seen),
		"policy": map[string]any{
			"realtime_on":   st.Policy.RealtimeOn,
			"temp_warn":     st.TempWarn,
			"disk_warn":     st.DiskWarn,
			"mem_warn":      st.MemWarn,
			"quiet_on":      st.Policy.QuietOn,
			"quiet_start":   st.Policy.QuietStart,
			"quiet_end":     st.Policy.QuietEnd,
			"quiet_break":   false,
			"min_level":     st.Policy.MinLevel,
			"rate_per_hour": st.Policy.RatePerHour,
			"daily_hour":    st.Policy.DailyHour,
			"daily_on":      st.Policy.DailyOn,
		},
		"channels": chs,
	})
}

// 标记已处理：?id=xxx 处理单条，?all=1 处理所有未处理的严重 / 警告
func apiNotifyProcess(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	notifyMu.Lock()
	if q.Get("all") == "1" {
		for i := range notifyEvents {
			if !notifyEvents[i].Processed && (notifyEvents[i].Level == "danger" || notifyEvents[i].Level == "warn") {
				notifyEvents[i].Processed = true
				notifyEvents[i].Read = true
			}
		}
	} else {
		id := q.Get("id")
		for i := range notifyEvents {
			if notifyEvents[i].ID == id {
				notifyEvents[i].Processed = true
				notifyEvents[i].Read = true
			}
		}
	}
	saveNotify()
	notifyMu.Unlock()
	ok(w, map[string]any{"unread": unreadCount()})
}

// 清理通知记录：?all=1 清空；否则按 lv=damage,warn,ok（级别）+ read/unread 组合删
func apiNotifyClear(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("all") == "1" {
		notifyMu.Lock()
		notifyEvents = nil
		saveNotify()
		notifyMu.Unlock()
		ok(w, map[string]any{"removed": 0})
		return
	}
	lv := map[string]bool{}
	for _, x := range strings.Split(q.Get("lv"), ",") {
		if x = strings.TrimSpace(x); x != "" {
			lv[x] = true
		}
	}
	onlyRead := q.Get("read") == "1"
	onlyUnread := q.Get("unread") == "1"

	notifyMu.Lock()
	keep := make([]NotifyEvent, 0, len(notifyEvents))
	removed := 0
	for _, e := range notifyEvents {
		// 勾选了什么就清什么，多个条件是并集（勾「严重」+「未读」= 清所有严重 + 所有未读）
		hit := lv[e.Level] || (onlyRead && e.Read) || (onlyUnread && !e.Read)
		if hit {
			removed++
			continue
		}
		keep = append(keep, e)
	}
	notifyEvents = keep
	saveNotify()
	notifyMu.Unlock()
	ok(w, map[string]any{"removed": removed, "unread": unreadCount()})
}

func apiNotifyRead(w http.ResponseWriter, r *http.Request) {
	notifyMu.Lock()
	if r.URL.Query().Get("all") == "1" {
		for i := range notifyEvents {
			notifyEvents[i].Read = true
		}
	} else {
		id := r.URL.Query().Get("id")
		for i := range notifyEvents {
			if notifyEvents[i].ID == id {
				notifyEvents[i].Read = true
			}
		}
	}
	saveNotify()
	notifyMu.Unlock()
	ok(w, map[string]any{"unread": unreadCount()})
}

// watcher 定期检查阈值，把异常写进通知中心
func startWatcher() {
	go func() {
		time.Sleep(8 * time.Second)
		for {
			st := getSettings()
			if st.NotifyOn {
				if t := maxTemp(); t >= st.TempWarn {
					addNotify("warn", "CPU 温度偏高", "当前温度 "+ftoa(t)+"℃，超过告警阈值 "+ftoa(st.TempWarn)+"℃。", "hardware", "temp")
				}
				for _, d := range diskUsages() {
					if d.Kind == "0-system" {
						continue
					}
					if d.Percent >= st.DiskWarn {
						addNotify("warn", "存储空间不足", d.Mount+" 已用 "+ftoa(d.Percent)+"%，建议清理。", "cleanup", "disk:"+d.Mount)
					}
				}
				if m := readMemInfo(); m.Percent >= st.MemWarn {
					addNotify("warn", "内存占用偏高", "已用 "+ftoa(m.Percent)+"%，共 "+fmtBytes(m.Total)+"。", "services", "mem")
				}
				if cs := dockerContainers(); len(cs) > 0 {
					for _, c := range cs {
						if c.State == "exited" || c.State == "dead" {
							addNotify("danger", "容器已退出", "容器 "+c.Name+" 处于 "+c.State+" 状态。", "docker", "ctr:"+c.Name)
						}
					}
				}
			}
			time.Sleep(2 * time.Minute)
		}
	}()
}

func ftoa(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}
