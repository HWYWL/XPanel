package main

// 主机总览：一次取回所有已保存远端主机的实时概况，给客户端首页的「我的主机」用。
//
// 和 /api/overview 的区别：那个只读「当前数据源」，每台机器的数据要靠切换才能看到；
// 这里一次性把每台都探一遍，但不改变当前数据源——点卡片进哪台，是前端另外调的 host/select。
//
// 采集方式刻意做成一跳：连一台机器，跑一个脚本，脚本里 sleep 0.35 秒采两次 /proc/stat
// 与 /proc/net/dev，一次算出差分。多一次 SSH 会话就多一次认证，NAS / 路由器上很贵。
// 连接按主机缓存复用（空闲 2 分钟回收），避免每 5 秒一次认证把 sshd 日志刷满。

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

type hostCardDisk struct {
	Mount   string  `json:"mount"`
	Percent float64 `json:"percent"`
	Used    int64   `json:"used"`
	Total   int64   `json:"total"`
}

type hostCard struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Addr     string         `json:"addr"`
	User     string         `json:"user"`
	Kind     string         `json:"kind"`
	Group    string         `json:"group,omitempty"`
	Current  bool           `json:"current"`
	Online   bool           `json:"online"`
	Err      string         `json:"err,omitempty"`
	CPU      float64        `json:"cpu"`
	MemUsed  int64          `json:"mem_used"`
	MemTotal int64          `json:"mem_total"`
	MemPct   float64        `json:"mem_pct"`
	Mounts   int            `json:"mounts"`
	Disks    []hostCardDisk `json:"disks"`
	Rx       float64        `json:"rx"` // 字节/秒
	Tx       float64        `json:"tx"`
	Kernel   string         `json:"kernel,omitempty"`
	Uptime   int64          `json:"uptime,omitempty"`
	Load     string         `json:"load,omitempty"`
	OS       string         `json:"os,omitempty"`      // 卡片头像用的系统图标名（assets/os/<OS>.svg）
	OSName   string         `json:"os_name,omitempty"` // 发行版全名，鼠标悬停时给个准话
	ProbeMS  int64          `json:"probe_ms,omitempty"`
}

/* ---------------- 连接池 ---------------- */

type pooledConn struct {
	cli *ssh.Client
	at  time.Time
}

var connPool = struct {
	mu sync.Mutex
	m  map[string]*pooledConn
}{m: map[string]*pooledConn{}}

func poolTake(id string) *ssh.Client {
	connPool.mu.Lock()
	defer connPool.mu.Unlock()
	if c := connPool.m[id]; c != nil {
		c.at = time.Now()
		return c.cli
	}
	return nil
}

func poolPut(id string, cli *ssh.Client) {
	connPool.mu.Lock()
	if old := connPool.m[id]; old != nil && old.cli != cli {
		go old.cli.Close()
	}
	connPool.m[id] = &pooledConn{cli: cli, at: time.Now()}
	connPool.mu.Unlock()
}

func poolDrop(id string, cli *ssh.Client) {
	connPool.mu.Lock()
	if c := connPool.m[id]; c != nil && (cli == nil || c.cli == cli) {
		delete(connPool.m, id)
		connPool.mu.Unlock()
		if c.cli != nil {
			go c.cli.Close()
		}
		return
	}
	connPool.mu.Unlock()
	if cli != nil {
		go cli.Close()
	}
}

// poolSweep 回收闲置连接：一台机器两分钟没看过就不必再占着一条 SSH
func poolSweep() {
	limit := time.Now().Add(-2 * time.Minute)
	connPool.mu.Lock()
	var dead []*ssh.Client
	for id, c := range connPool.m {
		if c.at.Before(limit) {
			dead = append(dead, c.cli)
			delete(connPool.m, id)
		}
	}
	connPool.mu.Unlock()
	for _, c := range dead {
		go c.Close()
	}
}

/* ---------------- 采集脚本 ----------------
   只依赖 POSIX sh + busybox，OpenWrt / iStoreOS / Debian / Alpine 都能跑。
   两段采样之间 sleep 0.35s：CPU 与网络速率都得靠两次读数相减。 */

