package main

/* 面板要同时伺候三类目标机：

     - 普通 Linux 发行版：systemd + iproute2，/proc 齐全
     - OpenWrt 24/25：musl + procd，没有 systemd，/var 是 tmpfs，
       busybox 里没有 ss，防火墙是 fw4/nftables
     - macOS：BSD 工具链，没有 /proc、systemctl、ss、iptables

   同一个功能在三种系统上对应的命令不一样，差异全收在这个文件里。
   其它文件只问「这台机器是什么系统、用哪个 init」，不要各自去猜。 */

import (
	"fmt"
	"net"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type hostPlat struct {
	OS   string // linux / openwrt / macos / freebsd / windows
	Init string // systemd / procd / launchd / ""
	Name string // 展示用：OpenWrt 24.10.0、macOS 15.1、Debian GNU/Linux 12
}

func (p hostPlat) isMac() bool   { return p.OS == "macos" }
func (p hostPlat) isWrt() bool   { return p.OS == "openwrt" }
func (p hostPlat) hasProc() bool { return p.OS == "linux" || p.OS == "openwrt" }

var (
	platMu  sync.Mutex
	platVal hostPlat
	platAt  time.Time
)

// hostPlatReset 换主机时清掉：上一台的系统信息对新主机毫无意义
func hostPlatReset() {
	platMu.Lock()
	platAt = time.Time{}
	platMu.Unlock()
	ssAvailMu.Lock()
	ssAvailAt = time.Time{}
	ssAvailMu.Unlock()
}

func hostPlatGet() hostPlat {
	platMu.Lock()
	if !platAt.IsZero() && time.Since(platAt) < 30*time.Second {
		p := platVal
		platMu.Unlock()
		return p
	}
	platMu.Unlock()

	p := hostPlatDetect()
	platMu.Lock()
	platVal, platAt = p, time.Now()
	platMu.Unlock()
	return p
}

// hostPlatDetect 探一次系统类型。判据尽量用读文件，少跑命令：
// 每条命令在远端都是一次 SSH 往返，首页要开十几个页面。
func hostPlatDetect() hostPlat {
	p := hostPlat{}

	// 本机按编译目标先定个底；远端全靠下面的探测
	if !srcIsRemote() {
		switch runtime.GOOS {
		case "windows":
			p.OS, p.Name = "windows", "Windows"
		case "darwin":
			p.OS, p.Name = "macos", "macOS"
		case "freebsd":
			p.OS, p.Name = "freebsd", "FreeBSD"
		default:
			p.OS = "linux"
		}
	}

	// os-release：Linux 发行版都有，OpenWrt 也有（ID=openwrt）
	if b, err := hostReadFile("/etc/os-release"); err == nil && len(b) > 0 {
		kv := parseOSRelease(string(b))
		if id := strings.ToLower(strings.TrimSpace(kv["ID"])); id != "" {
			switch id {
			case "openwrt", "lede", "immortalwrt", "istoreos", "qwrt":
				p.OS = "openwrt"
			case "darwin", "macos":
				p.OS = "macos"
			default:
				if p.OS == "" || p.OS == "linux" {
					p.OS = "linux"
				}
			}
		}
		if n := strings.TrimSpace(kv["PRETTY_NAME"]); n != "" && p.OS != "windows" {
			p.Name = n
		}
	} else if p.OS == "" || p.OS == "linux" {
		// 没有 os-release 的（macOS / BSD / 极简嵌入式）只能问 uname
		if out, err := runCmd("uname", "-s"); err == nil {
			switch strings.ToLower(strings.TrimSpace(out)) {
			case "darwin":
				p.OS = "macos"
			case "freebsd", "openbsd", "netbsd":
				p.OS = "freebsd"
			case "linux":
				p.OS = "linux"
			}
		}
	}

	// init：PID 1 是谁最准，一次文件读取就够
	if b, err := hostReadFile("/proc/1/comm"); err == nil {
		switch strings.TrimSpace(string(b)) {
		case "systemd":
			p.Init = "systemd"
		case "procd":
			p.Init = "procd"
		}
	}
	if p.Init == "" {
		switch p.OS {
		case "macos":
			p.Init = "launchd"
		case "openwrt":
			p.Init = "procd" // 有些 OpenWrt 把 procd 编译进内核，/proc/1/comm 是空
		}
	}
	if p.Name == "" {
		p.Name = map[string]string{
			"openwrt": "OpenWrt", "macos": "macOS", "freebsd": "FreeBSD",
			"windows": "Windows", "linux": "Linux",
		}[p.OS]
	}
	return p
}

// parseOSRelease 解析 KEY=value（值可能带引号）
func parseOSRelease(s string) map[string]string {
	kv := map[string]string{}
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		kv[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return kv
}

/* ---------------- ss：三种系统上的同一个东西 ---------------- */

var (
	ssAvailMu  sync.Mutex
	ssAvailVal bool
	ssAvailAt  time.Time
)

// ssAvailable 缓存「有没有 ss」：远端每次问一句 command -v 就是一次往返，
// 而连接页、端口页每几秒就要问一次。
func ssAvailable() bool {
	ssAvailMu.Lock()
	defer ssAvailMu.Unlock()
	if !ssAvailAt.IsZero() && time.Since(ssAvailAt) < 5*time.Minute {
		return ssAvailVal
	}
	ssAvailVal = hasCmd("ss")
	ssAvailAt = time.Now()
	return ssAvailVal
}

// ssRun 输出与 `ss <args>` 同格式的文本，供既有解析器原样吃。
// 顺序：真的有 ss 就用它；没有 /proc 的（macOS）用 netstat 翻译；
// 其余（OpenWrt 这类 busybox 环境）直接读 /proc/net，结果比 netstat 还全。
func ssRun(args ...string) (string, error) {
	// XPANEL_SS_SHIM=1 强制走「没有 ss」的分支：用来在没有 OpenWrt 的环境里验证合成结果
	if os.Getenv("XPANEL_SS_SHIM") == "1" {
		if hostPlatGet().hasProc() {
			return ssFromProc(strings.Join(args, " "))
		}
		return ssFromNetstat(strings.Join(args, " "))
	}
	if ssAvailable() {
		return runCmd("ss", args...)
	}
	p := hostPlatGet()
	if p.hasProc() {
		return ssFromProc(strings.Join(args, " "))
	}
	return ssFromNetstat(strings.Join(args, " "))
}

// ssFromProc 用 /proc/net/{tcp,tcp6,udp,udp6} 拼出 ss 的输出格式：
//
//	tcp   LISTEN 0 128 0.0.0.0:22 0.0.0.0:* users:(("sshd",pid=812,fd=3))
//
// 需要进程名时（参数里有 p）才去扫 /proc/*/fd，否则多花的时间白搭。
func ssFromProc(args string) (string, error) {
	flags, filter := ssSplitArgs(args)
	wantProc := strings.Contains(flags, "p")
	tcp := strings.ContainsAny(flags, "t") || !strings.ContainsAny(flags, "tu")
	udp := strings.ContainsAny(flags, "u") || !strings.ContainsAny(flags, "tu")
	// -l 只看监听，-a 看全部；两者都没有时 ss 默认只给「非监听」的连接
	onlyListen := strings.Contains(flags, "l")
	all := strings.Contains(flags, "a")
	onlyEstab := strings.Contains(filter, "established")

	files := []string{}
	if tcp {
		files = append(files, "/proc/net/tcp", "/proc/net/tcp6")
	}
	if udp {
		files = append(files, "/proc/net/udp", "/proc/net/udp6")
	}
	hostPrefetch(files...) // 4 个文件合成一跳，别为每个文件走一次 SFTP

	type row struct {
		proto, state, local, peer string
		inode                     string
	}
	var rows []row
	for _, f := range files {
		b, err := hostReadFile(f)
		if err != nil {
			continue
		}
		proto := "tcp"
		if strings.Contains(f, "udp") {
			proto = "udp"
		}
		v6 := strings.HasSuffix(f, "6")
		for i, line := range strings.Split(string(b), "\n") {
			if i == 0 || strings.TrimSpace(line) == "" {
				continue
			}
			fld := strings.Fields(line)
			if len(fld) < 10 {
				continue
			}
			st := procNetState(fld[3])
			if onlyEstab && st != "ESTAB" {
				continue
			}
			// UDP 没有 LISTEN 状态：没连对端的 07 就是「在等包」，等同监听
			listen := st == "LISTEN" || (proto == "udp" && st == "UNCONN")
			if onlyListen && !listen {
				continue
			}
			if !onlyListen && !all && listen {
				continue
			}
			local := procNetAddr(fld[1], v6)
			peer := procNetAddr(fld[2], v6)
			if listen {
				peer = "0.0.0.0:*"
				if v6 {
					peer = "[::]:*"
				}
			}
			rows = append(rows, row{proto: proto, state: st, local: local, peer: peer, inode: fld[9]})
		}
	}

	// inode → 进程：扫 /proc/<pid>/fd，只认我们需要的 inode
	procs := map[string]string{}
	if wantProc && len(rows) > 0 {
		need := map[string]bool{}
		for _, r := range rows {
			if r.inode != "0" {
				need[r.inode] = true
			}
		}
		procs = procBySocketInode(need)
	}

	var sb strings.Builder
	for _, r := range rows {
		user := ""
		if p := procs[r.inode]; p != "" {
			user = " " + p
		}
		// 列顺序照着 ss：proto state recv-q send-q local peer [users]
		fmt.Fprintf(&sb, "%s %s 0 0 %s %s%s\n", r.proto, r.state, r.local, r.peer, user)
	}
	return sb.String(), nil
}

// procNetState /proc/net/tcp 的状态是两位十六进制
func procNetState(h string) string {
	switch strings.ToUpper(h) {
	case "01":
		return "ESTAB"
	case "02":
		return "SYN-SENT"
	case "03":
		return "SYN-RECV"
	case "04":
		return "FIN-WAIT-1"
	case "05":
		return "FIN-WAIT-2"
	case "06":
		return "TIME-WAIT"
	case "07":
		return "UNCONN"
	case "08":
		return "CLOSE-WAIT"
	case "09":
		return "LAST-ACK"
	case "0A":
		return "LISTEN"
	case "0B":
		return "CLOSING"
	}
	return "UNKNOWN"
}

// procNetAddr 把 0100007F:0016 这种小端十六进制还原成 127.0.0.1:22
func procNetAddr(s string, v6 bool) string {
	ipHex, portHex, ok := strings.Cut(s, ":")
	if !ok {
		return s
	}
	port, _ := strconv.ParseUint(portHex, 16, 32)
	if !v6 {
		v, err := strconv.ParseUint(ipHex, 16, 32)
		if err != nil {
			return s
		}
		ip := net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
		return ip.String() + ":" + strconv.Itoa(int(port))
	}
	if len(ipHex) != 32 {
		return s
	}
	var raw [16]byte
	for i := 0; i < 4; i++ {
		w, err := strconv.ParseUint(ipHex[i*8:(i+1)*8], 16, 32)
		if err != nil {
			return s
		}
		// 每个 32 位字内部也是小端
		raw[i*4+0] = byte(w)
		raw[i*4+1] = byte(w >> 8)
		raw[i*4+2] = byte(w >> 16)
		raw[i*4+3] = byte(w >> 24)
	}
	return "[" + net.IP(raw[:]).String() + "]:" + strconv.Itoa(int(port))
}

// socket inode → 进程 的扫描结果缓存：总览里「监听端口」和「连接」会先后各要一次，
// 15 秒内共用一份，别把上百个进程的 fd 扫两遍（弱 CPU 的 OpenWrt 上这一遍就是 6-8 秒）
var sockProcCache struct {
	sync.Mutex
	at  time.Time
	val map[string]string
}

func sockProcReset() {
	sockProcCache.Lock()
	sockProcCache.val, sockProcCache.at = nil, time.Time{}
	sockProcCache.Unlock()
}

// socketProcMap 扫一遍 /proc/*/fd，得到 inode → users:(("sshd",pid=812,fd=3))
//
// 不能用 `for f in /proc/*/fd/*; readlink`：每个 fd 一次 readlink 进程，
// 169 个进程 1600 个 fd 就是 1600 次 fork，实测 6-8 秒。
// 换成一条 `ls -l` + awk（getline 读 comm 是内建的，不 fork），实测 0.24 秒。
func socketProcMap() map[string]string {
	sockProcCache.Lock()
	if sockProcCache.val != nil && time.Since(sockProcCache.at) < 12*time.Second {
		v := sockProcCache.val
		sockProcCache.Unlock()
		return v
	}
	sockProcCache.Unlock()

	// busybox 的 awk 不支持正则里写 \/，所以不用 /…/ 匹配，全部走 index/substr
	const script = `ls -l /proc/[0-9]*/fd/ 2>/dev/null | awk '
{
  line=$0
  s=index(line," -> socket:[")
  if (s>0) {
    t=substr(line,s+12)
    ino=substr(t,1,length(t)-1)
    left=substr(line,1,s-1)
    n=split(left,b," ")
    fd=b[n]
    if (!(pid in cm)) {
      c="?"
      f="/proc/" pid "/comm"
      if ((getline c < f) <= 0) c="?"
      sub(/\n$/,"",c)
      cm[pid]=c
      close(f)
    }
    print ino "|" pid "|" fd "|" cm[pid]
    next
  }
  if (substr(line,1,6)=="/proc/" && substr(line,length(line))==":") {
    x=substr(line,7)
    pid=substr(x,1,index(x,"/")-1)
  }
}'`
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	b, err := hostCommandContext(ctx, "sh", "-c", script).Output()
	if err != nil && len(b) == 0 {
		return map[string]string{}
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) < 4 || f[0] == "" {
			continue
		}
		name := "?"
		if f[3] != "" {
			name = f[3]
		}
		m[f[0]] = fmt.Sprintf(`users:(("%s",pid=%s,fd=%s))`, name, f[1], f[2])
	}
	sockProcCache.Lock()
	sockProcCache.val, sockProcCache.at = m, time.Now()
	sockProcCache.Unlock()
	return m
}

// procBySocketInode 拼出「socket inode → 进程」。一条 shell 脚本在目标机上跑完，
// 不用为每个 pid 走一次 SFTP —— 远端那样要几百个往返。
func procBySocketInode(need map[string]bool) map[string]string {
	out := map[string]string{}
	all := socketProcMap()
	for ino := range need {
		if v, ok := all[ino]; ok {
			out[ino] = v
		}
	}
	return out
}

// ssFromNetstat 给 macOS/BSD 用：把 netstat 的输出翻译成 ss 的样子。
// macOS 上普通用户拿不到对端进程（要 lsof + root），所以进程名会是空的。
func ssFromNetstat(args string) (string, error) {
	flags, _ := ssSplitArgs(args)
	proto := "tcp"
	if strings.Contains(flags, "u") && !strings.Contains(flags, "t") {
		proto = "udp"
	}
	out, err := runCmd("netstat", "-an", "-p", proto)
	if err != nil {
		return "", err
	}
	onlyListen := strings.Contains(flags, "l")
	var sb strings.Builder
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pr := f[0]
		if !strings.HasPrefix(pr, "tcp") && !strings.HasPrefix(pr, "udp") {
			continue
		}
		// 表头：Proto Recv-Q Send-Q Local Address Foreign Address (state)
		local, peer := f[3], f[4]
		state := "ESTAB"
		if len(f) >= 6 {
			state = f[5]
		}
		if strings.HasPrefix(pr, "udp") && state == "ESTAB" {
			state = "UNCONN"
		}
		listen := state == "LISTEN"
		if onlyListen && !listen {
			continue
		}
		if !onlyListen && listen && !strings.Contains(flags, "a") {
			continue
		}
		fmt.Fprintf(&sb, "%s %s %s %s %s %s\n",
			netstatProto(pr), state, f[1], f[2],
			netstatAddr(local), netstatAddr(peer))
	}
	return sb.String(), nil
}

