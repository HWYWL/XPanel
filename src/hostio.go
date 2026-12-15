package main

// 采集层用到的所有「碰系统」的动作都从这里出：读文件、看目录、跑命令。
// 本机模式就是标准库原样；远端模式走 SSH（文件用 SFTP，命令用 exec）。
//
// 这么做的目的只有一个：目标机上不装任何东西。代价是每一跳都有网络延迟，
// 所以热路径（进程采样、温度区）不逐个文件读，而是合并成一条远端命令。

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

/* ---------------- 批量预取 ---------------- */

// 远端模式下一次 hostReadFile 就是一跳（内网几毫秒，走穿透 50-200ms）。首页总览要读
// 十来个 /proc 文件，逐个读就是十几跳；先 cat 一遍全拿回来，后面按路径直接命中。
//
// 例外：/proc/stat 只能消费一次 —— CPU 占比要靠两次读数相减，第二次必须真去读，
// 命中缓存的话差值恒为 0。其它（meminfo/cpuinfo 之类）一轮内读几次都是同一份值。
var pfMu sync.Mutex
var pfCache = map[string]pfEntry{}

type pfEntry struct {
	b   []byte
	at  time.Time
	one bool // 只能取一次
}

const pfLife = 3 * time.Second

func hostPrefetch(paths ...string) {
	if !srcIsRemote() || len(paths) == 0 {
		return
	}
	var b strings.Builder
	b.WriteString("for f in")
	n := 0
	for _, p := range paths {
		if srcBlockDev(p) || srcLocalPath(p) {
			continue
		}
		b.WriteString(" '" + strings.ReplaceAll(p, "'", `'\''`) + "'")
		n++
	}
	if n == 0 {
		return
	}
	b.WriteString(`; do printf '@@F %s\n' "$f"; cat "$f" 2>/dev/null; done`)
	ctx, cancel := contextWithTimeout(5 * time.Second)
	defer cancel()
	out, err := hostCommandContext(ctx, "sh", "-c", b.String()).Output()
	if err != nil && len(out) == 0 {
		return
	}
	pfStoreRaw(string(out), time.Now())
}

func pfStoreRaw(raw string, now time.Time) []string {
	pfMu.Lock()
	defer pfMu.Unlock()
	var keys []string
	for _, seg := range strings.Split(raw, "@@F ") {
		i := strings.IndexByte(seg, '\n')
		if i <= 0 {
			continue
		}
		p := strings.TrimSpace(seg[:i])
		if p == "" {
			continue
		}
		pfCache[p] = pfEntry{b: []byte(seg[i+1:]), at: now, one: p == "/proc/stat"}
		keys = append(keys, p)
	}
	return keys
}

// hostPrefetchGlob 用一条远端命令展开 glob 并读回全部匹配文件，返回匹配到的路径列表。
// 本地直接 filepath.Glob。pattern 只应传代码里的常量路径，别拼用户输入。
func hostPrefetchGlob(pattern string) []string {
	if !srcIsRemote() {
		m, _ := filepath.Glob(pattern)
		sort.Strings(m)
		return m
	}
	script := "for f in " + pattern + `; do [ -f "$f" ] || continue; printf '@@F %s\n' "$f"; cat "$f" 2>/dev/null; done`
	ctx, cancel := contextWithTimeout(5 * time.Second)
	defer cancel()
	out, _, err := srcExec(ctx, script)
	if err != nil && out == "" {
		return nil
	}
	keys := pfStoreRaw(out, time.Now())
	sort.Strings(keys)
	return keys
}

func pfTake(p string) ([]byte, bool) {
	pfMu.Lock()
	defer pfMu.Unlock()
	e, ok := pfCache[p]
	if !ok {
		return nil, false
	}
	if time.Since(e.at) > pfLife {
		delete(pfCache, p)
		return nil, false
	}
	if e.one {
		delete(pfCache, p)
	}
	return e.b, true
}

func pfClear() {
	pfMu.Lock()
	pfCache = map[string]pfEntry{}
	pfMu.Unlock()
}

/* ---------------- 文件 ---------------- */

// srcBlockDev 块设备只能本机读：远端 cat /dev/sda 会把整块盘顺着 SFTP 拉过来
func srcBlockDev(p string) bool { return strings.HasPrefix(p, "/dev/") }

