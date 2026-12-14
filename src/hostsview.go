package main

// 主机总览：一次取回所有已保存远端主机的实时概况，给客户端首页的「我的主机」用。
//
// 和 /api/overview 的区别：那个只读「当前数据源」，每台机器的数据要靠切换才能看到；
// 这里一次性把每台都探一遍，但不改变当前数据源——点卡片进哪台，是前端另外调的 host/select。
//
// 采集方式刻意做成一跳：连一台机器，跑一个脚本，脚本里等一小会儿再采第二次 /proc/stat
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
	Parts   int     `json:"parts,omitempty"` // 这块盘上算进来的分区数（>1 时卡片上标一下）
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
	CPUStale bool           `json:"-"` // 这一轮 CPU 采样没采准（两次读数太近），沿用上一轮的值
	MemUsed  int64          `json:"mem_used"`
	MemTotal int64          `json:"mem_total"`
	MemPct   float64        `json:"mem_pct"`
	DisksN   int            `json:"disks_n"` // 块数：一块盘分几个区也算一块
	Disks    []hostCardDisk `json:"disks"`
	Rx       float64        `json:"rx"` // 字节/秒
	Tx       float64        `json:"tx"`
	Kernel   string         `json:"kernel,omitempty"`
	Uptime   int64          `json:"uptime,omitempty"`
	Load     string         `json:"load,omitempty"`
	OS       string         `json:"os,omitempty"`      // 卡片头像用的系统图标名（assets/os/<OS>.svg）
	OSName   string         `json:"os_name,omitempty"` // 发行版全名，鼠标悬停时给个准话
	OSVer    string         `json:"os_ver,omitempty"`  // 头像下面那行短版本，如「Debian 12」
	ProbeMS  int64          `json:"probe_ms,omitempty"`
}

/* ---------------- 连接池 ---------------- */

type pooledConn struct {
	cli    *ssh.Client
	at     time.Time
	target string // 这条连接是连到哪个 用户@地址:端口 的
}

var connPool = struct {
	mu sync.Mutex
	m  map[string]*pooledConn
}{m: map[string]*pooledConn{}}

// 连接池按主机 id 存，但 id 不变、地址变了（改了 IP / 端口 / 账号）时
// 复用旧连接就会继续读到上一台机器的数据，卡片还显示在线 —— 必须按目标比对。
func poolTarget(h SshHost) string {
	return fmt.Sprintf("%s@%s:%d", h.User, h.Host, h.Port)
}

func poolTake(id, target string) *ssh.Client {
	connPool.mu.Lock()
	c := connPool.m[id]
	if c == nil {
		connPool.mu.Unlock()
		return nil
	}
	if target != "" && c.target != target {
		delete(connPool.m, id)
		connPool.mu.Unlock()
		go c.cli.Close()
		return nil
	}
	c.at = time.Now()
	connPool.mu.Unlock()
	return c.cli
}

func poolPut(id, target string, cli *ssh.Client) {
	connPool.mu.Lock()
	if old := connPool.m[id]; old != nil && old.cli != cli {
		go old.cli.Close()
	}
	connPool.m[id] = &pooledConn{cli: cli, at: time.Now(), target: target}
	connPool.mu.Unlock()
}