const hostCardScript = `export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH
echo '@@META'
uname -r 2>/dev/null
cut -d' ' -f1 /proc/uptime 2>/dev/null
cut -d' ' -f1-3 /proc/loadavg 2>/dev/null
echo '@@CPU1'
grep '^cpu ' /proc/stat 2>/dev/null
echo '@@NET1'
cat /proc/net/dev 2>/dev/null
sleep 0.35
echo '@@CPU2'
grep '^cpu ' /proc/stat 2>/dev/null
echo '@@NET2'
cat /proc/net/dev 2>/dev/null
echo '@@MEM'
grep -E '^(MemTotal|MemAvailable|MemFree|Buffers|Cached):' /proc/meminfo 2>/dev/null
echo '@@DF'
df -P -k 2>/dev/null
echo '@@OS'
uname -s 2>/dev/null
if [ -r /etc/os-release ]; then . /etc/os-release 2>/dev/null; fi
echo "id=$ID"
echo "like=$ID_LIKE"
echo "name=$PRETTY_NAME"
echo '@@END'
`

// runScript 在一条连接上跑脚本；超时就关会话，不让首页被一台慢机器挂住
func runScript(cli *ssh.Client, script string, timeout time.Duration) (string, error) {
	sess, err := cli.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()

	type res struct {
		out []byte
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := sess.Output(script)
		done <- res{out, err}
	}()
	select {
	case r := <-done:
		if r.err != nil && len(r.out) == 0 {
			return "", r.err
		}
		return string(r.out), nil
	case <-time.After(timeout):
		_ = sess.Signal(ssh.SIGKILL)
		return "", errors.New("采集超时（目标机没响应）")
	}
}

/* ---------------- 解析 ---------------- */

func splitSections(out string) map[string]string {
	sec := map[string]string{}
	cur := ""
	var b strings.Builder
	flush := func() {
		if cur != "" {
			sec[cur] = b.String()
		}
		b.Reset()
	}
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "@@") {
			flush()
			cur = strings.TrimPrefix(t, "@@")
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	flush()
	return sec
}

type cpuTimes struct{ total, idle float64 }

func parseCPULine(s string) cpuTimes {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) < 5 {
		return cpuTimes{}
	}
	var t cpuTimes
	for i := 1; i < len(f) && i <= 9; i++ {
		v, err := strconv.ParseFloat(f[i], 64)
		if err != nil {
			continue
		}
		// guest / guest_nice 已经算在 user / nice 里，重复相加会算出负的空闲
		if i >= 9 {
			continue
		}
		t.total += v
		if i == 4 || i == 5 { // idle + iowait
			t.idle += v
		}
	}
	return t
}

func cardCPUPercent(s1, s2 cpuTimes) float64 {
	dt := s2.total - s1.total
	if dt <= 0 {
		return 0
	}
	busy := dt - (s2.idle - s1.idle)
	p := busy / dt * 100
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func netBytes(s string) (rx, tx float64) {
	for _, line := range strings.Split(s, "\n") {
		i := strings.Index(line, ":")
		if i < 0 {
			continue
		}
		name := strings.TrimSpace(line[:i])
		if name == "" || name == "lo" || name == "Inter-" || name == "face" {
			continue
		}
		f := strings.Fields(line[i+1:])
		if len(f) < 9 {
			continue
		}
		r, err1 := strconv.ParseFloat(f[0], 64)
		t, err2 := strconv.ParseFloat(f[8], 64)
		if err1 != nil || err2 != nil {
			continue
		}
		rx += r
		tx += t
	}
	return rx, tx
}

type memInfo struct{ total, avail int64 }

func parseMem(s string) memInfo {
	var m memInfo
	var free, buffers, cached int64
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSuffix(f[0], ":") {
		case "MemTotal":
			m.total = v * 1024
		case "MemAvailable":
			m.avail = v * 1024
		case "MemFree":
			free = v * 1024
		case "Buffers":
			buffers = v * 1024
		case "Cached":
			cached = v * 1024
		}
	}
	if m.avail == 0 && m.total > 0 { // 老内核没有 MemAvailable
		m.avail = free + buffers + cached
	}
	return m
}

// 伪文件系统与启动分区不进卡片：它们的「满」不代表机器有事
func skipMount(mount string) bool {
	if mount == "" {
		return true
	}
	if mount == "/boot" || strings.HasPrefix(mount, "/boot/") {
		return true
	}
	for _, p := range []string{"/dev", "/run", "/sys", "/proc", "/snap", "/var/lib/docker/overlay2"} {
		if mount == p || strings.HasPrefix(mount, p+"/") {
			return true
		}
	}
	return false
}

