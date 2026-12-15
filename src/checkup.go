package main

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// CheckItem 是给其它页面复用的扁平检查项（威胁防护页在用）。
type CheckItem struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"` // ok / warn / danger / info
	Value string `json:"value"`
	Title string `json:"title"`
	Desc  string `json:"desc"`
	Page  string `json:"page"`
	Fix   string `json:"fix"`
}

// CheckIssue 是体检明细里的一条“不通过”记录。
type CheckIssue struct {
	ID    string `json:"id"`
	Name  string `json:"name"`  // 存在高危 sudo 配置（NOPASSWD）
	Desc  string `json:"desc"`  // 存在任意命令 sudo 配置，建议仅对必要命令开放免密
	Level string `json:"level"` // danger / warn / info
	Page  string `json:"page"`  // 前往：跳哪个页面
	Fix   string `json:"fix"`   // 可一键处理的动作，空表示只能人工处理
}

// CheckGroup 对应参考应用的五大评分维度。
type CheckGroup struct {
	Key    string       `json:"key"`
	Name   string       `json:"name"`
	Icon   string       `json:"icon"`
	Score  int          `json:"score"`
	Status string       `json:"status"` // pass / warn / info
	Total  int          `json:"total"`
	Passed int          `json:"passed"`
	Note   string       `json:"note"`   // 通过时为空，前端显示“全部通过”
	Issues []CheckIssue `json:"issues"` // 只放不通过的项
}

type CheckupResult struct {
	Score     int            `json:"score"`
	Level     string         `json:"level"`      // pass / warn / danger
	LevelText string         `json:"level_text"` // 优秀 / 良好 / 需关注 / 风险较高
	Time      int64          `json:"time"`
	Duration  string         `json:"duration"`
	Checks    int            `json:"checks"` // 共 N 项检查
	Warns     int            `json:"warns"`  // N 项关注
	Infos     int            `json:"infos"`  // N 项提示
	Fixes     int            `json:"fixes"`  // 可顺手处理的数量
	Groups    []CheckGroup   `json:"groups"`
	Focus     []CheckIssue   `json:"focus"` // 顶部 chips，最多 3 条
	Items     []CheckItem    `json:"items"` // 兼容旧接口
	Counts    map[string]int `json:"counts"`
}

var (
	checkMu   sync.RWMutex
	lastCheck *CheckupResult
)

// ckGroup 是构造单个维度的累加器：每遇到一个不通过项就乘一次惩罚系数。
type ckGroup struct {
	key    string
	name   string
	icon   string
	total  int
	passed int
	factor float64
	issues []CheckIssue
}

func newGroup(key, name, icon string) *ckGroup {
	return &ckGroup{key: key, name: name, icon: icon, factor: 1}
}

// add 记录一项检查。ok 为 true 时只累加计数。
func (g *ckGroup) add(ok bool, level, id, name, desc, page, fix string) {
	g.total++
	if ok {
		g.passed++
		return
	}
	if level == "" {
		level = "warn"
	}
	g.issues = append(g.issues, CheckIssue{ID: id, Name: name, Desc: desc, Level: level, Page: page, Fix: fix})
	switch level {
	case "danger":
		g.factor *= 0.35
	case "warn":
		g.factor *= 0.62
	case "info":
		g.factor *= 0.97
	}
}

func (g *ckGroup) build() CheckGroup {
	score := int(g.factor*100 + 0.5)
	if score < 5 {
		score = 5
	}
	status := "pass"
	note := ""
	for _, is := range g.issues {
		if is.Level == "danger" || is.Level == "warn" {
			status = "warn"
			if note == "" {
				note = is.Name
			}
		}
	}
	if status == "pass" && len(g.issues) > 0 {
		status = "info"
		if note == "" {
			note = g.issues[0].Name
		}
	}
	issues := g.issues
	if issues == nil {
		issues = []CheckIssue{}
	}
	return CheckGroup{Key: g.key, Name: g.name, Icon: g.icon, Score: score,
		Status: status, Total: g.total, Passed: g.passed, Note: note, Issues: issues}
}

