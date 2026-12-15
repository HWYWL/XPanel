package main

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

/* ============================================================
   威胁防护：安全总览 / 扫描与隔离 / 实时防护 / 变化时间线
   数据全部来自本机，不外传。
   ============================================================ */

// ---------------- 数据结构 ----------------

type SecIssue struct {
	ID    string   `json:"id"`
	Level string   `json:"level"` // danger | warn | info
	Title string   `json:"title"`
	Desc  string   `json:"desc"`
	Group string   `json:"group"` // 账号安全 / SSH 加固 / 共享权限 / 系统防护 / 容器安全
	Door  string   `json:"door"`  // door(门) | lock(锁) | trace(痕迹)
	Fix   []string `json:"fix"`
	Page  string   `json:"page"`
	Auto  bool     `json:"auto"` // 是否给「帮我改」按钮
}

type DoorRow struct {
	Text  string `json:"text"`
	Right string `json:"right"`
	Level string `json:"level"`
}

type Door struct {
	Key    string    `json:"key"`
	Name   string    `json:"name"`
	Sub    string    `json:"sub"`
	Badge  string    `json:"badge"`
	Status string    `json:"status"` // bad | warn | ok
	Items  []DoorRow `json:"items"`
}

type RealtimeConf struct {
	Enabled  bool     `json:"enabled"`
	Spaces   []string `json:"spaces"`
	Freq     int      `json:"freq"`
	Excludes []string `json:"excludes"`
	SavedAt  int64    `json:"saved_at"`
}

type QFile struct {
	ID    string `json:"id"`
	Path  string `json:"path"`
	Name  string `json:"name"`
	Rule  string `json:"rule"`
	Level string `json:"level"`
	Size  int64  `json:"size"`
	Time  int64  `json:"time"`
	Safe  string `json:"safe"`
}

type BlockEvent struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Rule string `json:"rule"`
	Time int64  `json:"time"`
}

type TLEntry struct {
	Time  int64  `json:"time"`
	Kind  string `json:"kind"` // door | account | software
	Text  string `json:"text"`
	Level string `json:"level"`
}

type TLDay struct {
	Day     string    `json:"day"`
	Label   string    `json:"label"`
	Time    int64     `json:"time"`
	Entries []TLEntry `json:"entries"`
}

type Snapshot struct {
	Time       int64    `json:"time"`
	Ports      []string `json:"ports"`
	Accounts   []string `json:"accounts"`
	Keys       int      `json:"keys"`
	CronHash   string   `json:"cron_hash"`
	Containers []string `json:"containers"`
}

type secStateT struct {
	Ignored    map[string]bool `json:"ignored"`
	Findings   []QFile         `json:"findings"`
	Quarantine []QFile         `json:"quarantine"`
	Blocked    []BlockEvent    `json:"blocked"`
	Timeline   []TLDay         `json:"timeline"`
	Snap       *Snapshot       `json:"snap"`
	LastScan   int64           `json:"last_scan"`
	ScanFiles  int             `json:"scan_files"`
	ScanDirs   int             `json:"scan_dirs"`
	ScanHits   int             `json:"scan_hits"`
	RT         RealtimeConf    `json:"rt"`
}

var (
	secMu    sync.Mutex
	secState = secStateT{Ignored: map[string]bool{}, RT: RealtimeConf{Freq: 200, SavedAt: time.Now().Unix()}}
)

func loadSecState() {
	b, err := hostReadFile(dataPath("security.json"))
	if err != nil {
		return
	}
	secMu.Lock()
	defer secMu.Unlock()
	_ = json.Unmarshal(b, &secState)
	if secState.Ignored == nil {
		secState.Ignored = map[string]bool{}
	}
	if secState.RT.Freq <= 0 {
		secState.RT.Freq = 200
	}
	/* 隔离区自检：上次运行时隔离的文件可能已经被手工删掉 / 移走，
	   留着记录会让「通知说有、点进去是空」再次出现，这里清掉 */
	if pruneQuarantineLocked() || pruneFindingsLocked() {
		saveSecStateLocked()
	}
}

/* pruneQuarantineLocked 去掉隔离区里磁盘上已经不存在的记录（调用方需持有 secMu） */
func pruneQuarantineLocked() bool {
	if len(secState.Quarantine) == 0 {
		return false
	}
	keep := make([]QFile, 0, len(secState.Quarantine))
	for _, q := range secState.Quarantine {
		if q.Safe == "" {
			continue
		}
		if _, err := hostStat(q.Safe); err != nil {
			continue
		}
		keep = append(keep, q)
	}
	if len(keep) == len(secState.Quarantine) {
		return false
	}
	secState.Quarantine = keep
	return true
}

/* pruneFindingsLocked 去掉待处理列表里已经被删除/移走的命中（调用方需持有 secMu） */
func pruneFindingsLocked() bool {
	if len(secState.Findings) == 0 {
		return false
	}
	keep := make([]QFile, 0, len(secState.Findings))
	for _, f := range secState.Findings {
		if _, err := hostStat(f.Path); err != nil {
			continue
		}
		keep = append(keep, f)
	}
	if len(keep) == len(secState.Findings) {
		return false
	}
	secState.Findings = keep
	return true
}

func saveSecState() {
	secMu.Lock()
	b, _ := json.MarshalIndent(secState, "", "  ")
	secMu.Unlock()
	_ = hostWriteFile(dataPath("security.json"), b, 0o600)
}

func secSnapshotState() secStateT {
	secMu.Lock()
	defer secMu.Unlock()
	cp := secState
	cp.Timeline = append([]TLDay(nil), secState.Timeline...)
	return cp
}

// ---------------- 采集：账号 / 端口 / 权限 / 容器 ----------------

