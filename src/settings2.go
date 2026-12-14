package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/smtp"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ================= 设置子结构 ================= */

// NotifyPolicy 何时推送 / 每日简报
type NotifyPolicy struct {
	RealtimeOn     bool   `json:"realtime_on"`
	MinLevel       string `json:"min_level_realtime"`
	QuietOn        bool   `json:"quiet_on"`
	QuietStart     string `json:"quiet_start"`
	QuietEnd       string `json:"quiet_end"`
	RatePerHour    int    `json:"rate_per_hour"`
	DailyOn        bool   `json:"daily_on"`
	DailyHour      int    `json:"daily_hour"`
	DailySkipEmpty bool   `json:"daily_skip_empty"`
}

// AiSettings AI 助手（Key 单独存 ai_key，不在这里）
type AiSettings struct {
	Enabled    bool   `json:"enabled"`
	Preset     string `json:"preset"`
	BaseURL    string `json:"base_url"`
	Model      string `json:"model"`
	UseProxy   bool   `json:"use_proxy"`
	Mask       bool   `json:"mask"`
	DailyLimit int    `json:"daily_limit"`
}

// ProxySettings 联网代理
type ProxySettings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

/* ================= 设置：合并保存 ================= */

// applySettingsPatch 把前端传来的部分字段合并进现有设置（没传的保持原值）
func applySettingsPatch(s *Settings, patch map[string]json.RawMessage) {
	dec := func(key string, dst any) {
		if raw, ok := patch[key]; ok {
			_ = json.Unmarshal(raw, dst)
		}
	}
	dec("nav_hidden", &s.NavHidden)
	dec("refresh_sec", &s.RefreshSec)
	dec("notify_on", &s.NotifyOn)
	dec("temp_warn", &s.TempWarn)
	dec("disk_warn", &s.DiskWarn)
	dec("mem_warn", &s.MemWarn)
	dec("compact", &s.Compact)
	dec("show_ai_button", &s.ShowAiButton)
	dec("screen_enabled", &s.ScreenEnabled)
	dec("screen_open", &s.ScreenOpen)
	dec("screen_pass", &s.ScreenPass)
	dec("event_keep_count", &s.EventKeep)
	dec("auto_quarantine", &s.AutoQuarantine)
	dec("notify_policy", &s.Policy)
	dec("ai", &s.Ai)
	dec("proxy", &s.Proxy)
	dec("lan_access", &s.LanAccess)
}

// apiSettings2 设置页整包：设置 + 渠道目录 + AI 预设（Key 只给尾号）
func apiSettings2(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"settings":      getSettings(),
		"version":       version,
		"build":         buildNum,
		"data_dir":      dataDir,
		"channels":      chList(),
		"channel_types": chCatalog(),
		"cats":          notifyCatDefs,
		"ai_presets":    aiPresets(),
		"ai_key":        aiKeyInfo(),
		"ai_today":      aiTodayUsed(),
		"lan":           lanInfo(),
	})
}

/* ================= 通知：分类 ================= */

// 事件类别（稳定 key）：矩阵的「行」
var notifyCatDefs = []map[string]string{
	{"key": "temp", "name": "温度", "desc": "CPU / 硬盘温度超过阈值"},
	{"key": "disk", "name": "存储空间", "desc": "卷用量超阈值、回收站与空间异常"},
	{"key": "mem", "name": "内存", "desc": "内存占用长期偏高"},
	{"key": "ctr", "name": "容器", "desc": "容器退出、反复重启"},
	{"key": "sec", "name": "安全防护", "desc": "扫描命中、实时防护拦截"},
	{"key": "clean", "name": "系统清理", "desc": "自动清理结果与失败"},
	{"key": "other", "name": "其他", "desc": "上面几类以外的事件"},
}

// catKeyFromEvent 由 addNotify 的 key 推类别
func catKeyFromEvent(key string) string {
	switch {
	case key == "temp":
		return "temp"
	case strings.HasPrefix(key, "disk:"):
		return "disk"
	case key == "mem":
		return "mem"
	case strings.HasPrefix(key, "ctr:"):
		return "ctr"
	case strings.HasPrefix(key, "scan:") || strings.HasPrefix(key, "rt:") || key == "rt-on":
		return "sec"
	case key == "clean":
		return "clean"
	}
	return "other"
}

/* ================= 通知：渠道 ================= */

type NotifyChannel struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Enabled    bool              `json:"enabled"`
	Muted      []string          `json:"muted"`
	Daily      bool              `json:"daily"`
	Config     map[string]string `json:"config"`
	LastTestAt int64             `json:"last_test_at"`
	LastTestOK bool              `json:"last_test_ok"`
	LastError  string            `json:"last_error"`
	FailCount  int               `json:"fail_count"`
}