func hostReadFile(p string) ([]byte, error) {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.ReadFile(p)
	}
	if b, ok := pfTake(p); ok {
		return b, nil
	}
	if srcBlockDev(p) {
		return nil, errors.New("远端模式下不能直接读块设备")
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	f, err := sf.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// hostOpen 给需要流式读的地方（日志、大文件）：返回 io.ReadCloser，调用方只 Close/Scan
func hostOpen(p string) (io.ReadCloser, error) {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.Open(p)
	}
	if b, ok := pfTake(p); ok {
		return io.NopCloser(bytes.NewReader(b)), nil
	}
	if srcBlockDev(p) {
		return nil, errors.New("远端模式下不能直接读块设备")
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	return sf.Open(p)
}

func hostStat(p string) (os.FileInfo, error) {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.Stat(p)
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	return sf.Stat(p)
}

func hostLstat(p string) (os.FileInfo, error) {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.Lstat(p)
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	return sf.Lstat(p)
}

func hostReadDir(p string) ([]os.DirEntry, error) {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.ReadDir(p)
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	list, err := sf.ReadDir(p)
	if err != nil {
		return nil, err
	}
	out := make([]os.DirEntry, 0, len(list))
	for _, fi := range list {
		out = append(out, hostDirEntry{name: fi.Name(), fi: fi})
	}
	return out, nil
}

type hostDirEntry struct {
	name string
	fi   os.FileInfo
}

func (e hostDirEntry) Name() string               { return e.name }
func (e hostDirEntry) IsDir() bool                { return e.fi.IsDir() }
func (e hostDirEntry) Type() fs.FileMode          { return e.fi.Mode().Type() }
func (e hostDirEntry) Info() (fs.FileInfo, error) { return e.fi, nil }

func hostGlob(pattern string) ([]string, error) {
	if !srcIsRemote() {
		return filepath.Glob(pattern)
	}
	sf, err := srcSFTP()
	if err != nil {
		return nil, err
	}
	// sftp.Glob 与 filepath.Glob 同为 path.Match 语义，没匹配到就是空列表
	m, err := sf.Glob(pattern)
	if err != nil {
		return nil, err
	}
	sort.Strings(m)
	return m, nil
}

func hostWriteFile(p string, b []byte, perm os.FileMode) error {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.WriteFile(p, b, perm)
	}
	sf, err := srcSFTP()
	if err != nil {
		return err
	}
	f, err := sf.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return sf.Chmod(p, perm)
}

func hostRemove(p string) error {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.Remove(p)
	}
	sf, err := srcSFTP()
	if err != nil {
		return err
	}
	return sf.Remove(p)
}

func hostRemoveAll(p string) error {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.RemoveAll(p)
	}
	sf, err := srcSFTP()
	if err != nil {
		return err
	}
	return sf.RemoveAll(p)
}

func hostMkdirAll(p string, perm os.FileMode) error {
	if !srcIsRemote() || srcLocalPath(p) {
		return os.MkdirAll(p, perm)
	}
	sf, err := srcSFTP()
	if err != nil {
		return err
	}
	return sf.MkdirAll(p)
}

/* ---------------- 遍历 ---------------- */

// hostWalkDir 与 filepath.WalkDir 同语义；远端模式按目录逐层读取（SFTP 一次列目录带回全部属性，
// 不需要为每个文件再 stat 一次）。
func hostWalkDir(root string, fn fs.WalkDirFunc) error {
	if !srcIsRemote() || srcLocalPath(root) {
		return filepath.WalkDir(root, fn)
	}
	var walk func(p string) error
	walk = func(p string) error {
		fi, err := hostLstat(p)
		var d fs.DirEntry
		if err == nil {
			d = hostDirEntry{name: path.Base(p), fi: fi}
		}
		if werr := fn(p, d, err); werr != nil {
			if werr == fs.SkipAll {
				return fs.SkipAll
			}
			if werr == fs.SkipDir {
				return nil
			}
			return werr
		}
		if err != nil || !fi.IsDir() {
			return nil
		}
		ents, derr := hostReadDir(p)
		if derr != nil {
			// 目录列不出来（权限）：把错误交给回调，由它决定跳过还是上报
			if werr := fn(p, d, derr); werr != nil && werr != fs.SkipDir && werr != fs.SkipAll {
				return werr
			}
			return nil
		}
		sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
		for _, e := range ents {
			if err := walk(path.Join(p, e.Name())); err != nil {
				if err == fs.SkipAll {
					return err
				}
				if err == fs.SkipDir {
					continue
				}
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil && err != fs.SkipAll {
		return err
	}
	return nil
}

// hostWalk 与 filepath.Walk 同语义（老代码用 os.FileInfo 的那一套）
func hostWalk(root string, fn filepath.WalkFunc) error {
	if !srcIsRemote() || srcLocalPath(root) {
		return filepath.Walk(root, fn)
	}
	return hostWalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fn(p, nil, err)
		}
		info, ierr := d.Info()
		if ierr != nil {
			return fn(p, nil, ierr)
		}
		return fn(p, info, nil)
	})
}