// poolDropID 配置改了就主动丢掉这台机器的连接与卡片缓存，别等它自己过期
func poolDropID(id string) {
	connPool.mu.Lock()
	c := connPool.m[id]
	if c != nil {
		delete(connPool.m, id)
	}
	connPool.mu.Unlock()
	if c != nil && c.cli != nil {
		go c.cli.Close()
	}
	cardDrop(id)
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
   两段采样之间要真等一下：CPU 与网络速率都得靠两次读数相减。
   间隔秒数由脚本自己报（@@NAP），下面按报上来的数算，不能写死 ——
   写死 0.35 而实际等了 1 秒时，网速会虚高近 3 倍。 */

// hostCardScript 一张卡片要的全部读数。Linux/OpenWrt 走 /proc；
// macOS 没有 /proc，用 sysctl / vm_stat / netstat 填出同样的段落格式，
// 这样下面的解析逻辑一行都不用改。
const hostCardScript = `export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH
K=$(uname -s 2>/dev/null)
echo '@@META'
if [ "$K" = "Darwin" ]; then
  uname -r 2>/dev/null
  bt=$(sysctl -n kern.boottime 2>/dev/null | sed -n 's/^{ sec = \([0-9]*\).*/\1/p')
  if [ -n "$bt" ]; then echo $(( $(date +%s) - bt )); else echo 0; fi
  sysctl -n vm.loadavg 2>/dev/null | tr -d '{}'
else
  cut -d' ' -f1 /proc/uptime 2>/dev/null
  cut -d' ' -f1-3 /proc/loadavg 2>/dev/null
fi
echo '@@CPU1'
if [ "$K" = "Darwin" ]; then
  echo "cpu 0 0 0 0"
else
  grep '^cpu ' /proc/stat 2>/dev/null
fi
echo '@@NET1'
if [ "$K" = "Darwin" ]; then
  netstat -ib 2>/dev/null | awk 'NR>1 && $1!="lo0" { print $1": " $7 " 0 0 0 0 0 0 0 " $10 " 0 0 0 0 0 0 0" }' | sort -u
else
  cat /proc/net/dev 2>/dev/null
fi
# 采样窗：Linux 用整秒，和 htop / 首页同一个量级 —— 0.35 秒的窗在突发负载下
# 会把 25% 读成 80%+；也顺带绕开「有的 busybox sleep 不收小数」的坑。
# macOS 的 CPU 来自 top 自己的 1 秒窗，这里只需给网速一个间隔，0.35 秒即可。
if [ "$K" = "Darwin" ]; then NAP=0.35; else NAP=1; fi
sleep "$NAP"
echo '@@NAP'
echo "$NAP"
echo '@@CPU2'
if [ "$K" = "Darwin" ]; then
  # macOS 没有 kern.cp_time：top -l 2 的第二帧才是真占用（第一帧是开机以来的均值）。
  # 结果编成「总计 100、其中 idle 若干」两列，解析那边照旧两次采样做差。
  idle=$(top -l 2 -n 0 -s 1 2>/dev/null | awk '/CPU usage/{l=$0} END{print l}' | sed -n 's/.*, \([0-9.]*\)% idle.*/\1/p')
  if [ -n "$idle" ]; then
    busy=$(awk -v i="$idle" 'BEGIN{b=100-i; if(b<0)b=0; if(b>100)b=100; printf "%d", b+0.5}')
  else
    ncpu=$(sysctl -n hw.ncpu 2>/dev/null)
    [ -z "$ncpu" ] && ncpu=1
    busy=$(ps -A -o pcpu= 2>/dev/null | awk -v n="$ncpu" '{s+=$1} END{printf "%d", s/n}')
    [ -z "$busy" ] && busy=0
    [ "$busy" -gt 100 ] && busy=100
  fi
  echo "cpu $busy 0 0 $(( 100 - busy ))"
else
  grep '^cpu ' /proc/stat 2>/dev/null
fi
echo '@@NET2'
if [ "$K" = "Darwin" ]; then
  netstat -ib 2>/dev/null | awk 'NR>1 && $1!="lo0" { print $1": " $7 " 0 0 0 0 0 0 0 " $10 " 0 0 0 0 0 0 0" }' | sort -u
else
  cat /proc/net/dev 2>/dev/null
fi
echo '@@MEM'
if [ "$K" = "Darwin" ]; then
  tot=$(sysctl -n hw.memsize 2>/dev/null)
  pagesz=$(sysctl -n hw.pagesize 2>/dev/null)
  vmstat=$(vm_stat 2>/dev/null)
  free=$(echo "$vmstat" | sed -n 's/^Pages free: *\([0-9]*\)\./\1/p')
  inactive=$(echo "$vmstat" | sed -n 's/^Pages inactive: *\([0-9]*\)\./\1/p')
  spec=$(echo "$vmstat" | sed -n 's/^Pages speculative: *\([0-9]*\)\./\1/p')
  purge=$(echo "$vmstat" | sed -n 's/^Pages purgeable: *\([0-9]*\)\./\1/p')
  if [ -n "$tot" ] && [ -n "$pagesz" ]; then
    echo "MemTotal: $(( tot / 1024 )) kB"
    echo "MemAvailable: $(( ( ${free:-0} + ${inactive:-0} + ${spec:-0} + ${purge:-0} ) * pagesz / 1024 )) kB"
  fi
else
  grep -E '^(MemTotal|MemAvailable|MemFree|Buffers|Cached):' /proc/meminfo 2>/dev/null
fi
echo '@@DF'
df -P -k 2>/dev/null
echo '@@OS'
uname -s 2>/dev/null
if [ -r /etc/os-release ]; then . /etc/os-release 2>/dev/null; fi
if [ "$K" = "Darwin" ]; then
  echo "id=macos"
  echo "name=$(sw_vers -productName 2>/dev/null) $(sw_vers -productVersion 2>/dev/null)"
else
  [ -n "$ID" ] && echo "id=$ID"
  [ -n "$ID_LIKE" ] && echo "like=$ID_LIKE"
  [ -n "$PRETTY_NAME" ] && echo "name=$PRETTY_NAME"
fi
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
	// 两次读数只差几 tick 时，结果只会是 0 或 100：这种样本不能用（-1 表示「没采准」）
	if dt < 8 {
		return -1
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

// 伪文件系统的设备名：它们没有物理盘可数，%数字也不代表盘要满了。
// zram 是压缩过的内存盘（Armbian 把 /var/log 挂上去）、loop 是镜像、sr 是光驱。
func skipDevice(dev string) bool {
	switch dev {
	case "tmpfs", "devtmpfs", "udev", "none", "ramfs", "rootfs", "shm",
		"efivarfs", "cgroup", "cgroup2", "tracefs", "debugfs", "securityfs",
		"pstore", "bpf", "configfs", "fusectl", "mqueue", "hugetlbfs",
		"autofs", "binfmt_misc", "devpts", "proc", "sysfs", "nsfs":
		return true
	}
	base := strings.TrimPrefix(dev, "/dev/")
	for _, p := range []string{"zram", "loop", "ram", "sr"} {
		if strings.HasPrefix(base, p) && len(base) > len(p) && base[len(p)] >= '0' && base[len(p)] <= '9' {
			return true
		}
	}
	return false
}

// diskParent 把分区名折回整盘名：/dev/sda2 → /dev/sda，/dev/nvme0n1p2 → /dev/nvme0n1。
// 一块盘的不同分区在卡片上必须合成一块盘，否则 4 个分区就是「4 块盘」。
func diskParent(dev string) string {
	if !strings.HasPrefix(dev, "/dev/") {
		return dev
	}
	name := dev[len("/dev/"):]
	if strings.Contains(name, "/") { // mapper/…、disk/by-uuid/…：本身就是一卷，各自单算
		return dev
	}
	end := len(name)
	for end > 0 && name[end-1] >= '0' && name[end-1] <= '9' {
		end--
	}
	if end == len(name) || end == 0 { // 末尾没有分区号，或者整串都是数字
		return dev
	}
	// nvme0n1p2 / mmcblk0p1 / loop0p1 / md0p1：数字前还隔着一个 p
	if end >= 2 && name[end-1] == 'p' && name[end-2] >= '0' && name[end-2] <= '9' {
		return "/dev/" + name[:end-1]
	}
	// sda1 / vda2 / xvda3：只有这类「字母整盘名 + 数字分区号」才能直接去掉数字。
	// mmcblk0、nvme0n1、md0 的数字本身就是设备名的一部分，不能碰。
	stem := name[:end]
	if !wholeDevStem(stem) {
		return dev
	}
	return "/dev/" + stem
}

func wholeDevStem(stem string) bool {
	if stem == "" {
		return false
	}
	for i := 0; i < len(stem); i++ {
		if stem[i] < 'a' || stem[i] > 'z' {
			return false
		}
	}
	for _, p := range []string{"sd", "vd", "hd", "xvd", "fd"} {
		if strings.HasPrefix(stem, p) {
			return true
		}
	}
	return false
}

type diskGroup struct {
	used, total int64
	mounts      []string        // 这块盘上挂了哪些目录（取来挑一个当显示名）
	devs        map[string]bool // 已经算过的分区设备名，用来挡掉 bind mount 的重复行
}

func parseDF(s string) (disks []hostCardDisk, disksN int) {
	seenMount := map[string]bool{}
	groups := map[string]*diskGroup{}
	order := []string{}

	for i, line := range strings.Split(s, "\n") {
		if i == 0 || strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 6 {
			continue
		}
		dev := f[0]
		_, err1 := strconv.ParseInt(f[1], 10, 64) // 第二列是总块数，但含 reserved，实际用 used+avail
		used, err2 := strconv.ParseInt(f[2], 10, 64)
		avail, err3 := strconv.ParseInt(f[3], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		mount := strings.Join(f[5:], " ")
		if skipDevice(dev) || skipMount(mount) || seenMount[mount] {
			continue
		}
		// df 的 1K 块；total 用 used+avail，避免 reserved 块让百分比永远到不了 100
		t := (used + avail) * 1024
		if t < 1<<20 {
			continue
		}
		seenMount[mount] = true

		key := diskParent(dev)
		g := groups[key]
		if g == nil {
			g = &diskGroup{devs: map[string]bool{}}
			groups[key] = g
			order = append(order, key)
		}
		// 同一个文件系统的 bind mount 会在 df 里重复出现（设备名与容量都一样），
		// 那种只能算一次；真分区是两个不同的设备名。
		if g.devs[dev] {
			continue
		}
		g.devs[dev] = true
		g.mounts = append(g.mounts, mount)
		g.used += used * 1024
		g.total += t
	}

	for _, key := range order {
		g := groups[key]
		pick := g.mounts[0]
		for _, m := range g.mounts {
			if m == "/" {
				pick = m
				break
			}
		}
		p := 0.0
		if g.total > 0 {
			p = float64(g.used) / float64(g.total) * 100
		}
		disks = append(disks, hostCardDisk{Mount: pick, Percent: cardRound1(p), Used: g.used, Total: g.total, Parts: len(g.mounts)})
	}
	disksN = len(disks)

	// 根分区优先，其次按容量从大到小 —— 卡片上先看到的应当是最要紧的那块
	cardSortDisks(disks)
	if len(disks) > 2 {
		disks = disks[:2]
	}
	return disks, disksN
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
	case "macos", "darwin", "osx":
		return "macos"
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
	case "darwin":
		return "macos"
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

// cardOSVer 把 PRETTY_NAME 压成头像下面那一行短版本：Armbian 26.11.3 trixie → Armbian 26.11，
// Debian GNU/Linux 12 (bookworm) → Debian 12。太长的话卡片上那点宽度放不下。
func cardOSVer(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	if i := strings.IndexByte(name, '('); i > 0 { // 括号里是代号，删掉
		name = strings.TrimSpace(name[:i])
	}
	f := strings.Fields(name)
	vi := -1 // 第一段带数字的就是版本号
	for i, w := range f {
		if strings.ContainsAny(w, "0123456789") {
			vi = i
			break
		}
	}
	head := make([]string, 0, 2)
	limit := len(f)
	if vi >= 0 {
		limit = vi
	}
	for i := 0; i < limit; i++ {
		w := f[i]
		if w == "GNU/Linux" || (w == "Linux" && len(f) > 1) { // Debian GNU/Linux 12 → Debian 12
			continue
		}
		head = append(head, w)
		if len(head) >= 2 {
			break
		}
	}
	out := strings.Join(head, " ")
	if vi < 0 {
		return out
	}
	ver := strings.TrimPrefix(f[vi], "v")
	if parts := strings.Split(ver, "."); len(parts) > 2 {
		ver = parts[0] + "." + parts[1]
	}
	if i := strings.IndexByte(ver, '-'); i > 0 { // 25.12-SNAPSHOT / 7.9.10-r3 → 25.12 / 7.9
		ver = ver[:i]
	}
	if out == "" {
		return ver
	}
	// 两个名字词再加版本通常就超过头像下面那点宽度了，留名字更短的那个写法
	if len(out)+1+len(ver) > 16 && len(head) > 1 {
		out = head[0]
	}
	return out + " " + ver
}

/* ---------------- 单台采集 ---------------- */

// 卡片上这几个字段是「配置」而不是「采集值」：改完名字/地址/账号，缓存的采集数据可以继续用，
// 但这几个必须按最新配置覆盖，否则要等缓存过期才能看到新名字。
func cardApplyIdentity(c *hostCard, h SshHost) {
	c.ID, c.Name, c.Kind, c.Group, c.User = h.ID, h.Name, h.Kind, h.Group, h.User
	c.Addr = h.Host
	if h.Port > 0 && h.Port != 22 {
		c.Addr = fmt.Sprintf("%s:%d", h.Host, h.Port)
	}
	c.Current = h.ID == srcID()
}

// probeHost 连上（或复用）一台主机，取回一张卡片。失败时返回带 Err 的卡片而不是 error：
// 首页要的是「这台连不上」，不是整页报错。
func probeHost(h SshHost) hostCard {
	var c hostCard
	cardApplyIdentity(&c, h)
	t0 := time.Now()

	target := poolTarget(h)
	cli := poolTake(h.ID, target)
	fresh := false
	tDial := time.Now()
	if cli == nil {
		var err error
		cli, err = sshDialOpt(h, false)
		if err != nil {
			c.Err = err.Error()
			return c
		}
		fresh = true
	}
	tRun := time.Now()
	timingLog("card.dial", tDial)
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
	poolPut(h.ID, target, cli)
	timingLog("card.script", tRun)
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
	if p := cardCPUPercent(c1, c2); p >= 0 {
		c.CPU = cardRound1(p)
	} else {
		c.CPUStale = true // 两次读数太近（采样没真等）：沿用上一轮的值，别把 100% 画上去
	}

	// 间隔按脚本自己报的数算：退回整秒时还按 0.35 除，网速会虚高近 3 倍
	dt := 0.35
	if f, err := strconv.ParseFloat(strings.TrimSpace(sec["NAP"]), 64); err == nil && f >= 0.1 && f <= 5 {
		dt = f
	}
	rx1, tx1 := netBytes(sec["NET1"])
	rx2, tx2 := netBytes(sec["NET2"])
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

	c.Disks, c.DisksN = parseDF(sec["DF"])
	if c.Disks == nil {
		c.Disks = []hostCardDisk{}
	}

	if osSec, ok := sec["OS"]; ok {
		k, id, like, name := cardOS(osSec)
		c.OS = cardOSBrand(k, id, like, name)
		c.OSName = name
		c.OSVer = cardOSVer(name)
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

// cardDrop 丢掉一台机器的卡片缓存：改了地址/账号之后，旧读数不该再摆出来
func cardDrop(id string) {
	cardMu.Lock()
	delete(cardState_, id)
	cardMu.Unlock()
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
			c.OS, c.OSName, c.OSVer = s.card.OS, s.card.OSName, s.card.OSVer
		}
		// 这一轮两次采样挨太近、算不出 CPU：用上一轮的，别画个假的 100%
		if c.CPUStale {
			c.CPU = s.card.CPU
			c.CPUStale = false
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
			// 缓存命中时 name/addr 可能还是改配置之前的，统一按最新配置盖一遍
			cardApplyIdentity(&c, h)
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
		// 卡片是客户端的第一屏，越早连越好：1 秒后开始，用户点开「我的主机」时
		// 四条 SSH 连接和第一轮读数通常已经就位（弱 CPU 的机器一条脚本要 1-2 秒）
		time.Sleep(time.Second)
		if !clientMode {
			return
		}
		if len(sshHostList()) <= 1 {
			return // 只有「本机」，没有远端主机要探
		}
		hostCards()
	}()
}