var (
	chMu    sync.Mutex
	chCache []NotifyChannel
	chReady bool
)

func chFile() string { return dataPath("notify_channels.json") }

func chLoad() []NotifyChannel {
	chMu.Lock()
	defer chMu.Unlock()
	if chReady {
		out := make([]NotifyChannel, len(chCache))
		copy(out, chCache)
		return out
	}
	b, err := os.ReadFile(chFile())
	if err == nil {
		_ = json.Unmarshal(b, &chCache)
	}
	for i := range chCache {
		if chCache[i].Config == nil {
			chCache[i].Config = map[string]string{}
		}
		if chCache[i].Muted == nil {
			chCache[i].Muted = []string{}
		}
	}
	chReady = true
	out := make([]NotifyChannel, len(chCache))
	copy(out, chCache)
	return out
}

func chSaveLocked() {
	b, _ := json.MarshalIndent(chCache, "", "  ")
	_ = os.WriteFile(chFile(), b, 0o600)
}

func chList() []NotifyChannel { return chLoad() }

// apiChList 渠道列表 + 类型目录 + 事件类别（前端矩阵用）
func apiChList(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"channels": chList(),
		"types":    chCatalog(),
		"cats":     notifyCatDefs,
	})
}

func chFind(id string) (NotifyChannel, bool) {
	for _, c := range chLoad() {
		if c.ID == id {
			return c, true
		}
	}
	return NotifyChannel{}, false
}

// chCatalog 渠道类型目录：前端按 fields 生成编辑表单，加类型只改这里
func chCatalog() []map[string]any {
	return []map[string]any{
		{"id": "mail", "name": "邮件", "desc": "用你自己的 SMTP 发到邮箱", "fields": []map[string]any{
			{"key": "host", "label": "SMTP 主机", "ph": "smtp.qq.com"},
			{"key": "port", "label": "端口", "ph": "465"},
			{"key": "user", "label": "用户名", "ph": "you@qq.com"},
			{"key": "pass", "label": "密码 / 授权码", "type": "password"},
			{"key": "from", "label": "发件人", "ph": "留空 = 用用户名"},
			{"key": "to", "label": "收件人", "ph": "多个用逗号分隔"},
		}},
		{"id": "webhook", "name": "Webhook", "desc": "钉钉 / 飞书 / 企业微信 / 自定义 JSON", "fields": []map[string]any{
			{"key": "kind", "label": "类型", "type": "select", "options": []map[string]string{
				{"v": "dingtalk", "t": "钉钉机器人"}, {"v": "feishu", "t": "飞书机器人"},
				{"v": "wecom", "t": "企业微信群机器人"}, {"v": "custom", "t": "自定义（POST JSON）"},
			}},
			{"key": "url", "label": "地址", "ph": "https://oapi.dingtalk.com/robot/send?access_token=..."},
		}},
		{"id": "serverchan", "name": "Server酱", "desc": "推送到微信（sctapi.ftqq.com）", "fields": []map[string]any{
			{"key": "key", "label": "SendKey", "ph": "SCT..."},
		}},
		{"id": "pushplus", "name": "PushPlus", "desc": "推送到微信（pushplus.plus）", "fields": []map[string]any{
			{"key": "token", "label": "Token", "ph": "32 位 token"},
		}},
	}
}

func chTypeName(t string) string {
	switch t {
	case "mail":
		return "邮件"
	case "webhook":
		return "Webhook"
	case "serverchan":
		return "Server酱"
	case "pushplus":
		return "PushPlus"
	}
	return t
}

func apiChSave(w http.ResponseWriter, r *http.Request) {
	var c NotifyChannel
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		fail(w, err)
		return
	}
	if strings.TrimSpace(c.Name) == "" {
		c.Name = chTypeName(c.Type)
	}
	if c.Type == "" {
		fail(w, errString("缺少渠道类型"))
		return
	}
	if c.Config == nil {
		c.Config = map[string]string{}
	}
	chMu.Lock()
	if c.ID == "" {
		c.ID = "ch" + strconv.FormatInt(time.Now().UnixNano()/1e6, 36)
		chCache = append(chCache, c)
	} else {
		found := false
		for i := range chCache {
			if chCache[i].ID == c.ID {
				// 测试状态与失败计数沿用老记录，别被编辑清掉
				c.LastTestAt, c.LastTestOK, c.LastError, c.FailCount = chCache[i].LastTestAt, chCache[i].LastTestOK, chCache[i].LastError, chCache[i].FailCount
				chCache[i] = c
				found = true
				break
			}
		}
		if !found {
			chCache = append(chCache, c)
		}
	}
	chSaveLocked()
	chMu.Unlock()
	ok(w, c)
}

