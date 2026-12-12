package main

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 系统日志：只挑需要留意的内核消息，同名归并计数，每条给一句人话解释。
// 数据来源：dmesg（有权限时最准）→ journalctl -k 兜底。

type KlogEntry struct {
	At       string `json:"at"`
	Level    string `json:"level"`
	Raw      string `json:"raw"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Category string `json:"category"`
	Device   string `json:"device"`
	Count    int    `json:"count"`
}

type klogRule struct {
	cat    string
	level  string
	title  string
	detail string
	words  []string
}

var klogRules = []klogRule{
	{"disk", "error", "硬盘读写错误", "内核报了这个盘的 I/O 错误，可能是数据线、供电或盘本身的问题。先换线换口试，反复出现就尽快备份数据。", []string{"i/o error", "ata", "sd ", "nvme", "blk_update_request", "medium error", "unrecovered read error"}},
	{"fs", "error", "文件系统错误", "文件系统在自检或写入时报错。多数情况能自己修复；如果同一个卷反复报，建议做一次 scrub 并检查硬盘健康。", []string{"ext4-fs error", "btrfs", "xfs", "ntfs", "fat-fs", "overlay"}},
	{"memory", "error", "内存异常", "内核检测到内存错误或 OOM（内存不够用杀了进程）。偶发一次可忽略，频繁出现要查内存条或降低并发。", []string{"out of memory", "oom-kill", "edac", "mce:", "hardware error"}},
	{"network", "warn", "网络链路异常", "网卡掉线、链路重置或驱动报错。若正好在断网的时间点，多半就是这条引起的。", []string{"link is not ready", "link down", "eth", "wlan", "aicwf", "ieee80211", "br0"}},
	{"usb", "warn", "USB 设备异常", "USB 设备被重置或枚举失败，常见于供电不足、线材太差或热插拔过快。", []string{"usb", "xhci", "dwc3", "device descriptor"}},
	{"other", "error", "内核消息", "这条属于内核原始输出，暂时没归到常见问题里。如果 NAS 用着正常可以忽略；如果正好在掉盘、断网、死机的时间点，把原文发给技术支持。", nil},
}

func klogClassify(raw string) (cat, level, title, detail string) {
	l := strings.ToLower(raw)
	for _, r := range klogRules {
		for _, w := range r.words {
			if strings.Contains(l, w) {
				if r.cat == "network" && !strings.Contains(l, "error") && !strings.Contains(l, "fail") &&
					!strings.Contains(l, "down") && !strings.Contains(l, "reset") && !strings.Contains(l, "closing") {
					continue
				}
				return r.cat, r.level, r.title, r.detail
			}
		}
	}
	return "other", "error", "内核消息", klogRules[len(klogRules)-1].detail
}

func klogDevice(raw string) string {
	f := strings.Fields(raw)
	for _, w := range f {
		if strings.HasPrefix(w, "/dev/") {
			return w
		}
	}
	return ""
}

// klogRaw 取内核日志原文（时间 + 消息）
func klogRaw(days int) [][2]string {
	var out [][2]string
	if hasCmd("dmesg") {
		txt, err := runCmd("dmesg", "--time-format", "iso", "-l", "err,warn,crit,alert,emerg")
		if err == nil || txt != "" {
			for _, line := range strings.Split(txt, "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				at, msg := "", line
				if i := strings.Index(line, " "); i > 20 && strings.Contains(line[:i], "T") {
					at, msg = line[:i], strings.TrimSpace(line[i+1:])
					if t, err := time.Parse("2006-01-02T15:04:05,000000-07:00", at); err == nil {
						at = t.Format("2006-01-02 15:04:05")
					}
				}
				out = append(out, [2]string{at, msg})
			}
		}
	}
	if len(out) == 0 && hasCmd("journalctl") {
		since := "-" + strconv.Itoa(days) + " days"
		txt, _ := runCmd("journalctl", "-k", "--since", since, "-o", "short-iso", "--no-pager")
		for _, line := range strings.Split(txt, "\n") {
			f := strings.Fields(line)
			if len(f) < 5 {
				continue
			}
			at := f[0]
			if t, err := time.Parse("2006-01-02T15:04:05-0700", at); err == nil {
				at = t.Format("2006-01-02 15:04:05")
			}
			msg := strings.Join(f[4:], " ")
			out = append(out, [2]string{at, msg})
		}
	}
	return out
}

func apiHwKlog(w http.ResponseWriter, r *http.Request) {
	days := atoiSafe(r.URL.Query().Get("days"))
	if days <= 0 {
		days = 7
	}
	limit := atoiSafe(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	cut := time.Now().AddDate(0, 0, -days)
	raw := klogRaw(days)

	type agg struct {
		KlogEntry
		raws []string
	}
	groups := map[string]*agg{}
	var order []string
	for _, kv := range raw {
		at, msg := kv[0], kv[1]
		if at != "" {
			if t, err := time.ParseInLocation("2006-01-02 15:04:05", at, time.Local); err == nil && t.Before(cut) {
				continue
			}
		}
		cat, level, title, detail := klogClassify(msg)
		// 通用消息把原句前 46 个字带进标题，不然十几条全叫「内核消息」分不清
		if cat == "other" {
			r := []rune(msg)
			snip := msg
			if len(r) > 46 {
				snip = string(r[:46]) + "…"
			}
			title = "内核消息：" + snip
		}
		key := cat + "|" + msg
		g := groups[key]
		if g == nil {
			short := msg
			if len([]rune(short)) > 60 {
				short = string([]rune(short)[:60]) + "…"
			}
			g = &agg{KlogEntry: KlogEntry{
				At: at, Level: level, Raw: msg, Title: title,
				Detail: detail, Category: cat, Device: klogDevice(msg), Count: 0,
			}}
			groups[key] = g
			order = append(order, key)
		}
		g.Count++
		if len(g.raws) < 20 {
			g.raws = append(g.raws, msg)
		}
	}
	list := make([]KlogEntry, 0, len(order))
	for _, k := range order {
		g := groups[k]
		list = append(list, g.KlogEntry)
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].At > list[b].At })
	if len(list) > limit {
		list = list[:limit]
	}
	summary := map[string]int{}
	for _, e := range list {
		summary[e.Category] += e.Count
	}
	ok(w, map[string]any{"entries": list, "summary": summary, "days": days, "total": len(list)})
}

// apiHwJournal 按服务查日志：journalctl -u <unit>，级别 / 时间 / 关键字都可选
func apiHwJournal(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		ok(w, map[string]any{"lines": []string{}})
		return
	}
	var in struct {
		Unit    string `json:"unit"`
		Level   string `json:"level"`
		Since   string `json:"since"`
		Keyword string `json:"keyword"`
		Limit   int    `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if in.Limit <= 0 || in.Limit > 500 {
		in.Limit = 200
	}
	args := []string{"--no-pager", "-o", "short-iso", "-n", strconv.Itoa(in.Limit)}
	if in.Unit != "" {
		args = append(args, "-u", in.Unit)
	}
	switch in.Level {
	case "err":
		args = append(args, "-p", "err")
	case "warn":
		args = append(args, "-p", "warning")
	case "info":
		args = append(args, "-p", "info")
	}
	since := in.Since
	if since == "" {
		since = "-24 hours"
	}
	args = append(args, "--since", since)
	if !hasCmd("journalctl") {
		fail(w, errString("系统里没有 journalctl，无法按服务查日志"))
		return
	}
	out, err := runCmd("journalctl", args...)
	if err != nil && out == "" {
		fail(w, err)
		return
	}
	lines := []string{}
	kw := strings.ToLower(strings.TrimSpace(in.Keyword))
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if kw != "" && !strings.Contains(strings.ToLower(line), kw) {
			continue
		}
		lines = append(lines, line)
	}
	ok(w, map[string]any{"lines": lines, "count": len(lines)})
}
