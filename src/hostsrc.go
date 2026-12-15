package main

// 数据源：面板可以只看本机，也可以只看另一台机器——SSH 连过去，把对方的
// /proc、systemd、docker 当成自己的来读。目标机上什么都不用装，能 SSH 登录就行。
//
// 代价是每次采集多一跳网络，所以这里的取舍是：
//   - 文件走 SFTP：一条连接复用，几百次读只付一次握手；
//   - 命令走 SSH exec：脚本统一先补 PATH，非登录 shell 也能找到 docker / smartctl；
//   - 「一次要读几百个文件」的采样（进程 jiffies、温度区）在远端合并成一条命令跑完再回来。
//
// 面板自己的东西（data/ 里的 json、登录凭据、私钥、二进制）永远走本地，
// 不会被带到远端去——这由 srcLocalPath 统一把关。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type dataSource struct {
	mu     sync.Mutex
	id     string // "" 或 "local" = 本机
	host   SshHost
	cli    *ssh.Client
	sf     *sftp.Client
	gen    int64 // 每次切换 +1：采样器据此丢掉上一台的基线
	since  time.Time
	errMsg string
}

var srcState = &dataSource{}

// 远端命令统一的 PATH：路由器 / NAS 的 /usr/sbin、/sbin 常常不在非登录 shell 的 PATH 里
const remotePathPrefix = "export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH; "

func srcID() string {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	if srcState.id == localHost.ID {
		return ""
	}
	return srcState.id
}

func srcIsRemote() bool { return srcID() != "" }

func srcGen() int64 {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	return srcState.gen
}

// srcLocalPath 面板自己的文件永远留在本地：数据目录下的全部内容
func srcLocalPath(p string) bool {
	if dataDir == "" {
		return false
	}
	d := filepath.Clean(dataDir)
	ap := filepath.Clean(p)
	return ap == d || strings.HasPrefix(ap, d+string(os.PathSeparator))
}

// srcDial 建一条新连接（SSH + SFTP），失败时把原因翻成人话
func srcDial(h SshHost) (*ssh.Client, *sftp.Client, error) {
	cli, err := sshDial(h)
	if err != nil {
		return nil, nil, err
	}
	sf, err := sftp.NewClient(cli)
	if err != nil {
		cli.Close()
		return nil, nil, errors.New("连上了 SSH，但对端没有开 SFTP 子系统（OpenSSH 默认是开的；OpenWrt 需要装 openssh-sftp-server）")
	}
	return cli, sf, nil
}

// srcConnectLocked 复用已有连接，没有就建一条；调用方持有 srcState.mu
func srcConnectLocked(h SshHost) error {
	if srcState.cli != nil {
		return nil
	}
	cli, sf, err := srcDial(h)
	if err != nil {
		srcState.errMsg = err.Error()
		return err
	}
	srcState.cli, srcState.sf = cli, sf
	srcState.since = time.Now()
	srcState.errMsg = ""
	go srcKeepalive(cli)
	return nil
}

// srcKeepalive 定期发心跳：NAT / 防火墙常在空闲几十秒后掐断连接，
// 心跳能把「下一页打开就报错」变成「一直能用」。
func srcKeepalive(cli *ssh.Client) {
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for range t.C {
		if _, _, err := cli.SendRequest("keepalive@openssh.com", true, nil); err != nil {
			srcDropIf(cli)
			return
		}
	}
}

// srcDropIf 只丢「当前这条」：切过主机之后旧连接的清理不能影响新连接
func srcDropIf(cli *ssh.Client) {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	if srcState.cli != cli {
		return
	}
	if srcState.sf != nil {
		_ = srcState.sf.Close()
	}
	_ = srcState.cli.Close()
	srcState.cli, srcState.sf = nil, nil
}

// srcDropLocked 调用方已经持有 srcState.mu（sync.Mutex 不可重入，别在锁里再调 srcDrop）
func srcDropLocked() {
	if srcState.sf != nil {
		_ = srcState.sf.Close()
	}
	if srcState.cli != nil {
		_ = srcState.cli.Close()
	}
	srcState.cli, srcState.sf = nil, nil
}

// srcSFTP 拿一个可用的 SFTP 客户端：断了就重连一次
func srcSFTP() (*sftp.Client, error) {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	if srcState.id == "" || srcState.id == localHost.ID {
		return nil, errors.New("当前是本机数据源，不需要 SFTP")
	}
	if srcState.sf != nil {
		return srcState.sf, nil
	}
	if err := srcConnectLocked(srcState.host); err != nil {
		return nil, err
	}
	return srcState.sf, nil
}