func parseDF(s string) (disks []hostCardDisk, mounts int) {
	seen := map[string]bool{}
	for i, line := range strings.Split(s, "\n") {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		_, err1 := strconv.ParseInt(f[1], 10, 64) // 第二列是总块数，但含 reserved，实际用 used+avail
		used, err2 := strconv.ParseInt(f[2], 10, 64)
		avail, err3 := strconv.ParseInt(f[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		mount := strings.Join(f[5:], " ")
		if skipMount(mount) || seen[mount] {
			continue
		}
		seen[mount] = true
		mounts++
		// df 的 1K 块；total 用 used+avail，避免 reserved 块让百分比永远到不了 100
		t := (used + avail) * 1024
		if t < 1<<20 {
			continue
		}
		p := 0.0
		if t > 0 {
			p = float64(used*1024) / float64(t) * 100
		}
		disks = append(disks, hostCardDisk{Mount: mount, Percent: cardRound1(p), Used: used * 1024, Total: t})
	}
	// 根分区优先，其次按容量从大到小 —— 卡片上先看到的应当是最要紧的那块
	cardSortDisks(disks)
	if len(disks) > 2 {
		disks = disks[:2]
	}
	return disks, mounts
}

func cardSortDisks(d []hostCardDisk) {
	for i := 1; i < len(d); i++ {
		for j := i; j > 0; j-- {
			a, b := d[j-1], d[j]
			swap := false
			if (a.Mount == "/") != (b.Mount == "/") {
				swap = b.Mount == "/"
			} else if a.Total != b.Total {
				swap = b.Total > a.Total
			}
			if !swap {
				break
			}
			d[j-1], d[j] = d[j], d[j-1]
		}
	}
}

func cardRound1(v float64) float64 { return float64(int64(v*10+0.5)) / 10 }

/* ---------------- 系统图标 ----------------
   卡片头像用发行版的官方图标（文件在 web/assets/os/）。/etc/os-release 的 ID 优先；
   没有自己图标的发行版（Armbian、iStoreOS 这类）退回 ID_LIKE 的家系，
   再不行就 Tux —— 总比显示名字首字母有信息量。 */

func osBrandByID(id string) string {
	switch id {
	case "ubuntu", "pop", "pop-os", "elementary", "zorin", "linuxmint", "kali", "deepin", "uos", "kylin":
		return "ubuntu"
	case "debian", "raspbian":
		return "debian"
	case "fedora":
		return "fedora"
	case "rhel", "redhat":
		return "redhat"
	case "centos":
		return "centos"
	case "rocky":
		return "rocky"
	case "almalinux", "alma":
		return "alma"
	case "opensuse", "opensuse-leap", "opensuse-tumbleweed", "opensuse-slowroll", "suse", "sles":
		return "opensuse"
	case "alpine":
		return "alpine"
	case "arch", "archarm", "manjaro", "endeavouros":
		return "arch"
	case "freebsd":
		return "freebsd"
	case "windows":
		return "windows"
	case "amzn", "amazonlinux":
		return "amazonlinux"
	case "ol", "oraclelinux":
		return "oraclelinux"
	case "mariner", "azurelinux":
		return "azurelinux"
	case "alinux", "aliyun", "alibabacloudlinux":
		return "alibabacloudlinux"
	case "tlinux", "tencentos":
		return "tencentos"
	case "openwrt", "lede", "immortalwrt", "istoreos", "qwrt":
		return "openwrt"
	case "armbian":
		return "armbian"
	case "linux", "gnu/linux":
		return "linux"
	}
	return ""
}

func cardOSBrand(kernel, id, like, name string) string {
	// Armbian 的 os-release 写的是 ID=debian（它就是 Debian 重打包），
	// 只有 PRETTY_NAME 里留着 Armbian；OpenWrt 系同理，先看名字再看 ID。
	low := strings.ToLower(name)
	switch {
	case strings.Contains(low, "armbian"):
		return "armbian"
	case strings.Contains(low, "openwrt"), strings.Contains(low, "istoreos"),
		strings.Contains(low, "qwrt"), strings.Contains(low, "immortalwrt"), strings.Contains(low, "lede"):
		return "openwrt"
	}
	if b := osBrandByID(id); b != "" {
		return b
	}
	for _, k := range strings.FieldsFunc(like, func(r rune) bool { return r == ' ' || r == ',' }) {
		if b := osBrandByID(k); b != "" {
			return b
		}
	}
	switch strings.ToLower(strings.TrimSpace(kernel)) {
	case "freebsd", "openbsd", "netbsd":
		return "freebsd"
	case "windows", "mingw", "cygwin":
		return "windows"
	case "linux":
		return "linux"
	}
	return "" // 认不出来就还是首字母，不硬凑一个图标
}

// cardOS 读 @@OS 段：一行 uname -s，之后是 os-release 里挑出来的三个键
func cardOS(sec string) (kernel, id, like, name string) {
	for i, line := range strings.Split(sec, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if i == 0 && !strings.Contains(t, "=") {
			kernel = t
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		switch k {
		case "id":
			id = strings.ToLower(v)
		case "like":
			like = strings.ToLower(v)
		case "name":
			name = v
		}
	}
	return
}

/* ---------------- 单台采集 ---------------- */

// probeHost 连上（或复用）一台主机，取回一张卡片。失败时返回带 Err 的卡片而不是 error：
// 首页要的是「这台连不上」，不是整页报错。
func probeHost(h SshHost) hostCard {
	c := hostCard{
		ID: h.ID, Name: h.Name, Addr: h.Host, User: h.User, Kind: h.Kind, Group: h.Group,
		Current: h.ID == srcID(),
	}
	if h.Port > 0 && h.Port != 22 {
		c.Addr = fmt.Sprintf("%s:%d", h.Host, h.Port)
	}
	t0 := time.Now()

	cli := poolTake(h.ID)
	fresh := false
	if cli == nil {
		var err error
		cli, err = sshDialOpt(h, false)
		if err != nil {
			c.Err = err.Error()
			return c
		}
		fresh = true
	}
	out, err := runScript(cli, hostCardScript, 8*time.Second)
	if err != nil && !fresh {
		// 复用的连接可能已经被对端掐了（NAT 超时、重启）：丢掉落重连一次
		poolDrop(h.ID, cli)
		cli, err = sshDialOpt(h, false)
		if err != nil {
			c.Err = err.Error()
			return c
		}
		fresh = true
		out, err = runScript(cli, hostCardScript, 8*time.Second)
	}
	if err != nil {
		poolDrop(h.ID, cli)
		c.Err = err.Error()
		return c
	}
	poolPut(h.ID, cli)
	c.ProbeMS = time.Since(t0).Milliseconds()

	sec := splitSections(out)
	if _, ok := sec["END"]; !ok {
		c.Err = "目标机返回的数据不完整（可能是极简 shell）"
		return c
	}
	c.Online = true

	meta := strings.Fields(sec["META"])
	if len(meta) >= 1 {
		c.Kernel = meta[0]
	}
	if len(meta) >= 2 {
		if f, err := strconv.ParseFloat(meta[1], 64); err == nil {
			c.Uptime = int64(f)
		}
	}
	if len(meta) >= 5 {
		c.Load = strings.Join(meta[2:5], " ")
	}

	c1, c2 := parseCPULine(sec["CPU1"]), parseCPULine(sec["CPU2"])
	c.CPU = cardRound1(cardCPUPercent(c1, c2))

	rx1, tx1 := netBytes(sec["NET1"])
	rx2, tx2 := netBytes(sec["NET2"])
	const dt = 0.35
	if rx2 >= rx1 {
		c.Rx = (rx2 - rx1) / dt
	}
	if tx2 >= tx1 {
		c.Tx = (tx2 - tx1) / dt
	}

	m := parseMem(sec["MEM"])
	c.MemTotal = m.total
	c.MemUsed = m.total - m.avail
	if c.MemUsed < 0 {
		c.MemUsed = 0
	}
	if m.total > 0 {
		c.MemPct = cardRound1(float64(c.MemUsed) / float64(m.total) * 100)
	}

	c.Disks, c.Mounts = parseDF(sec["DF"])
	if c.Disks == nil {
		c.Disks = []hostCardDisk{}
	}

	if osSec, ok := sec["OS"]; ok {
		k, id, like, name := cardOS(osSec)
		c.OS = cardOSBrand(k, id, like, name)
		c.OSName = name
	}
	return c
}

/* ---------------- 缓存与并发 ---------------- */

// 每台主机一份状态：值 + 采样时间 + 「正在采」标记。
// 有旧值时立刻返回旧值、后台补新的（首页因此不会因为某台机器慢而卡住）；
// 没有任何值时这一次请求等它采完，首屏才有内容可画。
type cardState struct {
	mu   sync.Mutex
	card hostCard
	at   time.Time
	busy bool
}

var (
	cardMu     sync.Mutex
	cardState_ = map[string]*cardState{}
	probeSem   = make(chan struct{}, 8) // 同时最多连 8 台：再多也只是互相抢认证
)

func cardStateFor(id string) *cardState {
	cardMu.Lock()
	defer cardMu.Unlock()
	s := cardState_[id]
	if s == nil {
		s = &cardState{}
		cardState_[id] = s
	}
	return s
}

func (s *cardState) snapshot() (hostCard, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.card, s.at, s.busy
}

func (s *cardState) probe(h SshHost) hostCard {
	s.mu.Lock()
	if s.card.ID != "" && cardFresh(s.card, time.Since(s.at)) {
		c := s.card
		s.mu.Unlock()
		return c
	}
	if s.busy {
		c := s.card
		s.mu.Unlock()
		return c
	}
	old, hasValue := s.card, s.card.ID != ""
	s.busy = true
	s.mu.Unlock()

	finish := func(c hostCard) {
		s.mu.Lock()
		// 掉线那一轮采不到系统：沿用上一次认出来的图标，别让头像在能连/连不上之间换脸
		if c.OS == "" && s.card.OS != "" {
			c.OS, c.OSName = s.card.OS, s.card.OSName
		}
		s.card, s.at, s.busy = c, time.Now(), false
		s.mu.Unlock()
	}

	if hasValue {
		// 有上一轮的值：这一轮后台补，请求立刻返回旧值——某台机器慢不该卡住整页
		go func() {
			probeSem <- struct{}{}
			c := probeHost(h)
			<-probeSem
			finish(c)
		}()
		return old
	}

	probeSem <- struct{}{}
	c := probeHost(h)
	<-probeSem
	finish(c)
	return c
}

// cardFresh 在线机器 4 秒内复用（前端 5 秒一轮，等于每轮都是新值但不多连一次）；
// 连不上的 15 秒内不再重试。
func cardFresh(c hostCard, age time.Duration) bool {
	if c.Online {
		return age < 4*time.Second
	}
	return age < 15*time.Second
}

// hostCards 并行探所有远端主机；每台的失败都收敛成卡片上的 Err，不影响别的机器
func hostCards() []hostCard {
	hosts := sshHostList()
	list := make([]SshHost, 0, len(hosts))
	for _, h := range hosts {
		if h.Kind == "local" {
			continue // 客户端本地没有可读的系统数据，卡片上只会是一排 0
		}
		list = append(list, h)
	}

	cards := make([]hostCard, len(list))
	var wg sync.WaitGroup
	for i, h := range list {
		wg.Add(1)
		go func(i int, h SshHost) {
			defer wg.Done()
			c := cardStateFor(h.ID).probe(h)
			if c.ID == "" { // 兜底：极端情况下没采到也要有可点的卡片
				c = hostCard{ID: h.ID, Name: h.Name, Addr: h.Host, User: h.User, Kind: h.Kind, Group: h.Group}
			}
			c.Current = h.ID == srcID()
			cards[i] = c
		}(i, h)
	}
	wg.Wait()
	go poolSweep()
	return cards
}

func apiHostsOverview(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{
		"hosts": hostCards(),
		"at":    time.Now().Unix(),
		"src":   srcStatus(),
	})
}

// 后台预热：客户端一打开就该看到卡片，而不是先看一轮转圈。
// 只在客户端形态（桌面版）预热——服务器形态的面板没有「我的主机」页，
// 提前去连一堆主机只是白开连接。
func warmHostCards() {
	go func() {
		time.Sleep(3 * time.Second)
		if !clientMode {
			return
		}
		if len(sshHostList()) <= 1 {
			return // 只有「本机」，没有远端主机要探
		}
		hostCards()
	}()
}