func apiChDelete(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	chMu.Lock()
	out := chCache[:0]
	for _, c := range chCache {
		if c.ID != body.ID {
			out = append(out, c)
		}
	}
	chCache = out
	chSaveLocked()
	chMu.Unlock()
	ok(w, map[string]any{"deleted": body.ID})
}

func apiChToggle(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Enabled bool   `json:"enabled"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	chMu.Lock()
	for i := range chCache {
		if chCache[i].ID == body.ID {
			chCache[i].Enabled = body.Enabled
		}
	}
	chSaveLocked()
	chMu.Unlock()
	ok(w, map[string]any{"id": body.ID, "enabled": body.Enabled})
}

// apiChTest 发一条测试消息；传完整对象时按编辑中的配置测（不保存）
func apiChTest(w http.ResponseWriter, r *http.Request) {
	var c NotifyChannel
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		fail(w, err)
		return
	}
	if c.ID != "" && c.Type == "" {
		if old, okc := chFind(c.ID); okc {
			c = old
		}
	}
	if c.Type == "" {
		fail(w, errString("缺少渠道类型"))
		return
	}
	start := time.Now()
	err := chSend(c, "XPanel · 测试消息", "这是一条测试通知。收到说明渠道配置可用。\n\n"+time.Now().Format("2006-01-02 15:04:05"))
	ms := time.Since(start).Milliseconds()
	chMu.Lock()
	for i := range chCache {
		if chCache[i].ID == c.ID && c.ID != "" {
			chCache[i].LastTestAt = time.Now().Unix()
			chCache[i].LastTestOK = err == nil
			chCache[i].LastError = ""
			if err != nil {
				chCache[i].LastError = err.Error()
				chCache[i].FailCount++
			} else {
				chCache[i].FailCount = 0
			}
		}
	}
	chSaveLocked()
	chMu.Unlock()
	if err != nil {
		ok(w, map[string]any{"ok": false, "error": err.Error(), "latency": ms})
		return
	}
	ok(w, map[string]any{"ok": true, "latency": ms})
}

/* ================= 通知：发送 ================= */

func httpClientFor(useProxy bool) *http.Client {
	tr := &http.Transport{Proxy: http.ProxyFromEnvironment}
	st := getSettings()
	if useProxy && st.Proxy.Enabled && st.Proxy.URL != "" {
		if u, err := url.Parse(st.Proxy.URL); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: 15 * time.Second, Transport: tr}
}

func postJSON(c *http.Client, u string, v any) (int, string, error) {
	b, _ := json.Marshal(v)
	req, err := http.NewRequest("POST", u, bytes.NewReader(b))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 400 {
		return resp.StatusCode, string(body), fmt.Errorf("HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return resp.StatusCode, string(body), nil
}

func chSend(c NotifyChannel, subject, body string) error {
	switch c.Type {
	case "mail":
		return sendMail(c.Config, subject, body)
	case "webhook":
		kind := c.Config["kind"]
		u := strings.TrimSpace(c.Config["url"])
		if u == "" {
			return errString("缺少 Webhook 地址")
		}
		cl := httpClientFor(false)
		var payload any
		switch kind {
		case "dingtalk":
			payload = map[string]any{"msgtype": "markdown", "markdown": map[string]string{"title": subject, "text": "### " + subject + "\n\n" + body}}
		case "feishu":
			payload = map[string]any{"msg_type": "text", "content": map[string]string{"text": subject + "\n" + body}}
		case "wecom":
			payload = map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": "### " + subject + "\n" + body}}
		default:
			payload = map[string]any{"title": subject, "body": body, "level": c.Type, "time": time.Now().Format(time.RFC3339)}
		}
		_, _, err := postJSON(cl, u, payload)
		return err
	case "serverchan":
		key := strings.TrimSpace(c.Config["key"])
		if key == "" {
			return errString("缺少 SendKey")
		}
		form := url.Values{}
		form.Set("title", subject)
		form.Set("desp", body)
		cl := httpClientFor(false)
		resp, err := cl.PostForm("https://sctapi.ftqq.com/"+key+".send", form)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		var out struct {
			Code int    `json:"code"`
			Msg  string `json:"message"`
		}
		_ = json.Unmarshal(raw, &out)
		if resp.StatusCode >= 400 || (out.Code != 0 && out.Code != 200) {
			return fmt.Errorf("Server酱返回：%s", strings.TrimSpace(string(raw)))
		}
		return nil
	case "pushplus":
		tk := strings.TrimSpace(c.Config["token"])
		if tk == "" {
			return errString("缺少 Token")
		}
		_, _, err := postJSON(httpClientFor(false), "https://www.pushplus.plus/send", map[string]any{
			"token": tk, "title": subject, "content": strings.ReplaceAll(body, "\n", "<br>"), "template": "html",
		})
		return err
	}
	return errString("未知的渠道类型：" + c.Type)
}

func sendMail(cfg map[string]string, subject, body string) error {
	host := strings.TrimSpace(cfg["host"])
	if host == "" {
		return errString("缺少 SMTP 主机")
	}
	port := strings.TrimSpace(cfg["port"])
	if port == "" {
		port = "465"
	}
	user := strings.TrimSpace(cfg["user"])
	pass := cfg["pass"]
	from := strings.TrimSpace(cfg["from"])
	if from == "" {
		from = user
	}
	to := splitList(cfg["to"])
	if len(to) == 0 {
		return errString("缺少收件人")
	}
	header := "From: " + from + "\r\nTo: " + strings.Join(to, ",") + "\r\n" +
		"Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(subject)) + "?=\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n"
	msg := []byte(header + body)

	addr := net.JoinHostPort(host, port)
	if port == "465" {
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 10 * time.Second}, "tcp", addr, &tls.Config{ServerName: host})
		if err != nil {
			return err
		}
		cl, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return err
		}
		defer cl.Close()
		if user != "" {
			if err := cl.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
				return err
			}
		}
		if err := cl.Mail(from); err != nil {
			return err
		}
		for _, rc := range to {
			if err := cl.Rcpt(rc); err != nil {
				return err
			}
		}
		wr, err := cl.Data()
		if err != nil {
			return err
		}
		if _, err := wr.Write(msg); err != nil {
			return err
		}
		if err := wr.Close(); err != nil {
			return err
		}
		return cl.Quit()
	}
	// 25 / 587：STARTTLS（服务器支持时自动升级）
	var auth smtp.Auth
	if user != "" {
		auth = smtp.PlainAuth("", user, pass, host)
	}
	return smtp.SendMail(addr, auth, from, to, msg)
}

func splitList(s string) []string {
	out := []string{}
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == ' ' }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

/* ================= 通知：策略与派发 ================= */

var (
	nfRateMu sync.Mutex
	rateHits []int64
	lastDay  string
)

func levelRank(lv string) int {
	switch lv {
	case "danger":
		return 3
	case "warn", "warning":
		return 2
	case "info":
		return 1
	}
	return 0
}

func hmParse(s string) (int, bool) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, false
	}
	h, e1 := strconv.Atoi(parts[0])
	m, e2 := strconv.Atoi(parts[1])
	if e1 != nil || e2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
		return 0, false
	}
	return h*60 + m, true
}

func inQuiet(p NotifyPolicy, now time.Time) bool {
	if !p.QuietOn {
		return false
	}
	a, ok1 := hmParse(p.QuietStart)
	b, ok2 := hmParse(p.QuietEnd)
	if !ok1 || !ok2 {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if a == b {
		return false
	}
	if a < b {
		return cur >= a && cur < b
	}
	return cur >= a || cur < b
}

func rateAllow(limit int) bool {
	now := time.Now().Unix()
	nfRateMu.Lock()
	defer nfRateMu.Unlock()
	keep := rateHits[:0]
	for _, t := range rateHits {
		if now-t < 3600 {
			keep = append(keep, t)
		}
	}
	rateHits = keep
	if limit > 0 && len(rateHits) >= limit {
		return false
	}
	rateHits = append(rateHits, now)
	return true
}

// notifyDispatch 事件落库后按策略推外部渠道（异步，失败只记在渠道上）
func notifyDispatch(level, title, body, key string) {
	st := getSettings()
	if !st.NotifyOn || !st.Policy.RealtimeOn {
		return
	}
	if levelRank(level) < levelRank(st.Policy.MinLevel) {
		return
	}
	if inQuiet(st.Policy, time.Now()) {
		return
	}
	if !rateAllow(st.Policy.RatePerHour) {
		return
	}
	cat := catKeyFromEvent(key)
	list := chLoad()
	go func() {
		for _, c := range list {
			if !c.Enabled || chMuted(c, cat) {
				continue
			}
			err := chSend(c, title, body)
			chMu.Lock()
			for i := range chCache {
				if chCache[i].ID == c.ID {
					if err != nil {
						chCache[i].FailCount++
						chCache[i].LastError = err.Error()
					} else {
						chCache[i].FailCount = 0
						chCache[i].LastError = ""
					}
				}
			}
			chSaveLocked()
			chMu.Unlock()
		}
	}()
}

func chMuted(c NotifyChannel, cat string) bool {
	for _, m := range c.Muted {
		if m == cat {
			return true
		}
	}
	return false
}

/* ================= 每日简报 ================= */

func startNotifyCron() {
	go func() {
		time.Sleep(20 * time.Second)
		for {
			st := getSettings()
			now := time.Now()
			day := now.Format("2006-01-02")
			if st.Policy.DailyOn && now.Hour() == st.Policy.DailyHour && now.Minute() < 2 {
				nfRateMu.Lock()
				done := lastDay == day
				nfRateMu.Unlock()
				if !done {
					sendDailyBrief(st)
					nfRateMu.Lock()
					lastDay = day
					nfRateMu.Unlock()
				}
			}
			time.Sleep(30 * time.Second)
		}
	}()
}

func sendDailyBrief(st Settings) map[string]any {
	since := time.Now().Add(-24 * time.Hour).Unix()
	notifyMu.Lock()
	var list []NotifyEvent
	for _, e := range notifyEvents {
		if e.Time >= since {
			list = append(list, e)
		}
	}
	notifyMu.Unlock()

	if len(list) == 0 && st.Policy.DailySkipEmpty {
		return map[string]any{"sent": 0, "skipped": true, "reason": "过去 24 小时没有事件，按设置不发简报"}
	}
	counts := map[string]int{"danger": 0, "warn": 0, "info": 0}
	for _, e := range list {
		switch e.Level {
		case "danger":
			counts["danger"]++
		case "warn":
			counts["warn"]++
		default:
			counts["info"]++
		}
	}
	var sb strings.Builder
	sb.WriteString("**" + time.Now().Format("01-02") + " 面板简报**\n\n")
	sb.WriteString(fmt.Sprintf("过去 24 小时共 %d 条：严重 %d · 警告 %d · 提示 %d\n\n", len(list), counts["danger"], counts["warn"], counts["info"]))
	n := 0
	for _, e := range list {
		if e.Level == "info" && n >= 3 {
			continue
		}
		if n >= 8 {
			sb.WriteString("\n……还有更多，去面板看完整记录。\n")
			break
		}
		sb.WriteString("- **" + e.Title + "**：" + e.Body + "\n")
		n++
	}
	if n == 0 {
		sb.WriteString("没有需要处理的事。\n")
	}
	subject := "XPanel · " + time.Now().Format("01-02") + " 每日简报"
	sent, failed := 0, 0
	for _, c := range chLoad() {
		if !c.Enabled || !c.Daily {
			continue
		}
		if err := chSend(c, subject, sb.String()); err != nil {
			failed++
		} else {
			sent++
		}
	}
	return map[string]any{"sent": sent, "failed": failed, "events": len(list)}
}

// apiNotifyBrief 立即发一次简报（设置页的「现在发一次」）
func apiNotifyBrief(w http.ResponseWriter, r *http.Request) {
	res := sendDailyBrief(getSettings())
	ok(w, res)
}

/* ================= AI 助手 ================= */

type aiPreset struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url"`
	Model   string   `json:"model"`
	Models  []string `json:"models"`
	KeyURL  string   `json:"key_url"`
	Note    string   `json:"note"`
	NoKey   bool     `json:"no_key"`
}