/* ---------------- 命令 ---------------- */

type hostCmd struct {
	ctx    context.Context
	name   string
	args   []string
	Stdin  io.Reader
	Stdout io.Writer
	Stderr io.Writer

	local *exec.Cmd
	sess  *ssh.Session
	done  chan struct{}
}

func hostCommand(name string, args ...string) *hostCmd {
	return hostCommandContext(context.Background(), name, args...)
}

func hostCommandContext(ctx context.Context, name string, args ...string) *hostCmd {
	c := &hostCmd{ctx: ctx, name: name, args: args}
	if !srcIsRemote() {
		c.local = exec.CommandContext(ctx, name, args...)
	}
	return c
}

func (c *hostCmd) script() string { return remoteScript(c.name, c.args) }

func (c *hostCmd) startRemote() error {
	cli, err := srcClient()
	if err != nil {
		return err
	}
	sess, err := cli.NewSession()
	if err != nil {
		srcDropIf(cli)
		return err
	}
	c.sess = sess
	c.done = make(chan struct{})
	if c.Stdin != nil {
		sess.Stdin = c.Stdin
	}
	if c.Stdout != nil {
		sess.Stdout = c.Stdout
	}
	if c.Stderr != nil {
		sess.Stderr = c.Stderr
	}
	if err := sess.Start(c.script()); err != nil {
		close(c.done)
		sess.Close()
		return err
	}
	if c.ctx != nil && c.ctx.Done() != nil {
		go func() {
			select {
			case <-c.ctx.Done():
				_ = sess.Close() // ctx 超时 = 掐掉远端命令
			case <-c.done:
			}
		}()
	}
	return nil
}

func (c *hostCmd) Start() error {
	if c.local != nil {
		return c.local.Start()
	}
	return c.startRemote()
}

func (c *hostCmd) Wait() error {
	if c.local != nil {
		return c.local.Wait()
	}
	if c.sess == nil {
		return errors.New("命令还没启动")
	}
	err := c.sess.Wait()
	if c.done != nil {
		close(c.done)
	}
	c.sess.Close()
	return err
}

func (c *hostCmd) Run() error {
	if c.local != nil {
		return c.local.Run()
	}
	if err := c.startRemote(); err != nil {
		return err
	}
	return c.Wait()
}

func (c *hostCmd) Output() ([]byte, error) {
	if c.local != nil {
		return c.local.Output()
	}
	cli, err := srcClient()
	if err != nil {
		return nil, err
	}
	if c.Stdout != nil || c.Stderr != nil {
		var buf strings.Builder
		c.Stdout = &buf
		if err := c.Run(); err != nil {
			return []byte(buf.String()), err
		}
		return []byte(buf.String()), nil
	}
	sess, err := cli.NewSession()
	if err != nil {
		srcDropIf(cli)
		return nil, err
	}
	defer sess.Close()
	out, err := sess.Output(c.script())
	return out, remoteErr(err)
}

func (c *hostCmd) CombinedOutput() ([]byte, error) {
	if c.local != nil {
		return c.local.CombinedOutput()
	}
	cli, err := srcClient()
	if err != nil {
		return nil, err
	}
	sess, err := cli.NewSession()
	if err != nil {
		srcDropIf(cli)
		return nil, err
	}
	defer sess.Close()
	out, err := sess.CombinedOutput(c.script())
	return out, remoteErr(err)
}

func (c *hostCmd) StdoutPipe() (io.ReadCloser, error) {
	if c.local != nil {
		return c.local.StdoutPipe()
	}
	cli, err := srcClient()
	if err != nil {
		return nil, err
	}
	sess, err := cli.NewSession()
	if err != nil {
		srcDropIf(cli)
		return nil, err
	}
	c.sess = sess
	c.done = make(chan struct{})
	r, err := sess.StdoutPipe()
	if err != nil {
		sess.Close()
		return nil, err
	}
	if c.Stderr != nil {
		sess.Stderr = c.Stderr
	}
	if err := sess.Start(c.script()); err != nil {
		close(c.done)
		sess.Close()
		return nil, err
	}
	if c.ctx != nil && c.ctx.Done() != nil {
		go func() {
			select {
			case <-c.ctx.Done():
				_ = sess.Close()
			case <-c.done:
			}
		}()
	}
	// ssh 的 StdoutPipe 只给 Reader：包一层 Close（真正的会话回收在 Wait 里）
	return io.NopCloser(r), nil
}