func failedLogins24h() int {
	if v, ok := cached("failed", 60*time.Second, func() any { return failedLoginsRaw() }).(int); ok {
		return v
	}
	return 0
}

func failedLoginsRaw() int {
	files := []string{"/var/log/auth.log", "/var/log/secure", "/var/log/auth.log.1"}
	n := 0
	for _, f := range files {
		b, err := hostReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if strings.Contains(line, "Failed password") || strings.Contains(line, "authentication failure") {
				n++
			}
		}
	}
	return n
}

func bannedIPs() int {
	if !hasCmd("fail2ban-client") {
		return 0
	}
	out, err := runCmd("fail2ban-client", "status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "Jail list") {
			jails := strings.Split(strings.SplitN(line, ":", 2)[1], ",")
			total := 0
			for _, j := range jails {
				j = strings.TrimSpace(j)
				if j == "" {
					continue
				}
				if st, err := runCmd("fail2ban-client", "status", j); err == nil {
					for _, l := range strings.Split(st, "\n") {
						if strings.Contains(l, "Currently banned:") {
							v := strings.TrimSpace(strings.SplitN(l, ":", 2)[1])
							if k, err := strconv.Atoi(v); err == nil {
								total += k
							}
						}
					}
				}
			}
			return total
		}
	}
	return 0
}

func nfsWildcardExports() []string {
	b, err := hostReadFile("/etc/exports")
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		risk := strings.Contains(t, "(*") || strings.Contains(t, "*(rw") || strings.Contains(t, "(rw")
		if risk {
			out = append(out, t)
		}
	}
	return out
}

var (
	cacheMu  sync.Mutex
	cacheAt  time.Time
	cacheVal = map[string]any{}
)

// cacheReset 切数据源时清空：这些是目标机上的事实（可升级包数、容器特权、
// 计划任务摘要…），不能把上一台的结果按新连接继续用。
func cacheReset() {
	cacheMu.Lock()
	cacheVal = map[string]any{}
	cacheAt = time.Time{}
	cacheMu.Unlock()
}

func cached(key string, ttl time.Duration, fn func() any) any {
	cacheMu.Lock()
	if time.Since(cacheAt) < ttl {
		if v, ok := cacheVal[key]; ok {
			cacheMu.Unlock()
			return v
		}
	}
	cacheMu.Unlock()
	v := fn()
	cacheMu.Lock()
	if time.Since(cacheAt) >= ttl {
		cacheVal = map[string]any{}
		cacheAt = time.Now()
	}
	cacheVal[key] = v
	cacheMu.Unlock()
	return v
}

func privilegedContainers() []string {
	if v, ok := cached("priv", 30*time.Second, func() any {
		return privContainersRaw()
	}).([]string); ok {
		return v
	}
	return nil
}

func privContainersRaw() []string {
	out, err := runCmd("docker", "ps", "--format", "{{.Names}}")
	if err != nil {
		return nil
	}
	var priv []string
	for _, name := range strings.Split(out, "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		ins, err := runCmd("docker", "inspect", "--format", "{{.HostConfig.Privileged}}", name)
		if err != nil {
			continue
		}
		if strings.TrimSpace(ins) == "true" {
			priv = append(priv, name)
		}
	}
	return priv
}

func exposedPorts() []Port {
	var out []Port
	for _, p := range listeningPorts() {
		if p.Addr == "0.0.0.0" || p.Addr == "::" || p.Addr == "*" {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.Atoi(out[i].Port)
		b, _ := strconv.Atoi(out[j].Port)
		return a < b
	})
	return out
}

var midRiskPorts = map[string]string{
	"21": "FTP 明文", "23": "Telnet 明文", "445": "SMB", "3389": "远程桌面",
	"5900": "VNC 明文", "3306": "MySQL", "5432": "PostgreSQL", "6379": "Redis",
	"27017": "MongoDB", "9200": "Elasticsearch", "11211": "Memcached", "2049": "NFS",
	"139": "NetBIOS", "512": "rexec", "513": "rlogin", "514": "rsh",
}

func portRisk(p Port) string {
	if _, ok := midRiskPorts[p.Port]; ok {
		return "warn"
	}
	return "ok"
}

// ---------------- 问题清单 ----------------

