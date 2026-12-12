package main

// 进程快照：一台机器上几百个进程，每个要看 4 个文件（stat / status / cmdline / io）。
// 本机这么读没问题；远端逐个走 SFTP 就是几百次往返，实测首页「进程」一块要 10 秒。
//
// 远端的做法是「一次拿全」：三条 awk 顺着 /proc/[0-9]*/ 跑（awk 自己换文件，
// 不用为每个进程 fork 一个 cat），再用一条 ps 取命令行。整台机器一次往返。

import (
	"strconv"
	"strings"
	"sync"
	"time"
)

type procRaw struct {
	PID     int
	Name    string
	State   string
	User    string
	RSSKB   uint64
	PPID    int
	CPUTick uint64
	Threads int
	Start   uint64
	Args    string
	IO      string
}

type procDumpT struct {
	mu   sync.Mutex
	at   time.Time
	gen  int64
	data map[int]*procRaw
}

const procMark = "@@XP@@"

var procDumpCache = &procDumpT{}

// procDump 取一份进程快照；500ms 内的重复请求直接复用（后台采样器和页面请求常撞在一起）
func procDump() map[int]*procRaw {
	gen := srcGen()
	procDumpCache.mu.Lock()
	if procDumpCache.data != nil && procDumpCache.gen == gen && time.Since(procDumpCache.at) < 500*time.Millisecond {
		d := procDumpCache.data
		procDumpCache.mu.Unlock()
		return d
	}
	procDumpCache.mu.Unlock()

	data := procDumpRead()

	procDumpCache.mu.Lock()
	procDumpCache.data, procDumpCache.at, procDumpCache.gen = data, time.Now(), gen
	procDumpCache.mu.Unlock()
	return data
}

func procDumpRead() map[int]*procRaw {
	if !srcIsRemote() {
		return procDumpLocal()
	}
	return procDumpRemote()
}

func procDumpLocal() map[int]*procRaw {
	out := map[int]*procRaw{}
	entries, _ := hostReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		base := "/proc/" + e.Name()
		r := &procRaw{PID: pid}
		if b, err := hostReadFile(base + "/stat"); err == nil {
			parseProcStat(string(b), r)
		}
		if b, err := hostReadFile(base + "/status"); err == nil {
			parseProcStatus(string(b), r)
		}
		if b, err := hostReadFile(base + "/cmdline"); err == nil {
			r.Args = strings.ReplaceAll(strings.TrimRight(string(b), "\x00"), "\x00", " ")
		}
		if b, err := hostReadFile(base + "/io"); err == nil {
			r.IO = keepIOLines(string(b))
		}
		if r.Name == "" {
			continue
		}
		out[pid] = r
	}
	return out
}

// 每条 awk 都是「换文件先 flush 上一行」的写法，mawk / busybox awk 都能跑
const awkStat = `BEGIN{ OFS="\t" }
FNR==1 { pid=FILENAME; sub("/proc/","",pid); sub("/stat$","",pid) }
{ tail=$0; n=split(tail,parts,")"); tail=parts[n]; sub(/^[ \t]+/,"",tail); m=split(tail,w,/[ \t]+/);
  print "@@XP@@S", pid, w[1], w[2], w[12], w[13], w[18], w[20] }`

const awkStatus = `BEGIN{ OFS="\t" }
FNR==1 { if (pid!="") print "@@XP@@T", pid, name, st, uid, rss; pid=FILENAME; sub("/proc/","",pid); sub("/status$","",pid); name=""; st=""; uid=""; rss="0" }
/^Name:/ { name=$2 }
/^State:/ { st=$2 }
/^Uid:/ { uid=$2 }
/^VmRSS:/ { rss=$2 }
END { if (pid!="") print "@@XP@@T", pid, name, st, uid, rss }`

const awkIO = `BEGIN{ OFS="\t" }
FNR==1 { if (pid!="") print "@@XP@@I", pid, rd, wr; pid=FILENAME; sub("/proc/","",pid); sub("/io$","",pid); rd=0; wr=0 }
/^read_bytes:/ { rd=$2 }
/^write_bytes:/ { wr=$2 }
END { if (pid!="") print "@@XP@@I", pid, rd, wr }`