func checkupResult() CheckupResult {
	start := time.Now()

	// ---------- 硬盘与存储 ----------
	storage := newGroup("storage", "硬盘与存储", "disk")
	disks := diskUsages()
	var worst *DiskUsage
	for i := range disks {
		if disks[i].Mount == "/boot" || disks[i].Mount == "/boot/efi" {
			continue
		}
		if worst == nil || disks[i].Percent > worst.Percent {
			worst = &disks[i]
		}
	}
	if worst != nil {
		switch {
		case worst.Percent >= 92:
			storage.add(false, "danger", "space", fmtPct(worst.Percent)+" 空间即将写满",
				worst.Mount+" 已用 "+fmtPct(worst.Percent)+"，仅剩 "+fmtBytes(worst.Avail)+"，建议尽快清理或扩容。", "disk", "")
		case worst.Percent >= 82:
			storage.add(false, "warn", "space", "存储空间偏紧",
				worst.Mount+" 已用 "+fmtPct(worst.Percent)+"，剩余 "+fmtBytes(worst.Avail)+"。", "disk", "")
		default:
			storage.add(true, "", "space", "", "", "", "")
		}
	}
	devs := diskDevices()
	var badNames []string
	for _, d := range devs {
		if d.Health == "warn" || d.Health == "fail" {
			badNames = append(badNames, d.Name)
		}
	}
	if len(devs) > 0 {
		if len(badNames) > 0 {
			storage.add(false, "warn", "diskhealth", "硬盘报告健康告警",
				strings.Join(badNames, "、")+" 的 SMART 指标异常，建议立即备份并准备更换。", "disk", "")
		} else {
			storage.add(true, "", "diskhealth", "", "", "", "")
		}
	}

	// ---------- 系统运行 ----------
	system := newGroup("system", "系统运行", "cpu")
	if t := maxTemp(); t > 0 {
		switch {
		case t >= 78:
			system.add(false, "danger", "temp", "CPU 温度过高",
				"当前 "+ftoa(t)+"℃，可能触发降频，检查散热与风道。", "hardware", "")
		case t >= 66:
			system.add(false, "warn", "temp", "CPU 温度偏高",
				"当前 "+ftoa(t)+"，高负载时注意散热。", "hardware", "")
		default:
			system.add(true, "", "temp", "", "", "", "")
		}
	}
	if m := readMemInfo(); m.Total > 0 {
		switch {
		case m.Percent >= 90:
			system.add(false, "danger", "mem", "内存接近耗尽",
				"已用 "+fmtBytes(m.Used)+" / "+fmtBytes(m.Total)+"，系统可能开始使用交换分区。", "services", "")
		case m.Percent >= 78:
			system.add(false, "warn", "mem", "内存占用偏高",
				"已用 "+fmtBytes(m.Used)+" / "+fmtBytes(m.Total)+"。", "services", "")
		default:
			system.add(true, "", "mem", "", "", "", "")
		}
	}
	failed := failedServices()
	if len(failed) > 0 {
		more := ""
		if len(failed) > 4 {
			more = " 等 " + strconv.Itoa(len(failed)) + " 个"
		}
		system.add(false, "warn", "services", strconv.Itoa(len(failed))+" 个服务启动失败",
			"失败的单元："+strings.Join(head(failed, 4), "、")+more+"。", "services", "")
	} else {
		system.add(true, "", "services", "", "", "", "")
	}
	up := uptimeSeconds()
	if up > 0 && up < 300 {
		system.add(false, "info", "uptime", "系统刚重启不久",
			"已连续运行 "+durationText(time.Duration(up)*time.Second)+"，如果这不是你主动重启的，建议查一下日志。", "hardware", "")
	} else {
		system.add(true, "", "uptime", "", "", "", "")
	}
	zombies := zombieCount()
	if zombies > 0 {
		system.add(false, "info", "zombie", "存在僵尸进程",
			"有 "+strconv.Itoa(zombies)+" 个僵尸进程，通常无害，重启对应服务即可回收。", "services", "")
	} else {
		system.add(true, "", "zombie", "", "", "", "")
	}

	// ---------- 安全防护 ----------
	security := newGroup("security", "安全防护", "shield")
	sudoLines := nopasswdRules()
	if len(sudoLines) > 0 {
		anyCommand := false
		for _, l := range sudoLines {
			if strings.Contains(strings.ToUpper(l), "ALL") {
				anyCommand = true
			}
		}
		if anyCommand {
			security.add(false, "danger", "sudo", "存在高危 sudo 配置（NOPASSWD）",
				"任意命令都配置了免密提权，本机进程可直接获得 root 权限，建议只对必要命令开放免密。", "security", "")
		} else {
			security.add(false, "warn", "sudo", "存在免密 sudo 配置",
				"部分命令配置了免密执行，确认这些命令无法被用来提权。", "security", "")
		}
	} else {
		security.add(true, "", "sudo", "", "", "", "")
	}
	ssh := sshConfig()
	if ssh.RootLogin {
		security.add(false, "warn", "sshroot", "SSH 允许 root 直接登录",
			"建议关闭 root 远程登录，改用普通账号登录后再提权。", "security", "")
	} else {
		security.add(true, "", "sshroot", "", "", "", "")
	}
	if ssh.PasswordAuth {
		security.add(false, "warn", "sshpass", "SSH 开启密码认证",
			"密码可被暴力破解，建议改用密钥登录并关闭密码认证。", "security", "")
	} else {
		security.add(true, "", "sshpass", "", "", "", "")
	}
	fw := firewallState()
	if !fw.Active {
		security.add(false, "warn", "firewall", "没有生效的防火墙规则",
			"系统未启用过滤规则，局域网内任何设备都能访问已监听端口。", "security", "")
	} else {
		security.add(true, "", "firewall", "", "", "", "")
	}
	ports := listeningPorts()
	exposed := 0
	for _, p := range ports {
		if p.Addr == "0.0.0.0" || p.Addr == "::" || p.Addr == "*" {
			exposed++
		}
	}
	if exposed > 30 {
		security.add(false, "info", "ports", strconv.Itoa(exposed)+" 个端口对外监听",
			"较多端口监听在所有网卡上，确认是否都需要对外。", "network", "")
	} else {
		security.add(true, "", "ports", "", "", "", "")
	}
	if accs := accounts(); len(accs) > 1 {
		var names []string
		for _, a := range accs {
			names = append(names, a.Name)
		}
		security.add(false, "info", "shell", "以下账号拥有登录 Shell",
			strings.Join(head(names, 4), "、")+"，建议仅保留运维需要的账号，其余改为 nologin。", "security", "")
	} else {
		security.add(true, "", "shell", "", "", "", "")
	}

	// ---------- 数据安全 ----------
	data := newGroup("data", "数据安全", "layers")
	if hasRaid() {
		data.add(true, "", "raid", "", "", "", "")
	} else {
		data.add(false, "info", "raid", "没有冗余保护",
			"未检测到 RAID 或多副本卷，单盘故障会直接丢失数据。", "disk", "")
	}
	if hasBackupTask() {
		data.add(true, "", "backup", "", "", "", "")
	} else {
		data.add(false, "info", "backup", "未配置自动备份",
			"没有找到备份或快照计划任务，误删与勒索软件都无法恢复。", "disk", "")
	}
	wearHigh := 0
	for _, d := range devs {
		if strings.Contains(d.Wear, "%") {
			v, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(d.Wear), "%"))
			if v >= 80 {
				wearHigh++
			}
		}
	}
	if wearHigh > 0 {
		data.add(false, "warn", "wear", strconv.Itoa(wearHigh)+" 块硬盘寿命将尽",
			"写入量已接近设计寿命，提前规划更换。", "disk", "")
	} else {
		data.add(true, "", "wear", "", "", "", "")
	}

	// ---------- 应用服务 ----------
	app := newGroup("app", "应用服务", "grid")
	if dockerAvailable() {
		cs := dockerContainers()
		exited := 0
		for _, c := range cs {
			if c.State == "exited" || c.State == "dead" {
				exited++
			}
		}
		if exited > 0 {
			app.add(false, "warn", "docker", strconv.Itoa(exited)+" 个容器未运行",
				"容器已退出，若不是刻意停止，建议查看日志。", "docker", "")
		} else {
			app.add(true, "", "docker", "", "", "", "")
		}
	}
	if upd := upgradableCount(); upd > 0 {
		app.add(false, "info", "update", strconv.Itoa(upd)+" 个组件可更新",
			"包管理器报告 "+strconv.Itoa(upd)+" 个可更新的软件包。", "settings", "")
	} else {
		app.add(true, "", "update", "", "", "", "")
	}
	// 参考应用把「消息渠道」算在应用服务里；本地版暂未内置推送，固定提示一条。
	app.add(false, "info", "notify", "还没有可用的消息渠道",
		"体检发现问题后无法主动通知你，去通知中心可以查看系统已有的提醒记录。", "notice", "")

	groups := []CheckGroup{storage.build(), system.build(), security.build(), data.build(), app.build()}

	// ---------- 汇总 ----------
	total, okCount, warns, infos, fixes := 0, 0, 0, 0, 0
	sum := 0
	focus := []CheckIssue{}
	for _, g := range groups {
		total += g.Total
		okCount += g.Passed
		sum += g.Score
		for _, is := range g.Issues {
			switch is.Level {
			case "danger", "warn":
				warns++
				if len(focus) < 3 {
					focus = append(focus, is)
				}
			default:
				infos++
			}
			if is.Level != "info" {
				fixes++
			}
		}
	}
	score := sum / len(groups)
	level, levelText := "pass", "良好"
	switch {
	case score >= 90:
		levelText = "优秀"
	case score >= 75:
		level, levelText = "warn", "良好"
	case score >= 60:
		level, levelText = "warn", "需关注"
	default:
		level, levelText = "danger", "风险较高"
	}

	// 兼容字段：扁平 Items + 计数
	items := []CheckItem{}
	counts := map[string]int{"ok": 0, "warn": 0, "danger": 0, "info": 0}
	for _, g := range groups {
		for _, is := range g.Issues {
			counts[is.Level]++
			items = append(items, CheckItem{ID: is.ID, Name: is.Name, Level: is.Level,
				Value: g.Name, Title: is.Name, Desc: is.Desc, Page: is.Page, Fix: is.Fix})
		}
	}
	counts["ok"] = okCount

	return CheckupResult{
		Score: score, Level: level, LevelText: levelText,
		Time: time.Now().Unix(), Duration: time.Since(start).Round(time.Millisecond).String(),
		Checks: total, Warns: warns, Infos: infos, Fixes: fixes,
		Groups: groups, Focus: focus, Items: items, Counts: counts,
	}
}