func buildSecIssues() []SecIssue {
	// 这一屏的七项采集彼此独立、各自要跑命令或读文件：串起来是七次往返，
	// 并发取最慢的那项决定耗时（以前远端模式要 500ms 以上）
	var (
		wg    sync.WaitGroup
		ssh   SSHInfo
		fw    FirewallState
		ports []Port
		rules []string
		nfsEx []string
		priv  []string
		fails int
	)
	wg.Add(7)
	go func() { defer wg.Done(); ssh = sshConfig() }()
	go func() { defer wg.Done(); fw = firewallState() }()
	go func() { defer wg.Done(); ports = exposedPorts() }()
	go func() { defer wg.Done(); rules = nopasswdRules() }()
	go func() { defer wg.Done(); nfsEx = nfsWildcardExports() }()
	go func() { defer wg.Done(); priv = privilegedContainers() }()
	go func() { defer wg.Done(); fails = failedLogins24h() }()
	wg.Wait()
	var list []SecIssue

	// 账号与权限
	if len(rules) > 0 {
		lv := "warn"
		for _, r := range rules {
			if strings.Contains(r, "ALL=(ALL") && strings.Contains(r, "NOPASSWD: ALL") {
				lv = "danger"
			}
		}
		list = append(list, SecIssue{
			ID: "sudo-nopasswd", Level: lv, Group: "账号安全", Door: "lock",
			Title: "存在免密 sudo 配置（NOPASSWD）",
			Desc:  "任何拿到该账号的人无需密码即可提权，建议仅对确需脚本自动化的场景保留。",
			Fix:   append([]string{"# 当前生效的免密规则："}, rules...),
			Page:  "security",
		})
	}
	if ssh.Enabled && ssh.RootLogin {
		list = append(list, SecIssue{
			ID: "ssh-root", Level: "warn", Group: "SSH 加固", Door: "lock",
			Title: "SSH 允许 root 直接登录",
			Desc:  "root 是暴力破解的首要目标，建议改为普通用户登录后提权。",
			Fix: []string{
				"# /etc/ssh/sshd_config.d/99-hardening.conf",
				"PermitRootLogin prohibit-password",
				"systemctl reload ssh",
			},
			Page: "security", Auto: true,
		})
	}
	if ssh.Enabled && ssh.PasswordAuth {
		list = append(list, SecIssue{
			ID: "ssh-password", Level: "info", Group: "SSH 加固", Door: "lock",
			Title: "SSH 仍允许密码登录",
			Desc:  "密码登录会被持续爆破，配置好公钥后建议关闭，只留密钥登录。",
			Fix: []string{
				"PasswordAuthentication no",
				"systemctl reload ssh",
			},
			Page: "security",
		})
	}
	// 门：对外端口
	var risky []Port
	for _, p := range ports {
		if portRisk(p) == "warn" {
			risky = append(risky, p)
		}
	}
	if len(risky) > 0 {
		var names []string
		for _, p := range risky {
			names = append(names, orDash(p.Process)+":"+p.Port+"（"+midRiskPorts[p.Port]+"）")
		}
		list = append(list, SecIssue{
			ID: "ports-risk", Level: "warn", Group: "对外暴露", Door: "door",
			Title: strconv.Itoa(len(risky)) + " 个端口存在中等风险",
			Desc:  "包括 FTP、数据库、远程桌面等明文或弱认证服务，建议确认是否必须对外。",
			Fix:   append([]string{"# 当前对局域网/公网监听的端口："}, names...),
			Page:  "security",
		})
	}
	// 共享
	if ex := nfsEx; len(ex) > 0 {
		list = append(list, SecIssue{
			ID: "nfs-wildcard", Level: "warn", Group: "共享权限", Door: "lock",
			Title: "NFS 导出了通配符可写（*）",
			Desc:  "任何能连上这台机器的主机都可以挂载并写入，建议限定网段。",
			Fix:   append([]string{"# /etc/exports 当前配置："}, ex...),
			Page:  "security",
		})
	}
	if !fw.Active {
		list = append(list, SecIssue{
			ID: "no-firewall", Level: "danger", Group: "系统防护", Door: "lock",
			Title: "没有检测到防火墙拦截规则",
			Desc:  "系统当前没有任何生效的过滤规则，所有监听端口都对内网直接可达。",
			Fix: []string{
				"nft list ruleset        # 查看是否有规则",
				"iptables -S             # 或看 iptables",
				"# 在系统的防火墙管理工具里开启后，规则会自动下发",
			},
			Page: "security", Auto: true,
		})
	}
	for _, c := range priv {
		list = append(list, SecIssue{
			ID: "priv-" + c, Level: "warn", Group: "容器安全", Door: "lock",
			Title: "容器 " + c + " 是特权模式",
			Desc:  "特权容器里的进程基本等同于宿主机 root，容器逃逸后可以直接接管整机。",
			Fix: []string{
				"# 去掉 compose 里的 privileged: true",
				"# 只加需要的 cap_add，例如 NET_ADMIN / SYS_MODULE",
				"docker inspect --format '{{.HostConfig.Privileged}}' " + c,
			},
			Page: "docker",
		})
	}
	if n := fails; n > 20 {
		list = append(list, SecIssue{
			ID: "bruteforce", Level: "warn", Group: "账号安全", Door: "trace",
			Title: "近 24 小时有 " + strconv.Itoa(n) + " 次登录失败",
			Desc:  "有人在试密码。改端口、只留密钥登录、装 fail2ban 都能显著降低风险。",
			Fix:   []string{"grep 'Failed password' /var/log/auth.log | tail -20"},
			Page:  "security",
		})
	}
	return list
}

func pendingIssues(all []SecIssue, ignored map[string]bool) (pending, hidden []SecIssue) {
	for _, it := range all {
		if ignored[it.ID] {
			hidden = append(hidden, it)
		} else {
			pending = append(pending, it)
		}
	}
	return
}

// ---------------- 三道门 ----------------

func cronHash() string {
	if v, ok := cached("cron", 30*time.Second, func() any {
		out, _ := runCmd("sh", "-c", "(crontab -l 2>/dev/null; cat /etc/crontab 2>/dev/null; cat /etc/cron.d/* 2>/dev/null; systemctl list-timers --all --no-pager --no-legend 2>/dev/null | awk '{print $NF}') | md5sum")
		return strings.TrimSpace(out)
	}).(string); ok {
		return v
	}
	return ""
}

func authKeysFingerprint() (int, string) {
	n := 0
	var sb strings.Builder
	for _, p := range []string{"/root/.ssh/authorized_keys", "/home/*/.ssh/authorized_keys"} {
		ms, _ := hostGlob(p)
		for _, m := range ms {
			b, err := hostReadFile(m)
			if err != nil {
				continue
			}
			for _, l := range strings.Split(string(b), "\n") {
				if strings.HasPrefix(strings.TrimSpace(l), "ssh-") {
					n++
					sb.WriteString(strings.TrimSpace(l))
				}
			}
		}
	}
	sum := md5.Sum([]byte(sb.String()))
	return n, hex.EncodeToString(sum[:])
}