// remoteErr 把「退出码非 0」保持原样（调用方只关心成功与否），网络类错误统一成一句话
func remoteErr(err error) error {
	if err == nil {
		return nil
	}
	var ee *ssh.ExitError
	if errors.As(err, &ee) {
		return err
	}
	if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "use of closed network connection") {
		return errors.New("与目标机的连接断了，已经断开重连：请刷新一次")
	}
	return err
}

// hostExistsMany 批量判断远端路径是否存在：一次 shell 循环问完，
// 比逐个 hostStat 少 N 跳。本机就是逐个 stat。
func hostExistsMany(paths []string) map[string]bool {
	out := make(map[string]bool, len(paths))
	if len(paths) == 0 {
		return out
	}
	if !srcIsRemote() {
		for _, p := range paths {
			if _, err := os.Stat(p); err == nil {
				out[p] = true
			}
		}
		return out
	}
	var sb strings.Builder
	sb.WriteString("for p in")
	for _, p := range paths {
		sb.WriteString(" " + shq(p))
	}
	sb.WriteString(`; do [ -e "$p" ] && printf '%s\n' "$p"; done`)
	ctx, cancel := contextWithTimeout(5 * time.Second)
	defer cancel()
	raw, _, err := srcExec(ctx, sb.String())
	if err != nil && raw == "" {
		return out
	}
	for _, line := range strings.Split(raw, "\n") {
		p := strings.TrimSpace(line)
		if p != "" {
			out[p] = true
		}
	}
	return out
}

// hostHasCmd 对应 util.go 里的 hasCmd：远端的「有没有这个命令」要在远端判断。
// 结果按「数据源代次 + 命令名」缓存 60 秒：磁盘页/硬件页一次请求要问四五个命令，
// 不缓存的话每个都是一次 SSH 往返。
var (
	hostCmdMu    sync.Mutex
	hostCmdCache = map[string]hostCmdEntry{}
)

type hostCmdEntry struct {
	ok bool
	at time.Time
}

const hostCmdTTL = 60 * time.Second

func hostHasCmd(name string) bool {
	if !srcIsRemote() {
		_, err := exec.LookPath(name)
		return err == nil
	}
	key := strconv.FormatInt(srcGen(), 10) + "|" + name
	hostCmdMu.Lock()
	if e, ok := hostCmdCache[key]; ok && time.Since(e.at) < hostCmdTTL {
		hostCmdMu.Unlock()
		return e.ok
	}
	hostCmdMu.Unlock()

	ctx, cancel := contextWithTimeout(6 * time.Second)
	defer cancel()
	_, err := srcExecOut(ctx, "sh", "-c", "command -v "+shq(name))
	good := err == nil

	hostCmdMu.Lock()
	hostCmdCache[key] = hostCmdEntry{ok: good, at: time.Now()}
	hostCmdMu.Unlock()
	return good
}

// hostKill 给进程发信号。远端模式必须走远端 kill —— 直接 syscall.Kill 会在
// 面板自己这台机器上按同一个 PID 杀进程，那是完全无关的程序。
func hostKill(pid int, sig string) error {
	if !srcIsRemote() {
		return platKill(pid)
	}
	ctx, cancel := contextWithTimeout(6 * time.Second)
	defer cancel()
	_, errOut, err := srcExec(ctx, "kill -s "+sig+" "+strconv.Itoa(pid))
	if err != nil {
		if errOut != "" {
			return errors.New(strings.TrimSpace(errOut))
		}
		return err
	}
	return nil
}

const srcMark = "___XP_SRC___"

/* ---------------- 容量 ---------------- */

// hostFSStat 一个挂载点的容量与 inode。
// 注意：远端不能用 syscall.Statfs —— 那是本机的系统调用，会在面板自己这台机器上
// 查同名路径，结果就是「连着 NAS 却显示 WSL 的 1TB 根分区」。
type hostFSStat struct {
	Total, Used, Avail uint64
	Files, FilesFree   uint64
}