func procDumpRemote() map[int]*procRaw {
	out := map[int]*procRaw{}
	script := remotePathPrefix +
		`awk ` + shq(awkStat) + ` /proc/[0-9]*/stat 2>/dev/null; ` +
		`awk ` + shq(awkStatus) + ` /proc/[0-9]*/status 2>/dev/null; ` +
		`awk ` + shq(awkIO) + ` /proc/[0-9]*/io 2>/dev/null; ` +
		`echo "@@XP@@P"; ps -ww -eo pid,args --no-headers 2>/dev/null || ps -ww -o pid,args 2>/dev/null || true`
	ctx, cancel := contextWithTimeout(12 * time.Second)
	defer cancel()
	res, _, err := srcExec(ctx, script)
	if err != nil && strings.TrimSpace(res) == "" {
		return out
	}
	inPS := false
	for _, ln := range strings.Split(res, "\n") {
		if strings.HasPrefix(ln, procMark) && strings.TrimSpace(ln[len(procMark):]) == "P" {
			inPS = true
			continue
		}
		if inPS {
			// ps 输出：<pid><空格><命令行>
			ln = strings.TrimLeft(ln, " ")
			sp := strings.IndexByte(ln, ' ')
			if sp <= 0 {
				continue
			}
			pid, err := strconv.Atoi(ln[:sp])
			if err != nil {
				continue
			}
			if r := out[pid]; r != nil {
				r.Args = strings.TrimSpace(ln[sp+1:])
			}
			continue
		}
		f := strings.Split(ln, "\t")
		if len(f) < 5 {
			continue
		}
		pid, _ := strconv.Atoi(f[1])
		if pid <= 0 {
			continue
		}
		r := out[pid]
		if r == nil {
			r = &procRaw{PID: pid}
			out[pid] = r
		}
		switch f[0] {
		case procMark + "S":
			if len(f) < 8 {
				continue
			}
			if r.State == "" {
				r.State = f[2]
			}
			r.PPID, _ = strconv.Atoi(f[3])
			u, _ := strconv.ParseUint(f[4], 10, 64)
			st, _ := strconv.ParseUint(f[5], 10, 64)
			r.CPUTick = u + st
			r.Threads, _ = strconv.Atoi(f[6])
			r.Start, _ = strconv.ParseUint(f[7], 10, 64)
		case procMark + "T":
			if len(f) < 6 {
				continue
			}
			r.Name = f[2]
			if r.State == "" {
				r.State = f[3]
			}
			r.User = userName(f[4])
			r.RSSKB, _ = strconv.ParseUint(f[5], 10, 64)
		case procMark + "I":
			if len(f) < 4 {
				continue
			}
			r.IO = "read_bytes: " + f[2] + "\nwrite_bytes: " + f[3]
		}
	}
	for pid, r := range out {
		if r.Name == "" {
			delete(out, pid)
		}
	}
	return out
}

// parseProcStat 从 /proc/<pid>/stat 取 PPID / 累计 CPU / 线程数 / 启动时刻
func parseProcStat(stat string, r *procRaw) {
	i := strings.LastIndex(stat, ")")
	if i < 0 {
		return
	}
	f := strings.Fields(stat[i+1:])
	// f[0]=state f[1]=ppid f[11]=utime f[12]=stime f[17]=num_threads f[19]=starttime
	if len(f) <= 19 {
		return
	}
	if r.State == "" {
		r.State = f[0]
	}
	r.PPID, _ = strconv.Atoi(f[1])
	u, _ := strconv.ParseUint(f[11], 10, 64)
	st, _ := strconv.ParseUint(f[12], 10, 64)
	r.CPUTick = u + st
	r.Threads, _ = strconv.Atoi(f[17])
	r.Start, _ = strconv.ParseUint(f[19], 10, 64)
}

func parseProcStatus(status string, r *procRaw) {
	for _, line := range strings.Split(status, "\n") {
		switch {
		case strings.HasPrefix(line, "Name:"):
			r.Name = strings.TrimSpace(strings.TrimPrefix(line, "Name:"))
		case strings.HasPrefix(line, "State:"):
			if r.State == "" {
				r.State = strings.TrimSpace(strings.TrimPrefix(line, "State:"))
			}
		case strings.HasPrefix(line, "VmRSS:"):
			f := strings.Fields(line)
			if len(f) >= 2 {
				r.RSSKB, _ = strconv.ParseUint(f[1], 10, 64)
			}
		case strings.HasPrefix(line, "Uid:"):
			f := strings.Fields(line)
			if len(f) >= 2 {
				r.User = userName(f[1])
			}
		}
	}
}

func keepIOLines(s string) string {
	var sb strings.Builder
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, "read_bytes:") || strings.HasPrefix(line, "write_bytes:") {
			sb.WriteString(line)
			sb.WriteByte('\n')
		}
	}
	return sb.String()
}

func parseIO(ioText string) (uint64, uint64) {
	var rd, wr uint64
	for _, line := range strings.Split(ioText, "\n") {
		if v, ok := strings.CutPrefix(line, "read_bytes:"); ok {
			rd, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		} else if v, ok := strings.CutPrefix(line, "write_bytes:"); ok {
			wr, _ = strconv.ParseUint(strings.TrimSpace(v), 10, 64)
		}
	}
	return rd, wr
}

// procIO 读某个进程的累计读写字节（来自同一份快照）
func procIO(pid int) (uint64, uint64) {
	r := procDump()[pid]
	if r == nil {
		return 0, 0
	}
	return parseIO(r.IO)
}