func currentSnapshot() Snapshot {
	var ports []string
	for _, p := range exposedPorts() {
		ports = append(ports, p.Proto+"/"+p.Port+"/"+orDash(p.Process))
	}
	sort.Strings(ports)
	var accts []string
	for _, a := range accounts() {
		accts = append(accts, a.Name+"("+a.UID+")")
	}
	sort.Strings(accts)
	keys, _ := authKeysFingerprint()
	var ctrs []string
	if out, err := runCmd("docker", "ps", "-a", "--format", "{{.Names}}|{{.State}}"); err == nil {
		for _, l := range strings.Split(out, "\n") {
			if strings.TrimSpace(l) != "" {
				ctrs = append(ctrs, strings.TrimSpace(l))
			}
		}
	}
	sort.Strings(ctrs)
	return Snapshot{Time: time.Now().Unix(), Ports: ports, Accounts: accts, Keys: keys, CronHash: cronHash(), Containers: ctrs}
}

func diffSnapshot(old, cur Snapshot) []TLEntry {
	var out []TLEntry
	now := cur.Time
	add := func(kind, text, level string) {
		out = append(out, TLEntry{Time: now, Kind: kind, Text: text, Level: level})
	}
	oh := map[string]bool{}
	for _, p := range old.Ports {
		oh[p] = true
	}
	for _, p := range cur.Ports {
		if !oh[p] {
			add("door", "新开了一扇门："+p, "warn")
		}
	}
	ch := map[string]bool{}
	for _, p := range cur.Ports {
		ch[p] = true
	}
	for _, p := range old.Ports {
		if !ch[p] {
			add("door", "关掉了一个端口："+p, "info")
		}
	}
	oa := map[string]bool{}
	for _, a := range old.Accounts {
		oa[a] = true
	}
	for _, a := range cur.Accounts {
		if !oa[a] {
			add("account", "新建了可登录账号："+a, "warn")
		}
	}
	if cur.Keys != old.Keys {
		add("account", "登录钥匙从 "+strconv.Itoa(old.Keys)+" 把变成 "+strconv.Itoa(cur.Keys)+" 把", pick(cur.Keys > old.Keys, "warn", "info"))
	}
	if old.CronHash != "" && cur.CronHash != old.CronHash {
		add("software", "计划任务 / 自启动有改动", "warn")
	}
	oc := map[string]string{}
	for _, c := range old.Containers {
		f := strings.SplitN(c, "|", 2)
		if len(f) == 2 {
			oc[f[0]] = f[1]
		}
	}
	cc := map[string]bool{}
	for _, c := range cur.Containers {
		f := strings.SplitN(c, "|", 2)
		if len(f) != 2 {
			continue
		}
		cc[f[0]] = true
		if st, ok := oc[f[0]]; ok {
			if st != f[1] {
				add("software", "容器 "+f[0]+"："+st+" → "+f[1], "info")
			}
		} else {
			add("software", "新容器 "+f[0], "info")
		}
	}
	for name := range oc {
		if !cc[name] {
			add("software", "容器 "+name+" 不在了", "info")
		}
	}
	return out
}

func runTimelineCheck() []TLEntry {
	cur := currentSnapshot()
	secMu.Lock()
	old := secState.Snap
	secState.Snap = &cur
	prev := Snapshot{}
	if old != nil {
		prev = *old
	}
	secMu.Unlock()

	var entries []TLEntry
	if old != nil {
		entries = diffSnapshot(prev, cur)
	}
	now := time.Now()
	day := now.Format("2006-01-02")
	label := dayLabel(now)

	secMu.Lock()
	defer secMu.Unlock()
	for i := range secState.Timeline {
		if secState.Timeline[i].Day == day {
			secState.Timeline[i].Time = cur.Time
			secState.Timeline[i].Entries = append(entries, secState.Timeline[i].Entries...)
			if len(secState.Timeline) > 0 {
				saveSecStateLocked()
			}
			return entries
		}
	}
	secState.Timeline = append([]TLDay{{
		Day: day, Label: label, Time: cur.Time, Entries: entries,
	}}, secState.Timeline...)
	if len(secState.Timeline) > 30 {
		secState.Timeline = secState.Timeline[:30]
	}
	saveSecStateLocked()
	return entries
}

func saveSecStateLocked() {
	b, _ := json.MarshalIndent(secState, "", "  ")
	_ = hostWriteFile(dataPath("security.json"), b, 0o600)
}

func dayLabel(t time.Time) string {
	now := time.Now()
	y, m, d := t.Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return "今天"
	}
	y2, m2, d2 := now.AddDate(0, 0, -1).Date()
	if y == y2 && m == m2 && d == d2 {
		return "昨天"
	}
	return t.Format("01-02")
}

// ---------------- 总览 ----------------

type SecOverview struct {
	Score      int          `json:"score"`
	Level      string       `json:"level"`
	LevelText  string       `json:"level_text"`
	Title      string       `json:"title"`
	Ports      int          `json:"ports"`
	Failed     int          `json:"failed"`
	Quarantine int          `json:"quarantine"`
	Banned     int          `json:"banned"`
	Doors      []Door       `json:"doors"`
	Issues     []SecIssue   `json:"issues"`
	Ignored    []SecIssue   `json:"ignored"`
	Warnings   int          `json:"warnings"`
	Checks     int          `json:"checks"`
	Realtime   RealtimeConf `json:"realtime"`
	Watching   int          `json:"watching"`
	Blocked    int          `json:"blocked"`
	Events     []BlockEvent `json:"events"`
	Trend      []int        `json:"trend"`
	CheckedAt  int64        `json:"checked_at"`
}