func srcClient() (*ssh.Client, error) {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	if srcState.id == "" || srcState.id == localHost.ID {
		return nil, errors.New("当前是本机数据源，不需要 SSH")
	}
	if srcState.cli != nil {
		return srcState.cli, nil
	}
	if err := srcConnectLocked(srcState.host); err != nil {
		return nil, err
	}
	return srcState.cli, nil
}

// srcSet 切换数据源：先把连接建起来，成功了才提交——
// 连不上就保持原样并报错，绝不能「切过去了但每页都在等超时」。
func srcSet(id string, persist bool) error {
	if id == "" || id == localHost.ID {
		srcState.mu.Lock()
		srcDropLocked()
		srcState.id = ""
		srcState.host = SshHost{}
		srcState.gen++
		srcState.errMsg = ""
		srcState.mu.Unlock()
		if persist {
			_ = saveSrcFile("")
		}
		resetSamplesForSource()
		return nil
	}
	h, found := sshHostByID(id)
	if !found {
		return errors.New("主机不存在")
	}
	if h.Kind == "local" {
		return srcSet(localHost.ID, persist)
	}
	cli, sf, err := srcDial(h)
	if err != nil {
		return err
	}
	srcState.mu.Lock()
	srcDropLocked()
	srcState.id, srcState.host = id, h
	srcState.cli, srcState.sf = cli, sf
	srcState.since = time.Now()
	srcState.gen++
	srcState.errMsg = ""
	srcState.mu.Unlock()
	go srcKeepalive(cli)
	if persist {
		if err := saveSrcFile(id); err != nil {
			log.Printf("记不住数据源（%s）：%v", id, err)
		}
	}
	resetSamplesForSource()
	return nil
}

// 切了主机，凡是「上一台机器的」都要丢掉：采样基线、页面缓存、进程快照。
// 不然会看到 CPU 占比算成负数、或者首页还是旧机器的主机名。
func resetSamplesForSource() {
	histMu.Lock()
	hist = nil
	histMu.Unlock()

	prevStat = cpuStat{}
	prevNet = map[string]netCounters{}

	procRateMu.Lock()
	procSnapPrev = nil
	procSnapTot = 0
	procRate = map[int]float64{}
	procRateMu.Unlock()

	if ovPorts != nil {
		ovPorts.reset()
		ovConns.reset()
		ovProcs.reset()
	}
	portsTTL.reset()
	connsTTL.reset()
	cacheReset()
	hwCacheMu.Lock()
	hwCacheVal, hwCacheAt, hwCacheGen = nil, time.Time{}, 0
	hwCacheMu.Unlock()
	ifaceMetaMu.Lock()
	ifaceMetaVal, ifaceMetaAt, ifaceMetaGen = nil, time.Time{}, 0
	ifaceMetaMu.Unlock()
	ovMu.Lock()
	ovVal, ovAt, ovBusy = nil, time.Time{}, false
	ovMu.Unlock()
	// docker 可用性按机器缓存 30 秒：切过去要重新判一次
	dkAvailMu.Lock()
	dkAvailAt = time.Time{}
	dkStateVal = ""
	dkAvailMu.Unlock()
	// Docker 概览是 10 秒一次的后台快照：不主动清掉，切源后首页会先摆上
	// 上一台机器的容器数（甚至「正常」），10 秒后才纠正。
	dkSumMu.Lock()
	dkSumVal = DockerSummary{}
	dkSumMu.Unlock()
	go refreshDockerSummary()

	for _, c := range []*dkTtl{dkCtrCache, dkImgCache, dkPrjCache, dkInfCache, dkDfCache} {
		if c != nil {
			c.reset()
		}
	}
	hostPlatReset() // 上一台是 OpenWrt、这一台是 macOS 的话，判定不能沿用
	pfClear()       // 预取缓存是上一台机器的 /proc，绝不能留给下一台
	stResetCaches() // SMART / 整页快照同理
	sockProcReset() // inode → 进程 的扫描结果同理

	procDumpCache.mu.Lock()
	procDumpCache.data, procDumpCache.at, procDumpCache.gen = nil, time.Time{}, 0
	procDumpCache.mu.Unlock()

	ncMu.Lock()
	ncCache, ncCacheAt = nil, time.Time{}
	ncMu.Unlock()

	userCache = map[string]string{}
}