// nopasswdRules 读取 sudoers 里所有含 NOPASSWD 的有效行。
func nopasswdRules() []string {
	files := []string{"/etc/sudoers"}
	if ents, err := hostReadDir("/etc/sudoers.d"); err == nil {
		for _, e := range ents {
			if e.IsDir() {
				continue
			}
			files = append(files, "/etc/sudoers.d/"+e.Name())
		}
	}
	var out []string
	for _, f := range files {
		b, err := hostReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "#") {
				continue
			}
			if strings.Contains(t, "NOPASSWD") {
				out = append(out, t)
			}
		}
	}
	return out
}

// hasRaid 判断是否存在 md RAID 或 zfs 冗余池。
func hasRaid() bool {
	if b, err := hostReadFile("/proc/mdstat"); err == nil {
		s := string(b)
		if strings.Contains(s, "raid1") || strings.Contains(s, "raid5") ||
			strings.Contains(s, "raid6") || strings.Contains(s, "raid10") {
			return true
		}
	}
	if out, err := runCmd("zpool", "list", "-H", "-o", "name"); err == nil && strings.TrimSpace(out) != "" {
		return true
	}
	return false
}

// hasBackupTask 粗略判断有没有备份/快照类定时任务。
func hasBackupTask() bool {
	needles := []string{"backup", "snapshot", "btrfs", "restic", "borg"}
	check := func(s string) bool {
		l := strings.ToLower(s)
		for _, n := range needles {
			if strings.Contains(l, n) {
				return true
			}
		}
		return false
	}
	if out, _ := runCmd("systemctl", "list-timers", "--all", "--no-pager", "--no-legend"); check(out) {
		return true
	}
	if b, err := hostReadFile("/etc/crontab"); err == nil && check(string(b)) {
		return true
	}
	if ents, err := hostReadDir("/etc/cron.d"); err == nil {
		for _, e := range ents {
			if b, err := hostReadFile("/etc/cron.d/" + e.Name()); err == nil && check(string(b)) {
				return true
			}
		}
	}
	if ents, err := hostReadDir("/var/spool/cron/crontabs"); err == nil {
		for _, e := range ents {
			if b, err := hostReadFile("/var/spool/cron/crontabs/" + e.Name()); err == nil && check(string(b)) {
				return true
			}
		}
	}
	return false
}