func secOverview() SecOverview {
	all := buildSecIssues()
	st := secSnapshotState()
	pending, hidden := pendingIssues(all, st.Ignored)

	warns := len(pending)
	score := 100 - warns*5
	if score < 0 {
		score = 0
	}
	level, levelText, title := "pass", "良好", "一切正常"
	switch {
	case score < 60:
		level, levelText, title = "danger", "需要处理", "有 "+strconv.Itoa(warns)+" 项高风险，建议今天处理"
	case warns > 0:
		level, levelText, title = "warn", "良好", "整体还好，有 "+strconv.Itoa(warns)+" 项建议调整"
	}

	ports := exposedPorts()
	var doors []Door

	// 第一道：门
	doorItems := []DoorRow{}
	nRisk := 0
	for _, p := range ports {
		lv := portRisk(p)
		if lv == "warn" {
			nRisk++
		}
		right := "正常"
		if lv == "warn" {
			if _, ok := midRiskPorts[p.Port]; ok {
				right = "留意"
			}
		}
		doorItems = append(doorItems, DoorRow{Text: orDash(p.Process) + ":" + p.Port, Right: right, Level: lv})
	}
	if len(doorItems) > 5 {
		doorItems = doorItems[:5]
	}
	if nRisk > 0 {
		doorItems = append([]DoorRow{{Text: strconv.Itoa(nRisk) + " 个端口存在中等风险", Right: "风险", Level: "warn"}}, doorItems...)
		if len(doorItems) > 5 {
			doorItems = doorItems[:5]
		}
	}
	doorStatus := "ok"
	doorBadge := strconv.Itoa(len(ports)) + " 个对外端口"
	if nRisk > 0 {
		doorStatus = "warn"
		doorBadge = strconv.Itoa(nRisk) + " 个端口风险"
	}
	doors = append(doors, Door{Key: "door", Name: "第一道 · 门", Sub: "对局域网监听的端口（公网还要看路由器映射）",
		Badge: doorBadge, Status: doorStatus, Items: doorItems})

	// 第二道：锁
	lockItems := []DoorRow{}
	nLock := 0
	for _, it := range pending {
		if it.Door == "lock" {
			lockItems = append(lockItems, DoorRow{Text: it.Title, Right: it.Group, Level: it.Level})
			nLock++
		}
	}
	if len(lockItems) > 5 {
		lockItems = lockItems[:5]
	}
	lockStatus, lockBadge := "ok", "没有发现偏弱项"
	if nLock > 0 {
		lockStatus, lockBadge = "warn", strconv.Itoa(nLock)+" 项偏弱"
	}
	doors = append(doors, Door{Key: "lock", Name: "第二道 · 锁", Sub: "账号和权限够不够硬",
		Badge: lockBadge, Status: lockStatus, Items: lockItems})

	// 第三道：痕迹
	traceItems := []DoorRow{}
	traceStatus, traceBadge := "ok", "正常"
	keysN, _ := authKeysFingerprint()
	if st.Snap != nil {
		if st.Snap.CronHash != cronHash() {
			traceItems = append(traceItems, DoorRow{Text: "计划任务 / 自启动", Right: "有变化", Level: "warn"})
			traceStatus = "warn"
		} else {
			traceItems = append(traceItems, DoorRow{Text: "计划任务 / 自启动", Right: "无变更", Level: "ok"})
		}
		if st.Snap.Keys != keysN {
			traceItems = append(traceItems, DoorRow{Text: "authorized_keys", Right: "有变化", Level: "warn"})
			traceStatus = "warn"
		} else {
			traceItems = append(traceItems, DoorRow{Text: "authorized_keys", Right: "无变更", Level: "ok"})
		}
	} else {
		traceItems = append(traceItems,
			DoorRow{Text: "计划任务 / 自启动", Right: "无变更", Level: "ok"},
			DoorRow{Text: "authorized_keys", Right: "无变更", Level: "ok"})
	}
	ransom := 0
	for _, f := range st.Findings {
		if strings.Contains(f.Rule, "后缀") {
			ransom++
		}
	}
	tr := "无"
	if ransom > 0 {
		tr = strconv.Itoa(ransom) + " 个待隔离"
		traceStatus = "warn"
	}
	traceItems = append(traceItems, DoorRow{Text: "文件批量加密", Right: tr, Level: pick(ransom > 0, "warn", "ok")})
	if traceStatus != "ok" {
		traceBadge = "有变化"
	}
	doors = append(doors, Door{Key: "trace", Name: "第三道 · 痕迹", Sub: "有没有人已经试过/进来过",
		Badge: traceBadge, Status: traceStatus, Items: traceItems})

	watching := 0
	if st.RT.Enabled {
		watching = len(st.RT.Spaces)
	}
	events := st.Blocked
	sort.Slice(events, func(i, j int) bool { return events[i].Time > events[j].Time })
	if len(events) > 20 {
		events = events[:20]
	}
	for i := range doors {
		if doors[i].Items == nil {
			doors[i].Items = []DoorRow{}
		}
	}
	if pending == nil {
		pending = []SecIssue{}
	}
	if hidden == nil {
		hidden = []SecIssue{}
	}
	return SecOverview{
		Score: score, Level: level, LevelText: levelText, Title: title,
		Ports: len(ports), Failed: failedLogins24h(), Quarantine: len(st.Quarantine), Banned: bannedIPs(),
		Doors: doors, Issues: pending, Ignored: hidden, Warnings: warns,
		Checks:   len(all) + 6,
		Realtime: st.RT, Watching: watching, Blocked: len(st.Blocked), Events: events,
		CheckedAt: time.Now().Unix(),
	}
}

func sshKeyCount() int {
	n, _ := authKeysFingerprint()
	return n
}

func apiSecOverview(w http.ResponseWriter, r *http.Request) {
	ok(w, secOverview())
}