func srcStatus() map[string]any {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	st := map[string]any{
		"id":     srcState.id,
		"remote": srcState.id != "" && srcState.id != localHost.ID,
		"ok":     srcState.errMsg == "",
		"err":    srcState.errMsg,
		"gen":    srcState.gen,
		// 面板自己跑在什么系统上。非 Linux 时本机采集是残缺的（读数照着 /proc、/sys 写的），
		// 前端据此把本机降级成「控制台」并引导去连一台 Linux 主机。
		"platform": platformName,
		"local_ok": localOK,
	}
	if st["remote"].(bool) {
		st["name"] = srcState.host.Name
		st["host"] = srcState.host.Host
		st["user"] = srcState.host.User
		st["port"] = srcState.host.Port
		st["since"] = srcState.since.Unix()
	}
	return st
}

/* ---------------- 持久化 ---------------- */

type srcFile struct {
	ID string `json:"id"`
}

func srcFilePath() string { return dataPath("source.json") }

// loadSrc 启动时恢复上次选的数据源：连不上不拦启动，只在界面上挂一条错误
func loadSrc() {
	b, err := os.ReadFile(srcFilePath())
	if err != nil {
		return
	}
	var f srcFile
	if json.Unmarshal(b, &f) != nil || f.ID == "" || f.ID == localHost.ID {
		return
	}
	if _, found := sshHostByID(f.ID); !found {
		return
	}
	// 同步连：后台连的话，重启后的头几秒所有采样（Docker 概览、磁盘、进程）
	// 都会先在本机算一遍再被缓存下来，界面上就会出现「主机名是 NAS、
	// 数据却是面板这台机器的」这种自相矛盾的画面。
	if err := srcSet(f.ID, false); err != nil {
		log.Printf("上次的数据源（%s）连不上，先按本机显示：%v", f.ID, err)
	}
}