func aiPresets() []aiPreset {
	return []aiPreset{
		{ID: "deepseek", Name: "DeepSeek", BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-chat",
			Models: []string{"deepseek-chat", "deepseek-reasoner"}, KeyURL: "https://platform.deepseek.com/api_keys", Note: "便宜、中文好，日常解读够用"},
		{ID: "openai", Name: "OpenAI", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o-mini",
			Models: []string{"gpt-4o-mini", "gpt-4o"}, KeyURL: "https://platform.openai.com/api-keys", Note: "需要能直连或配代理"},
		{ID: "moonshot", Name: "月之暗面 Kimi", BaseURL: "https://api.moonshot.cn/v1", Model: "moonshot-v1-8k",
			Models: []string{"moonshot-v1-8k", "moonshot-v1-32k"}, KeyURL: "https://platform.moonshot.cn/console/api-keys", Note: "长上下文，看大段日志合适"},
		{ID: "zhipu", Name: "智谱 GLM", BaseURL: "https://open.bigmodel.cn/api/paas/v4", Model: "glm-4-flash",
			Models: []string{"glm-4-flash", "glm-4-air"}, KeyURL: "https://bigmodel.cn/usercenter/apikeys", Note: "glm-4-flash 有免费额度"},
		{ID: "custom", Name: "自定义（OpenAI 兼容）", BaseURL: "", Model: "",
			Note: "任何 OpenAI 兼容网关都行，地址一般以 /v1 结尾"},
	}
}