// hostFSStats 批量取挂载点容量：本机走 statfs（零开销），远端发一条 shell 循环，
// 用 stat -f 一次问完所有挂载点（GNU 与 busybox 的 -c 占位符一致）。
func hostFSStats(mounts []string) map[string]hostFSStat {
	out := make(map[string]hostFSStat, len(mounts))
	if len(mounts) == 0 {
		return out
	}
	if !srcIsRemote() {
		for _, m := range mounts {
			if st, good := platFSStat(m); good {
				out[m] = st
			}
		}
		return out
	}
	var sb strings.Builder
	sb.WriteString("for m in")
	for _, m := range mounts {
		sb.WriteString(" " + shq(m))
	}
	sb.WriteString(`; do printf '%s\t' "$m"; stat -f -c '%S %b %f %a %c %d' "$m" 2>/dev/null || echo "-"; done`)
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	raw, _, err := srcExec(ctx, sb.String())
	if err != nil && raw == "" {
		return out
	}
	for _, line := range strings.Split(raw, "\n") {
		tab := strings.IndexByte(line, '\t')
		if tab <= 0 {
			continue
		}
		f := strings.Fields(line[tab+1:])
		if len(f) < 6 {
			continue
		}
		bs, _ := strconv.ParseUint(f[0], 10, 64)
		blocks, _ := strconv.ParseUint(f[1], 10, 64)
		free, _ := strconv.ParseUint(f[2], 10, 64)
		avail, _ := strconv.ParseUint(f[3], 10, 64)
		files, _ := strconv.ParseUint(f[4], 10, 64)
		ffree, _ := strconv.ParseUint(f[5], 10, 64)
		if bs == 0 || blocks == 0 {
			continue
		}
		out[line[:tab]] = hostFSStat{
			Total: blocks * bs, Used: (blocks - free) * bs, Avail: avail * bs,
			Files: files, FilesFree: ffree,
		}
	}
	return out
}

func hostStatfs(p string) (hostFSStat, bool) {
	if !srcIsRemote() {
		return platFSStat(p)
	}
	m := hostFSStats([]string{p})
	v, ok := m[p]
	return v, ok
}

// srcSnapshot 一次取回采样器要的全部 /proc 值：CPU、内存、网络、负载、温度区、进程 jiffies。
// 远端模式下这是每 2 秒一次的单条命令；本机模式下就是普通读文件。
func srcSnapshot() (cpuRaw, memRaw, netRaw, loadRaw, procRaw, tempRaw string) {
	if !srcIsRemote() {
		rd := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
		zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*/temp")
		var tb strings.Builder
		for _, z := range zones {
			tb.WriteString(z + "\t" + rd(z) + "\n")
		}
		return rd("/proc/stat"), rd("/proc/meminfo"), rd("/proc/net/dev"), rd("/proc/loadavg"),
			readLocalProcJiffies(), tb.String()
	}
	var sb strings.Builder
	sb.WriteString(remotePathPrefix)
	sb.WriteString(`echo "` + srcMark + `cpu"; cat /proc/stat;`)
	sb.WriteString(`echo "` + srcMark + `mem"; cat /proc/meminfo;`)
	sb.WriteString(`echo "` + srcMark + `net"; cat /proc/net/dev;`)
	sb.WriteString(`echo "` + srcMark + `load"; cat /proc/loadavg;`)
	sb.WriteString(`echo "` + srcMark + `proc"; cat /proc/[0-9]*/stat 2>/dev/null;`)
	sb.WriteString(`echo "` + srcMark + `temp"; for f in /sys/class/thermal/thermal_zone*/temp; do [ -f "$f" ] && echo "$f	$(cat "$f")"; done;`)
	sb.WriteString(`echo "` + srcMark + `end";`)
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	res, _, err := srcExec(ctx, sb.String())
	if err != nil && res == "" {
		return
	}
	parts := strings.Split(res, srcMark)
	// parts: ["", "cpu\n", body, "mem\n", body, ...]
	for i := 0; i+1 < len(parts); i += 2 {
		key := strings.TrimSpace(parts[i])
		body := strings.TrimPrefix(parts[i+1], "\n")
		switch key {
		case "cpu":
			cpuRaw = body
		case "mem":
			memRaw = body
		case "net":
			netRaw = body
		case "load":
			loadRaw = body
		case "proc":
			procRaw = body
		case "temp":
			tempRaw = body
		}
	}
	return
}

// readLocalProcJiffies 本机版的进程 jiffies（原来写在 sys.go 里，挪到这里跟远端版配对）
func readLocalProcJiffies() string {
	entries, _ := os.ReadDir("/proc")
	var sb strings.Builder
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		sb.Write(b)
		sb.WriteByte('\n')
	}
	return sb.String()
}