func apiSecIgnore(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		fail(w, errString("缺少 id"))
		return
	}
	on := r.URL.Query().Get("on") != "0"
	secMu.Lock()
	if secState.Ignored == nil {
		secState.Ignored = map[string]bool{}
	}
	if on {
		secState.Ignored[id] = true
	} else {
		delete(secState.Ignored, id)
	}
	saveSecStateLocked()
	secMu.Unlock()
	ok(w, map[string]any{"id": id, "ignored": on})
}

// ---------------- 扫描与隔离 ----------------

type scanRule struct {
	Group string `json:"group"`
	Name  string `json:"name"`
	Expr  string `json:"expr"`
}

var scanRules = []scanRule{
	{"webshell 特征", "PHP 木马（eval 执行请求参数）", `(?i)eval\s*\(\s*\$_(POST|GET|REQUEST|COOKIE)`},
	{"webshell 特征", "PHP 木马（assert 执行请求参数）", `(?i)assert\s*\(\s*\$_(POST|GET|REQUEST)`},
	{"webshell 特征", "一句话木马（命令函数直接接请求参数）", `(?i)(system|passthru|shell_exec|popen|proc_open)\s*\(\s*\$_(POST|GET|REQUEST)`},
	{"webshell 特征", "一句话木马（base64 解码请求参数）", `(?i)base64_decode\s*\(\s*\$_(POST|GET|REQUEST)`},
	{"webshell 特征", "preg_replace /e 代码执行", `(?i)preg_replace\s*\(\s*["'].*["']e["']`},
	{"webshell 特征", "回调后门函数调用", `(?i)\$_(POST|GET|REQUEST)\s*\[\s*["']\w+["']\s*\]\s*\(`},
	{"webshell 特征", "JSP 命令执行", `(?i)Runtime\.getRuntime\(\)\.exec\s*\(\s*request\.getParameter`},
	{"webshell 特征", "JSP 一句话木马", `(?i)response\.write\s*\(\s*eval\s*\(\s*request`},
	{"webshell 特征", "JSP 混淆（unescape 注入）", `(?i)document\.write\s*\(\s*unescape\s*\(`},
	{"可疑后缀", "勒索软件加密后缀", `(?i)\.(locked|encrypted|crypted|enc|ransom|wcry|wncry|zepto|locky|cerber|crypt)$`},
	{"可疑后缀", "勒索说明文件", `(?i)^(readme_decrypt|how_to_recover|how_to_decrypt|decrypt_instructions|restore_files)$`},
	{"伪装扩展名", "图片/文档名后面再挂可执行后缀", `(?i)\.(jpe?g|png|gif|bmp|webp|txt|pdf|docx?|xlsx?)\.(php\d?|phtml|jsp|asp|aspx|sh|exe|py)$`},
}

var ransomSuffix = []string{".locked", ".encrypted", ".crypted", ".enc", ".ransom", ".wcry", ".wncry", ".zepto", ".locky", ".cerber", ".crypt"}

var ransomNote = []string{"readme_decrypt", "how_to_recover", "how_to_decrypt", "decrypt_instructions", "restore_files"}

var reDisguise = regexp.MustCompile(`(?i)\.(jpe?g|png|gif|bmp|webp|txt|pdf|docx?|xlsx?)\.(php\d?|phtml|jsp|asp|aspx|sh|exe|py)$`)

var wsCompiled []struct {
	Name string
	Re   *regexp.Regexp
}

func init() {
	for _, r := range scanRules {
		if r.Group != "webshell 特征" {
			continue
		}
		if re, err := regexp.Compile(r.Expr); err == nil {
			wsCompiled = append(wsCompiled, struct {
				Name string
				Re   *regexp.Regexp
			}{r.Name, re})
		}
	}
}

var codeExt = map[string]bool{".php": true, ".php3": true, ".php4": true, ".php5": true, ".phtml": true,
	".jsp": true, ".jspx": true, ".asp": true, ".aspx": true, ".sh": true, ".cgi": true, ".pl": true, ".py": true}

var skipDirs = map[string]bool{"node_modules": true, ".git": true, "@docker": true, "docker": true,
	"#recycle": true, ".Trash": true, "@appdata": true, ".snapshot": true, "lost+found": true}

const eicarSig = `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR`

func checkFileRule(path string, fi os.FileInfo, deep bool) (rule, level string, hit bool) {
	base := strings.ToLower(fi.Name())
	for _, s := range ransomSuffix {
		if strings.HasSuffix(base, s) {
			return "可疑后缀 · 勒索加密", "danger", true
		}
	}
	for _, n := range ransomNote {
		if strings.HasPrefix(base, n) {
			return "可疑后缀 · 勒索说明", "warn", true
		}
	}
	if reDisguise.MatchString(base) {
		return "伪装扩展名", "danger", true
	}
	if !deep || fi.Size() > 4<<20 {
		return "", "", false
	}
	if !codeExt[strings.ToLower(filepath.Ext(base))] && fi.Size() > 1<<20 {
		return "", "", false
	}
	f, err := hostOpen(path)
	if err != nil {
		return "", "", false
	}
	defer f.Close()
	buf := make([]byte, 512<<10)
	n, _ := io.ReadFull(f, buf)
	body := string(buf[:n])
	if strings.Contains(body, eicarSig) {
		return "EICAR 测试样本", "danger", true
	}
	if codeExt[strings.ToLower(filepath.Ext(base))] {
		for _, w := range wsCompiled {
			if w.Re.MatchString(body) {
				return w.Name, "danger", true
			}
		}
	}
	return "", "", false
}

type ScanSpace struct {
	Path     string `json:"path"`
	Label    string `json:"label"`
	Total    uint64 `json:"total"`
	Free     uint64 `json:"free"`
	Selected bool   `json:"selected"`
}