func aiKeyPath() string { return dataPath("ai_key") }

func aiKey() string {
	b, err := os.ReadFile(aiKeyPath())
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func aiKeyInfo() map[string]any {
	k := aiKey()
	if k == "" {
		return map[string]any{"has_key": false, "tail": ""}
	}
	tail := k
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	return map[string]any{"has_key": true, "tail": tail}
}

var (
	aiMu     sync.Mutex
	aiUsed   int
	aiUsedOn string
)

func aiTodayUsed() int {
	aiMu.Lock()
	defer aiMu.Unlock()
	if aiUsedOn != time.Now().Format("2006-01-02") {
		return 0
	}
	return aiUsed
}

func aiCountUse() int {
	aiMu.Lock()
	defer aiMu.Unlock()
	day := time.Now().Format("2006-01-02")
	if aiUsedOn != day {
		aiUsedOn = day
		aiUsed = 0
	}
	aiUsed++
	return aiUsed
}

func apiAiGet(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"presets": aiPresets(),
		"cfg":     getSettings().Ai,
		"key":     aiKeyInfo(),
		"today":   aiTodayUsed(),
	})
}

// apiAiSave 保存 AI 配置；key 留空 = 不改，clear_key=1 清除
func apiAiSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Preset     string `json:"preset"`
		BaseURL    string `json:"base_url"`
		Model      string `json:"model"`
		Enabled    bool   `json:"enabled"`
		UseProxy   bool   `json:"use_proxy"`
		Mask       bool   `json:"mask"`
		DailyLimit int    `json:"daily_limit"`
		Key        string `json:"key"`
		ClearKey   bool   `json:"clear_key"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	if body.ClearKey {
		_ = os.Remove(aiKeyPath())
	} else if strings.TrimSpace(body.Key) != "" {
		_ = os.WriteFile(aiKeyPath(), []byte(strings.TrimSpace(body.Key)), 0o600)
	}
	settingsMu.Lock()
	settings.Ai.Preset = body.Preset
	if body.BaseURL != "" {
		settings.Ai.BaseURL = strings.TrimRight(strings.TrimSpace(body.BaseURL), "/")
	}
	settings.Ai.Model = strings.TrimSpace(body.Model)
	settings.Ai.Enabled = body.Enabled
	settings.Ai.UseProxy = body.UseProxy
	settings.Ai.Mask = body.Mask
	settings.Ai.DailyLimit = body.DailyLimit
	cfg := settings.Ai
	settingsMu.Unlock()
	normalizeSettings(&settings)
	saveSettings()
	ok(w, map[string]any{"cfg": cfg, "key": aiKeyInfo(), "today": aiTodayUsed()})
}

func aiBase() string {
	st := getSettings()
	base := strings.TrimRight(st.Ai.BaseURL, "/")
	return base
}

func aiRequest(method, path string, payload any) ([]byte, error) {
	st := getSettings()
	base := aiBase()
	if base == "" {
		return nil, errString("还没填接口地址")
	}
	var rd io.Reader
	if payload != nil {
		b, _ := json.Marshal(payload)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, rd)
	if err != nil {
		return nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if k := aiKey(); k != "" {
		req.Header.Set("Authorization", "Bearer "+k)
	}
	cl := httpClientFor(st.Ai.UseProxy)
	resp, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d：%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

func apiAiTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		BaseURL string `json:"base_url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	start := time.Now()
	models, err := aiFetchModels()
	ms := time.Since(start).Milliseconds()
	if err != nil {
		ok(w, map[string]any{"ok": false, "error": err.Error(), "latency": ms})
		return
	}
	ok(w, map[string]any{"ok": true, "latency": ms, "models": len(models)})
}