func saveSrcFile(id string) error {
	if id == "" {
		if err := os.Remove(srcFilePath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	b, _ := json.MarshalIndent(srcFile{ID: id}, "", "  ")
	return os.WriteFile(srcFilePath(), b, 0o600)
}

/* ---------------- 远端命令 ---------------- */

// shq 把一个参数包成 shell 单引号字面量（POSIX 写法：' 换成 '\”）
func shq(s string) string {
	if s == "" {
		return "''"
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func remoteScript(name string, args []string) string {
	var sb strings.Builder
	sb.WriteString(remotePathPrefix)
	sb.WriteString(shq(name))
	for _, a := range args {
		sb.WriteString(" ")
		sb.WriteString(shq(a))
	}
	return sb.String()
}

// srcExec 在远端跑一条已经写好的 shell 脚本（调用方自己保证 quoting）
func srcExec(ctx context.Context, script string) (string, string, error) {
	cli, err := srcClient()
	if err != nil {
		return "", "", err
	}
	sess, err := cli.NewSession()
	if err != nil {
		srcDropIf(cli)
		return "", "", fmt.Errorf("开 SSH 会话失败：%v", err)
	}
	defer sess.Close()

	var out, errb strings.Builder
	sess.Stdout = &out
	sess.Stderr = &errb

	done := make(chan error, 1)
	go func() { done <- sess.Run(script) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		_ = sess.Close()
		err = ctx.Err()
	}
	if err != nil && errb.Len() > 0 {
		return out.String(), errb.String(), err
	}
	return out.String(), errb.String(), err
}

// srcExecOut 只要 stdout，出错时把 stderr 拼进错误信息里（调用方大多只打印）
func srcExecOut(ctx context.Context, name string, args ...string) (string, error) {
	o, e, err := srcExec(ctx, remoteScript(name, args))
	if err != nil {
		msg := strings.TrimSpace(e)
		if msg == "" {
			msg = err.Error()
		}
		return o, errors.New(msg)
	}
	return o, nil
}

/* ---------------- HTTP ---------------- */

func apiHostState(w http.ResponseWriter, r *http.Request) {
	st := srcStatus()
	// 顺手把可选主机列表带上：前端要在一个弹层里直接选
	hosts := make([]SshHostView, 0, 4)
	for _, h := range sshHostList() {
		hosts = append(hosts, h.view())
	}
	st["hosts"] = hosts
	if srcIsRemote() {
		// 真跑一条命令：SFTP 掉线、SSH 断了、目标机重启，这里能立刻反映出来
		if ms, err := srcHealth(); err == nil {
			st["ms"] = ms
			st["ok"] = true
			st["err"] = ""
		} else {
			st["ok"] = false
			st["err"] = err.Error()
		}
	}
	ok(w, st)
}

func apiHostSelect(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if err := srcSet(in.ID, true); err != nil {
		// 失败也要把状态回给前端：界面要能在列表里标出这台连不上
		fail(w, err)
		return
	}
	ok(w, srcStatus())
}

func apiHostReconnect(w http.ResponseWriter, r *http.Request) {
	id := srcID()
	if id == "" {
		ok(w, srcStatus())
		return
	}
	srcState.mu.Lock()
	srcDropLocked()
	srcState.errMsg = ""
	srcState.mu.Unlock()
	if err := srcSet(id, true); err != nil {
		fail(w, err)
		return
	}
	ok(w, srcStatus())
}

// 远端主机名 / 架构：sys.go 里 os.Hostname / runtime.GOARCH 在远端模式下要换成远端的值。
// 这两项几乎不变，缓存 60 秒：硬件页/功耗页一次请求里会被问好几次，每次都开一个 SSH 会话太亏。
var (
	srcIdentMu    sync.Mutex
	srcIdentCache = map[string]srcIdentEntry{}
)

type srcIdentEntry struct {
	val string
	at  time.Time
}

func srcIdentCached(kind string, run func() string) string {
	key := strconv.FormatInt(srcGen(), 10) + "|" + kind
	srcIdentMu.Lock()
	if e, ok := srcIdentCache[key]; ok && time.Since(e.at) < 60*time.Second {
		v := e.val
		srcIdentMu.Unlock()
		return v
	}
	srcIdentMu.Unlock()
	v := run()
	srcIdentMu.Lock()
	srcIdentCache[key] = srcIdentEntry{val: v, at: time.Now()}
	srcIdentMu.Unlock()
	return v
}

func srcHostname() string {
	if !srcIsRemote() {
		h, _ := os.Hostname()
		return h
	}
	return srcIdentCached("hostname", func() string {
		ctx, cancel := contextWithTimeout(6 * time.Second)
		defer cancel()
		if o, err := srcExecOut(ctx, "sh", "-c", "uname -n"); err == nil && strings.TrimSpace(o) != "" {
			return strings.TrimSpace(o)
		}
		return "—"
	})
}

func srcArch() string {
	if !srcIsRemote() {
		return runtime.GOARCH
	}
	return srcIdentCached("arch", func() string {
		ctx, cancel := contextWithTimeout(6 * time.Second)
		defer cancel()
		o, err := srcExecOut(ctx, "sh", "-c", "uname -m")
		if err != nil {
			return "—"
		}
		return strings.TrimSpace(o)
	})
}

func srcNumCPU() int {
	if !srcIsRemote() {
		return runtime.NumCPU()
	}
	ctx, cancel := contextWithTimeout(6 * time.Second)
	defer cancel()
	o, err := srcExecOut(ctx, "sh", "-c", "nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo")
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(o))
	return n
}

// srcHealth 给「关于/首页」显示连通性用：真正跑一条命令，不只是看连接对象还在不在
func srcHealth() (int64, error) {
	if !srcIsRemote() {
		return 0, nil
	}
	t0 := time.Now()
	ctx, cancel := contextWithTimeout(4 * time.Second)
	defer cancel()
	if _, err := srcExecOut(ctx, "true"); err != nil {
		return 0, err
	}
	return time.Since(t0).Milliseconds(), nil
}

// srcAddr 形如 user@host:port，界面上显示用
func srcAddr() string {
	srcState.mu.Lock()
	defer srcState.mu.Unlock()
	if srcState.id == "" {
		return "本机"
	}
	if srcState.host.Port == 0 || srcState.host.Port == 22 {
		return srcState.host.User + "@" + srcState.host.Host
	}
	return srcState.host.User + "@" + net.JoinHostPort(srcState.host.Host, strconv.Itoa(srcState.host.Port))
}

// requireLocal 几个功能天生只能跑在面板所在设备上：读块设备、开原始套接字、
// 用本机 CPU 做压测。远端模式下直接说清楚，而不是给出一个看起来正常其实错的数字。
func requireLocal(feature string) error {
	if !srcIsRemote() {
		return nil
	}
	return fmt.Errorf("%s 用的是面板所在设备的硬件，看不了远端主机；需要时先切回「本机」", feature)
}