func fmtPct(v float64) string { return ftoa(v) + "%" }

func head(l []string, n int) []string {
	if len(l) > n {
		return l[:n]
	}
	return l
}

func checkupSummary() CheckupSummary {
	checkMu.RLock()
	c := lastCheck
	checkMu.RUnlock()
	if c == nil {
		return CheckupSummary{Score: -1}
	}
	return CheckupSummary{Score: c.Score, Level: c.Level, Time: c.Time,
		Issues: c.Warns}
}

type CheckupSummary struct {
	Score  int    `json:"score"`
	Level  string `json:"level"`
	Time   int64  `json:"time"`
	Issues int    `json:"issues"`
}

func apiCheckup(w http.ResponseWriter, r *http.Request) {
	checkMu.RLock()
	c := lastCheck
	checkMu.RUnlock()
	if c == nil {
		ok(w, map[string]any{"report": nil})
		return
	}
	ok(w, map[string]any{"report": c, "history": checkHistory()})
}

func apiCheckupRun(w http.ResponseWriter, r *http.Request) {
	res := checkupResult()
	checkMu.Lock()
	lastCheck = &res
	checkMu.Unlock()
	persistCheck(&res)
	ok(w, map[string]any{"report": res, "history": checkHistory()})
}

func persistCheck(res *CheckupResult) {
	b, _ := json.MarshalIndent(res, "", "  ")
	_ = hostWriteFile(dataPath("checkup.json"), b, 0o644)
	var hist []CheckupSummary
	if hb, err := hostReadFile(dataPath("checkup_history.json")); err == nil {
		_ = json.Unmarshal(hb, &hist)
	}
	hist = append([]CheckupSummary{{Score: res.Score, Level: res.Level, Time: res.Time,
		Issues: res.Warns}}, hist...)
	if len(hist) > 30 {
		hist = hist[:30]
	}
	hb, _ := json.MarshalIndent(hist, "", "  ")
	_ = hostWriteFile(dataPath("checkup_history.json"), hb, 0o644)
}