// netstatAddr 192.168.1.5.22 → 192.168.1.5:22；*.22 → *:22；fe80::1.22 → [fe80::1]:22
func netstatAddr(s string) string {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return s
	}
	host, port := s[:i], s[i+1:]
	if _, err := strconv.Atoi(port); err != nil {
		return s
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]:" + port
	}
	return host + ":" + port
}

// ssSplitArgs 把 "-tnpH state established" 拆成「选项」和「过滤词」两半。
// 过滤词里也有字母（state 里就有个 a），混在一起判断 -a 会误命中。
func ssSplitArgs(args string) (flags, filter string) {
	var f, rest []string
	for _, a := range strings.Fields(args) {
		if strings.HasPrefix(a, "-") && len(rest) == 0 {
			f = append(f, strings.TrimLeft(a, "-"))
			continue
		}
		rest = append(rest, a)
	}
	return strings.Join(f, ""), strings.Join(rest, " ")
}

// netstatProto netstat 把协议写成 tcp4 / tcp6 / tcp46，界面只认 tcp / udp，
// 地址本身已经能区分是 IPv4 还是 IPv6 了。
func netstatProto(pr string) string {
	switch {
	case strings.HasPrefix(pr, "tcp"):
		return "tcp"
	case strings.HasPrefix(pr, "udp"):
		return "udp"
	}
	return pr
}