func aiFetchModels() ([]string, error) {
	raw, err := aiRequest("GET", "/models", nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, errString("返回不是 OpenAI 兼容格式")
	}
	list := make([]string, 0, len(out.Data))
	for _, d := range out.Data {
		if d.ID != "" {
			list = append(list, d.ID)
		}
	}
	if len(list) == 0 {
		return nil, errString("没读到模型列表，直接手填模型名试试")
	}
	return list, nil
}

func apiAiModels(w http.ResponseWriter, r *http.Request) {
	list, err := aiFetchModels()
	if err != nil {
		fail(w, err)
		return
	}
	ok(w, map[string]any{"models": list})
}

var (
	maskIPRe   = regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`)
	maskPathRe = regexp.MustCompile(`(/vol\d+/)[^\s，。；、）"]*`)
	maskKeyRe  = regexp.MustCompile(`(?i)((?:password|passwd|token|secret|key)\s*[=:]\s*)\S+`)
)

func aiMaskText(s string) string {
	s = maskIPRe.ReplaceAllString(s, "<IP>")
	s = maskPathRe.ReplaceAllString(s, "${1}<路径>")
	s = maskKeyRe.ReplaceAllString(s, "${1}<已隐去>")
	return s
}

// apiAiAsk 一次性问答：体检解读 / 首页「问 AI」都用它
func apiAiAsk(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
		Kind   string `json:"kind"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, err)
		return
	}
	st := getSettings()
	if !st.Ai.Enabled {
		fail(w, errString("AI 助手没启用，去「软件设置 → AI 助手」打开"))
		return
	}
	if aiKey() == "" && st.Ai.Preset != "custom" {
		fail(w, errString("还没填 API Key"))
		return
	}
	if st.Ai.DailyLimit > 0 && aiTodayUsed() >= st.Ai.DailyLimit {
		fail(w, errString(fmt.Sprintf("今天的 %d 次额度用完了，明天再来，或去设置里调高", st.Ai.DailyLimit)))
		return
	}
	prompt := strings.TrimSpace(body.Prompt)
	if prompt == "" {
		fail(w, errString("问题是空的"))
		return
	}
	if st.Ai.Mask {
		prompt = aiMaskText(prompt)
	}
	sys := "你是 XPanel 服务器面板的运维助手，面向普通用户。回答用简体中文，先给结论，再分点说明，最多 6 条，不要复述用户给的数据，不要编造不存在的功能。只做解读和建议，不执行任何操作。"
	if body.Kind == "checkup" {
		sys = "你是 XPanel 服务器面板的运维助手。下面是这台服务器的一键体检结果，请挑最该处理的三件事，按优先级说明为什么、怎么处理，用简体中文，每条不超过两行，不要罗列全部项目。"
	}
	payload := map[string]any{
		"model": st.Ai.Model,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": prompt},
		},
		"temperature": 0.3,
		"max_tokens":  900,
	}
	start := time.Now()
	raw, err := aiRequest("POST", "/chat/completions", payload)
	if err != nil {
		fail(w, err)
		return
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || len(out.Choices) == 0 {
		fail(w, errString("模型没有返回内容"))
		return
	}
	aiCountUse()
	ok(w, map[string]any{
		"answer":  strings.TrimSpace(out.Choices[0].Message.Content),
		"latency": time.Since(start).Milliseconds(),
		"today":   aiTodayUsed(),
	})
}

/* ================= 联网代理 ================= */

func apiProxyTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	u := strings.TrimSpace(body.URL)
	if u == "" {
		fail(w, errString("先填代理地址"))
		return
	}
	pu, err := url.Parse(u)
	if err != nil || pu.Host == "" {
		fail(w, errString("代理地址格式不对，形如 http://192.168.1.2:7890"))
		return
	}
	cl := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
	probe := func(target string) map[string]any {
		start := time.Now()
		resp, err := cl.Get(target)
		ms := time.Since(start).Milliseconds()
		if err != nil {
			return map[string]any{"ok": false, "ms": ms, "err": err.Error()}
		}
		_ = resp.Body.Close()
		return map[string]any{"ok": true, "ms": ms}
	}
	ok(w, map[string]any{
		"http":  probe("http://example.com/"),
		"https": probe("https://registry-1.docker.io/v2/"),
	})
}

/* ================= 监控大屏密码 ================= */

func screenToken(pass string) string {
	h := sha256.Sum256([]byte(pass + "|xpanel-screen"))
	return hex.EncodeToString(h[:8])
}

func apiScreenState(w http.ResponseWriter, r *http.Request) {
	st := getSettings()
	if st.ScreenPass == "" {
		ok(w, map[string]any{"need_pass": false, "enabled": st.ScreenEnabled})
		return
	}
	c, err := r.Cookie("xfn_screen")
	pass := err == nil && c.Value == screenToken(st.ScreenPass)
	ok(w, map[string]any{"need_pass": !pass, "enabled": st.ScreenEnabled})
}

func apiScreenAuth(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Pass string `json:"pass"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	st := getSettings()
	if st.ScreenPass == "" {
		ok(w, map[string]any{"ok": true})
		return
	}
	if body.Pass != st.ScreenPass {
		fail(w, errString("密码不对"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "xfn_screen", Value: screenToken(st.ScreenPass), Path: "/", MaxAge: 30 * 24 * 3600, HttpOnly: true})
	ok(w, map[string]any{"ok": true})
}

/* ================= 诊断包 / 配置迁移 ================= */

func maskSecretsInJSON(b []byte) []byte {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return b
	}
	var walk func(any) any
	walk = func(x any) any {
		switch t := x.(type) {
		case map[string]any:
			for k, val := range t {
				lk := strings.ToLower(k)
				if strings.Contains(lk, "pass") || strings.Contains(lk, "token") || strings.Contains(lk, "secret") || strings.Contains(lk, "key") {
					if s, okc := val.(string); okc && s != "" {
						t[k] = "***"
						continue
					}
				}
				t[k] = walk(val)
			}
			return t
		case []any:
			for i := range t {
				t[i] = walk(t[i])
			}
			return t
		}
		return x
	}
	walk(v)
	out, _ := json.MarshalIndent(v, "", "  ")
	return out
}

func apiDiagExport(w http.ResponseWriter, r *http.Request) {
	name := "xpanel-diag-" + time.Now().Format("20060102-1504") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+"\"")
	zw := zip.NewWriter(w)
	add := func(n string, b []byte) {
		f, err := zw.Create(n)
		if err != nil {
			return
		}
		_, _ = f.Write(b)
	}
	var sys bytes.Buffer
	sys.WriteString("XPanel " + version + " build " + buildNum + "\n")
	sys.WriteString("导出时间 " + time.Now().Format("2006-01-02 15:04:05") + "\n\n")
	sys.WriteString("$ uname -a\n" + cmdOut("uname", "-a") + "\n\n")
	sys.WriteString("$ uptime\n" + cmdOut("uptime") + "\n\n")
	sys.WriteString("$ df -h\n" + cmdOut("df", "-h") + "\n\n")
	sys.WriteString("$ docker ps -a\n" + cmdOut("docker", "ps", "-a", "--format", "{{.Names}}\t{{.Status}}\t{{.Image}}") + "\n")
	add("system.txt", sys.Bytes())
	if b, err := os.ReadFile(dataPath("settings.json")); err == nil {
		add("settings.json", maskSecretsInJSON(b))
	}
	if b, err := os.ReadFile(chFile()); err == nil {
		add("notify_channels.json", maskSecretsInJSON(b))
	}
	if b, err := os.ReadFile(dataPath("notify.json")); err == nil {
		if len(b) > 200000 {
			b = b[:200000]
		}
		add("notify.json", b)
	}
	logPath := filepath.Join(dataDir, "info.log")
	if b, err := os.ReadFile(logPath); err == nil {
		if len(b) > 300000 {
			b = b[len(b)-300000:]
		}
		add("info.log", b)
	}
	_ = zw.Close()
}