func checkHistory() []CheckupSummary {
	var hist []CheckupSummary
	if hb, err := hostReadFile(dataPath("checkup_history.json")); err == nil {
		_ = json.Unmarshal(hb, &hist)
	}
	return hist
}

func initCheckCache() {
	if b, err := hostReadFile(dataPath("checkup.json")); err == nil {
		var res CheckupResult
		if json.Unmarshal(b, &res) == nil {
			lastCheck = &res
		}
	}
}

func failedServices() []string {
	out, err := runCmd("systemctl", "list-units", "--state=failed", "--no-legend", "--no-pager", "--plain")
	if err != nil && out == "" {
		return nil
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) > 0 && strings.Contains(f[0], ".") {
			names = append(names, f[0])
		}
	}
	return names
}

// apt list --upgradable 在 Debian 系上要跑一小会儿，安全页和体检都会问，
// 60 秒内复用上一次的结果
func upgradableCount() int {
	if v, ok := cached("aptupd", 60*time.Second, func() any { return upgradableCountRaw() }).(int); ok {
		return v
	}
	return 0
}

func upgradableCountRaw() int {
	out, err := runCmd("apt", "list", "--upgradable")
	if err != nil || out == "" {
		return 0
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "/") && strings.Contains(line, "[") {
			n++
		}
	}
	return n
}

// 僵尸进程数要拉一遍 /proc/<pid>/stat，安全页与体检都会问，3 秒内共用
func zombieCount() int {
	if v, ok := cached("zombie", 3*time.Second, func() any { return zombieCountRaw() }).(int); ok {
		return v
	}
	return 0
}

func zombieCountRaw() int {
	n := 0
	for _, s := range strings.Split(procStatDump(), "\n") {
		if i := strings.LastIndex(s, ")"); i > 0 {
			f := strings.Fields(s[i+1:])
			if len(f) > 0 && f[0] == "Z" {
				n++
			}
		}
	}
	return n
}