func scanSpaces(sel []string) []ScanSpace {
	set := map[string]bool{}
	for _, s := range sel {
		set[s] = true
	}
	var out []ScanSpace
	for _, d := range diskUsages() {
		if d.Kind == "0-system" || !strings.HasPrefix(d.Mount, "/vol") {
			continue
		}
		out = append(out, ScanSpace{Path: d.Mount, Label: "存储空间" + strings.TrimPrefix(d.Mount, "/vol"),
			Total: d.Total, Free: d.Avail, Selected: len(sel) == 0 || set[d.Mount]})
	}
	return out
}

func runScan(roots []string, maxFiles int) ([]QFile, int, int) {
	var found []QFile
	files, dirs := 0, 0
	for _, root := range roots {
		hostWalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if skipDirs[name] {
					return filepath.SkipDir
				}
				rel, _ := filepath.Rel(root, path)
				if rel != "." && strings.Count(rel, string(os.PathSeparator)) >= 4 {
					return filepath.SkipDir
				}
				dirs++
				return nil
			}
			if files >= maxFiles {
				return filepath.SkipAll
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			files++
			if rule, lv, hit := checkFileRule(path, fi, true); hit {
				found = append(found, QFile{
					ID: randID(), Path: path, Name: fi.Name(), Rule: rule, Level: lv,
					Size: fi.Size(), Time: time.Now().Unix(),
				})
			}
			return nil
		})
	}
	return found, files, dirs
}

func apiSecScanGet(w http.ResponseWriter, r *http.Request) {
	secMu.Lock()
	if pruneQuarantineLocked() || pruneFindingsLocked() {
		saveSecStateLocked()
	}
	secMu.Unlock()
	st := secSnapshotState()
	if st.Findings == nil {
		st.Findings = []QFile{}
	}
	if st.Quarantine == nil {
		st.Quarantine = []QFile{}
	}
	ok(w, map[string]any{
		"rules": scanRules,
		"stats": map[string]any{
			"webshell": len(wsCompiled),
			"suffix":   len(ransomSuffix),
			"note":     len(ransomNote),
			"disguise": 1,
		},
		"spaces":     scanSpaces(st.RT.Spaces),
		"findings":   st.Findings,
		"quarantine": st.Quarantine,
		"last_scan":  st.LastScan,
		"scan_files": st.ScanFiles,
		"scan_dirs":  st.ScanDirs,
		"scan_hits":  st.ScanHits,
		"realtime":   st.RT,
	})
}