func cmdOut(name string, args ...string) string {
	out, err := runCmd(name, args...)
	if err != nil && out == "" {
		return "(失败：" + err.Error() + ")"
	}
	return out
}

func apiMigrateExport(w http.ResponseWriter, r *http.Request) {
	st := getSettings()
	doc := map[string]any{
		"app":      "xpanel",
		"version":  version,
		"exported": time.Now().Format("2006-01-02 15:04:05"),
		"settings": st,
		"channels": chLoad(),
	}
	b, _ := json.MarshalIndent(doc, "", "  ")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename=\"xpanel-config-"+time.Now().Format("20060102-1504")+".json\"")
	_, _ = w.Write(b)
}

func apiMigrateImport(w http.ResponseWriter, r *http.Request) {
	var doc struct {
		Settings *Settings       `json:"settings"`
		Channels []NotifyChannel `json:"channels"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&doc); err != nil {
		fail(w, errString("不是有效的配置文件"))
		return
	}
	if doc.Settings == nil && doc.Channels == nil {
		fail(w, errString("配置里没有可导入的内容"))
		return
	}
	if doc.Settings != nil {
		settingsMu.Lock()
		s := *doc.Settings
		settings = s
		normalizeSettings(&settings)
		settingsMu.Unlock()
		saveSettings()
	}
	if doc.Channels != nil {
		chMu.Lock()
		chCache = doc.Channels
		for i := range chCache {
			if chCache[i].ID == "" {
				chCache[i].ID = "ch" + strconv.FormatInt(time.Now().UnixNano()/1e6, 36) + strconv.Itoa(i)
			}
			if chCache[i].Config == nil {
				chCache[i].Config = map[string]string{}
			}
			if chCache[i].Muted == nil {
				chCache[i].Muted = []string{}
			}
		}
		chSaveLocked()
		chMu.Unlock()
	}
	ok(w, map[string]any{"ok": true})
}