func apiSecScanRun(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Spaces []string `json:"spaces"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	spaces := body.Spaces
	if len(spaces) == 0 {
		for _, s := range scanSpaces(nil) {
			spaces = append(spaces, s.Path)
		}
	}
	start := time.Now()
	found, files, dirs := runScan(spaces, 30000)
	// 设置里勾了「命中后自动隔离」：扫描完直接移进隔离区，不用一条条点
	autoQ := getSettings().AutoQuarantine
	secMu.Lock()
	if autoQ && len(found) > 0 {
		kept := make([]QFile, 0, len(found))
		for _, f := range found {
			if safe, err := moveInto(f.Path); err == nil {
				f.Safe = safe
				f.Time = time.Now().Unix()
				secState.Quarantine = append([]QFile{f}, secState.Quarantine...)
				continue
			}
			kept = append(kept, f)
		}
		found = kept
	}
	secState.Findings = found
	secState.LastScan = time.Now().Unix()
	secState.ScanFiles = files
	secState.ScanDirs = dirs
	secState.ScanHits = len(found)
	saveSecStateLocked()
	secMu.Unlock()
	if len(found) > 0 {
		addNotify("danger", "扫描发现可疑文件", "共 "+strconv.Itoa(len(found))+" 个文件命中特征，去隔离区处理。", "security?tab=scan", "scan:"+strconv.Itoa(len(found)))
	}
	ok(w, map[string]any{
		"findings": found, "files": files, "dirs": dirs,
		"duration": time.Since(start).Round(time.Millisecond).String(),
	})
}

func quarantineDir() string {
	p := dataPath("quarantine")
	_ = hostMkdirAll(p, 0o700)
	return p
}

func moveInto(p string) (string, error) {
	dst := filepath.Join(quarantineDir(), strconv.FormatInt(time.Now().Unix(), 10)+"_"+randID()+"_"+filepath.Base(p))
	if err := os.Rename(p, dst); err == nil {
		_ = os.Chmod(dst, 0o600)
		return dst, nil
	}
	src, err := hostOpen(p)
	if err != nil {
		return "", err
	}
	defer src.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return "", err
	}
	out.Close()
	_ = hostRemove(p)
	return dst, nil
}

func apiSecQuarantine(w http.ResponseWriter, r *http.Request) {
	action := r.URL.Query().Get("action")
	id := r.URL.Query().Get("id")
	secMu.Lock()
	defer secMu.Unlock()

	idx := -1
	for i, f := range secState.Findings {
		if f.ID == id {
			idx = i
			break
		}
	}
	switch action {
	case "take":
		if idx < 0 {
			fail(w, errString("文件不在待处理列表里"))
			return
		}
		f := secState.Findings[idx]
		safe, err := moveInto(f.Path)
		if err != nil {
			fail(w, err)
			return
		}
		f.Safe = safe
		f.Time = time.Now().Unix()
		secState.Quarantine = append([]QFile{f}, secState.Quarantine...)
		secState.Findings = append(secState.Findings[:idx], secState.Findings[idx+1:]...)
		saveSecStateLocked()
		ok(w, map[string]any{"quarantined": f})
	case "drop":
		if idx >= 0 {
			secState.Findings = append(secState.Findings[:idx], secState.Findings[idx+1:]...)
			saveSecStateLocked()
		}
		ok(w, map[string]any{"dropped": id})
	case "restore":
		for i, f := range secState.Quarantine {
			if f.ID == id {
				if err := os.Rename(f.Safe, f.Path); err != nil {
					fail(w, err)
					return
				}
				secState.Quarantine = append(secState.Quarantine[:i], secState.Quarantine[i+1:]...)
				saveSecStateLocked()
				ok(w, map[string]any{"restored": f.Path})
				return
			}
		}
		fail(w, errString("隔离区里没有这个文件"))
	case "delete":
		for i, f := range secState.Quarantine {
			if f.ID == id {
				_ = hostRemove(f.Safe)
				secState.Quarantine = append(secState.Quarantine[:i], secState.Quarantine[i+1:]...)
				saveSecStateLocked()
				ok(w, map[string]any{"deleted": id})
				return
			}
		}
		fail(w, errString("隔离区里没有这个文件"))
	default:
		fail(w, errString("未知操作"))
	}
}

// ---------------- 实时防护 ----------------

func apiSecRealtime(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		st := secSnapshotState()
		if st.RT.Spaces == nil {
			st.RT.Spaces = []string{}
		}
		if st.RT.Excludes == nil {
			st.RT.Excludes = []string{}
		}
		if st.Blocked == nil {
			st.Blocked = []BlockEvent{}
		}
		ok(w, map[string]any{
			"conf":     st.RT,
			"spaces":   scanSpaces(st.RT.Spaces),
			"blocked":  st.Blocked,
			"watching": watchingCount(st.RT),
		})
		return
	}
	var c RealtimeConf
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
		fail(w, err)
		return
	}
	if c.Freq <= 0 {
		c.Freq = 200
	}
	c.SavedAt = time.Now().Unix()
	secMu.Lock()
	secState.RT = c
	saveSecStateLocked()
	secMu.Unlock()
	if c.Enabled {
		addNotify("ok", "实时防护已开启", "正在盯着 "+strconv.Itoa(len(c.Spaces))+" 个存储空间，命中特征会立刻隔离。", "security?tab=realtime", "rt-on")
	}
	ok(w, c)
}

// watchPass 一轮实时检查：只看最近 20 秒内改动过的文件，名字规则先过一遍，代码文件再看内容
func watchPass(c RealtimeConf) int {
	cut := time.Now().Add(-20 * time.Second)
	hits := 0
	for _, root := range c.Spaces {
		if _, err := hostStat(root); err != nil {
			continue
		}
		skip := map[string]bool{}
		for _, ex := range c.Excludes {
			skip[filepath.Clean(ex)] = true
		}
		files := 0
		hostWalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if skipDirs[d.Name()] {
					return filepath.SkipDir
				}
				if skip[filepath.Clean(path)] {
					return filepath.SkipDir
				}
				rel, _ := filepath.Rel(root, path)
				if rel != "." && strings.Count(rel, string(os.PathSeparator)) >= 4 {
					return filepath.SkipDir
				}
				return nil
			}
			if files > 5000 || hits >= c.Freq {
				return filepath.SkipAll
			}
			files++
			fi, err := d.Info()
			if err != nil || fi.ModTime().Before(cut) {
				return nil
			}
			rule, lv, hit := checkFileRule(path, fi, true)
			if !hit {
				return nil
			}
			safe, err := moveInto(path)
			if err != nil {
				return nil
			}
			hits++
			secMu.Lock()
			secState.Blocked = append([]BlockEvent{{ID: randID(), Path: path, Rule: rule, Time: time.Now().Unix()}}, secState.Blocked...)
			secState.Quarantine = append([]QFile{{ID: randID(), Path: path, Name: fi.Name(), Rule: rule,
				Level: lv, Size: fi.Size(), Time: time.Now().Unix(), Safe: safe}}, secState.Quarantine...)
			if len(secState.Blocked) > 100 {
				secState.Blocked = secState.Blocked[:100]
			}
			saveSecStateLocked()
			secMu.Unlock()
			addNotify("danger", "实时防护拦下文件", fi.Name()+" 命中「"+rule+"」，已移入隔离区。", "security?tab=scan", "rt:"+path)
			return nil
		})
	}
	return hits
}

func startRealtimeWatcher() {
	go func() {
		time.Sleep(20 * time.Second)
		for {
			st := secSnapshotState()
			if st.RT.Enabled && len(st.RT.Spaces) > 0 {
				watchPass(st.RT)
			}
			time.Sleep(30 * time.Second)
		}
	}()
}

// startTimelineCron 每天 04:10 自动核对一次；关机错过的，开机后补
func startTimelineCron() {
	go func() {
		time.Sleep(90 * time.Second)
		for {
			now := time.Now()
			st := secSnapshotState()
			need := st.Snap == nil
			if !need && now.Hour() == 4 && now.Minute() >= 10 && now.Minute() < 45 {
				day := now.Format("2006-01-02")
				got := false
				for _, d := range st.Timeline {
					if d.Day == day {
						got = true
					}
				}
				need = !got
			}
			if need {
				runTimelineCheck()
			}
			time.Sleep(10 * time.Minute)
		}
	}()
}

// ---------------- 变化时间线 ----------------

func apiSecTimeline(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		entries := runTimelineCheck()
		ok(w, map[string]any{"entries": entries, "timeline": secSnapshotState().Timeline})
		return
	}
	st := secSnapshotState()
	tl := st.Timeline
	if tl == nil {
		tl = []TLDay{}
	}
	ok(w, map[string]any{
		"timeline": tl,
		"snap":     st.Snap,
	})
}

// watchingCount 实时防护实际在盯的存储空间数量
func watchingCount(c RealtimeConf) int {
	if !c.Enabled {
		return 0
	}
	return len(c.Spaces)
}
