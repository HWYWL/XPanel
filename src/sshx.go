package main

// SSH 主机簿与连接层。
//
// 只用 x/crypto/ssh（纯 Go，CGO 关闭也能交叉编译），不引入外部封装：
// 拨号、认证、PTY 全在这里，终端会话在 term.go。
//
// 凭据存放：data/ssh_hosts.json，权限 0600。面板本身以 root 运行，文件只有 root 可读；
// 密码目前是明文保存（和 settings.json 里的代理/AI 密钥同一级别），界面上要告知用户。

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

type SshHost struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	Auth       string `json:"auth"`           // password | key | local
	Kind       string `json:"kind,omitempty"` // 空=普通 SSH；local=面板所在设备，不开网络连接
	Password   string `json:"password,omitempty"`
	KeyPath    string `json:"key_path,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
	Group      string `json:"group,omitempty"`
	HostKeyFP  string `json:"host_key_fp,omitempty"` // 首次连接记下的指纹
	LastUsed   int64  `json:"last_used,omitempty"`
	CreatedAt  int64  `json:"created_at,omitempty"`
}

// 列表回给前端的形状：不带任何凭据，只说明「有没有」
type SshHostView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	Auth      string `json:"auth"`
	Kind      string `json:"kind,omitempty"`
	KeyPath   string `json:"key_path,omitempty"`
	Group     string `json:"group,omitempty"`
	HasSecret bool   `json:"has_secret"`
	HostKeyFP string `json:"host_key_fp,omitempty"`
	LastUsed  int64  `json:"last_used,omitempty"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

func (h SshHost) view() SshHostView {
	has := false
	if h.Kind == "local" {
		has = true
	} else if h.Auth == "key" {
		has = h.KeyPath != ""
	} else {
		has = h.Password != ""
	}
	return SshHostView{
		ID: h.ID, Name: h.Name, Host: h.Host, Port: h.Port, User: h.User,
		Auth: h.Auth, Kind: h.Kind, KeyPath: h.KeyPath, Group: h.Group, HasSecret: has,
		HostKeyFP: h.HostKeyFP, LastUsed: h.LastUsed, CreatedAt: h.CreatedAt,
	}
}

// 本机（面板所在设备）：不落盘、不能删，直接在本机开 shell，不需要密码
var localHost = SshHost{
	ID: "local", Kind: "local", Auth: "local",
	Name: "本机", Host: "localhost", Port: 0, User: "root",
}

var (
	sshMu     sync.RWMutex
	sshHosts  []SshHost
	localUsed int64 // 本机终端上次使用时间（不落盘）
)

func loadSshHosts() {
	b, err := os.ReadFile(dataPath("ssh_hosts.json"))
	sshMu.Lock()
	defer sshMu.Unlock()
	sshHosts = nil
	if err == nil {
		_ = json.Unmarshal(b, &sshHosts)
	}
	// 老版本可能把本机当普通主机存过盘，清掉，避免出现两条「本机」
	kept := sshHosts[:0]
	for _, h := range sshHosts {
		if h.Kind == "local" || h.ID == localHost.ID {
			continue
		}
		kept = append(kept, h)
	}
	sshHosts = kept
	// 内置「本机」用真实主机名，卡片上一眼能认出是哪台
	if name, e := os.Hostname(); e == nil && name != "" {
		localHost.Host = name
	}
	// 本机终端是面板进程自己开的 shell，身份就是这个进程的账号 ——
	// 面板不一定以 root 跑（Windows 客户端更是 Administrator），别在卡片上硬写 root
	localHost.User = currentOSUser()
}

// currentOSUser 当前进程的账号名；Windows 的 user.Current 会带机器名前缀，去掉
func currentOSUser() string {
	if u, err := user.Current(); err == nil && u.Username != "" {
		name := u.Username
		if i := strings.LastIndexAny(name, `\/`); i >= 0 {
			name = name[i+1:]
		}
		if name != "" {
			return name
		}
	}
	for _, k := range []string{"USER", "USERNAME", "LOGNAME"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return v
		}
	}
	return "root"
}

func saveSshHostsLocked() error {
	b, _ := json.MarshalIndent(sshHosts, "", "  ")
	return os.WriteFile(dataPath("ssh_hosts.json"), b, 0o600)
}

func sshHostList() []SshHost {
	sshMu.RLock()
	defer sshMu.RUnlock()
	out := make([]SshHost, 0, len(sshHosts)+1)
	out = append(out, localHost)
	out = append(out, sshHosts...)
	return out
}

func sshHostByID(id string) (SshHost, bool) {
	if id == localHost.ID {
		return localHost, true
	}
	sshMu.RLock()
	defer sshMu.RUnlock()
	for _, h := range sshHosts {
		if h.ID == id {
			return h, true
		}
	}
	return SshHost{}, false
}

func sshNewID(h SshHost) string {
	sum := sha1.Sum([]byte(h.User + "@" + h.Host + ":" + strconv.Itoa(h.Port) + ":" + strconv.FormatInt(time.Now().UnixNano(), 10)))
	return hex.EncodeToString(sum[:6])
}

// 主机簿读写：密码留空表示「沿用原值」，前端编辑时不回传明文，避免密码在浏览器里兜一圈
func sshHostUpsert(in SshHost) (SshHost, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Host = strings.TrimSpace(in.Host)
	in.User = strings.TrimSpace(in.User)
	in.KeyPath = strings.TrimSpace(in.KeyPath)
	in.Group = strings.TrimSpace(in.Group)
	if in.Host == "" {
		return in, errors.New("主机地址不能为空")
	}
	if in.User == "" {
		return in, errors.New("用户名不能为空")
	}
	if in.Port == 0 {
		in.Port = 22
	}
	if in.Port < 1 || in.Port > 65535 {
		return in, errors.New("端口应在 1-65535 之间")
	}
	if in.Auth != "key" {
		in.Auth = "password"
	}
	if in.Auth == "key" && in.KeyPath == "" {
		return in, errors.New("选了密钥认证就要填私钥路径")
	}
	if in.Name == "" {
		in.Name = in.User + "@" + in.Host
	}

	dropID := ""
	sshMu.Lock()
	defer sshMu.Unlock()
	if in.ID == localHost.ID {
		return in, errors.New("内置的「本机」不能修改")
	}
	if in.ID == "" {
		in.ID = sshNewID(in)
		in.CreatedAt = time.Now().Unix()
		sshHosts = append(sshHosts, in)
	} else {
		found := false
		for i := range sshHosts {
			if sshHosts[i].ID != in.ID {
				continue
			}
			found = true
			old := sshHosts[i]
			// 密码/口令为空 = 不修改
			if in.Auth == "password" && in.Password == "" {
				in.Password = old.Password
			}
			if in.Auth == "key" && in.Passphrase == "" {
				in.Passphrase = old.Passphrase
			}
			if in.Auth != old.Auth && in.Password == "" && in.Passphrase == "" {
				in.Password, in.Passphrase = old.Password, old.Passphrase
			}
			in.CreatedAt = old.CreatedAt
			in.HostKeyFP = old.HostKeyFP
			sshHosts[i] = in
			// 地址 / 端口 / 账号 / 认证方式变了：连接池里那条是连到旧目标的，
			// 不丢掉的话卡片会继续读上一台机器（还显示在线），指纹也不该沿用
			if old.Host != in.Host || old.Port != in.Port || old.User != in.User || old.Auth != in.Auth {
				in.HostKeyFP = ""
				sshHosts[i] = in
				dropID = in.ID
			}
			break
		}
		if !found {
			return in, errors.New("主机不存在")
		}
	}
	if err := saveSshHostsLocked(); err != nil {
		return in, err
	}
	if dropID != "" {
		poolDropID(dropID)
	}
	return in, nil
}

func sshHostDelete(id string) error {
	if id == localHost.ID {
		return errors.New("内置的「本机」不能删除")
	}
	sshMu.Lock()
	idx := -1
	for i := range sshHosts {
		if sshHosts[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		sshMu.Unlock()
		return errors.New("主机不存在")
	}
	sshHosts = append(sshHosts[:idx], sshHosts[idx+1:]...)
	err := saveSshHostsLocked()
	sshMu.Unlock()
	if err != nil {
		return err
	}
	// 删掉的正好是当前数据源：切回本机，否则后面每个接口都会去连一个已经不存在的 id
	if srcID() == id {
		_ = srcSet("", true)
	}
	return nil
}

// 握手阶段只记主机指纹，不记「用过」——认证失败时不该把卡片刷成「刚刚」
func sshHostRememberFP(id string, fp string) {
	if fp == "" {
		return
	}
	sshMu.Lock()
	defer sshMu.Unlock()
	for i := range sshHosts {
		if sshHosts[i].ID == id {
			if sshHosts[i].HostKeyFP != fp {
				sshHosts[i].HostKeyFP = fp
				_ = saveSshHostsLocked()
			}
			return
		}
	}
}

// 连上之后才更新时间戳
func sshHostMarkUsed(id string) {
	if id == localHost.ID {
		atomic.StoreInt64(&localUsed, time.Now().Unix())
		return
	}
	sshMu.Lock()
	defer sshMu.Unlock()
	for i := range sshHosts {
		if sshHosts[i].ID == id {
			sshHosts[i].LastUsed = time.Now().Unix()
			_ = saveSshHostsLocked()
			return
		}
	}
}

// sshAuth 把主机配置换成认证方法
func sshAuth(h SshHost) ([]ssh.AuthMethod, error) {
	if h.Auth == "key" {
		p := expandHome(h.KeyPath)
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("读私钥失败：%v", err)
		}
		var signer ssh.Signer
		if h.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(b, []byte(h.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(b)
		}
		if err != nil {
			if strings.Contains(err.Error(), "encrypted") {
				return nil, errors.New("私钥有口令，请填写口令")
			}
			return nil, fmt.Errorf("解析私钥失败：%v", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	}
	if h.Password == "" {
		return nil, errors.New("没有可用的密码")
	}
	return []ssh.AuthMethod{ssh.Password(h.Password), ssh.KeyboardInteractive(
		func(name, instruction string, questions []string, echos []bool) ([]string, error) {
			ans := make([]string, len(questions))
			for i := range ans {
				ans[i] = h.Password
			}
			return ans, nil
		})}, nil
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, p[2:])
		}
	}
	return p
}

// sshDial 建立连接，超时 10 秒（握手 + 认证）
func sshDial(h SshHost) (*ssh.Client, error) { return sshDialOpt(h, true) }

// sshDialOpt 同 sshDial，但可以不要「记一笔最后使用时间」。
// 首页的主机卡片会定时探活每一台远端主机，那是后台轮询、不代表用户在用，
// 每探一次就落盘一次既没必要，也会把主机列表的顺序搅乱。
func sshDialOpt(h SshHost, markUsed bool) (*ssh.Client, error) {
	auths, err := sshAuth(h)
	if err != nil {
		return nil, err
	}
	addr := net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
	cfg := &ssh.ClientConfig{
		User:    h.User,
		Auth:    auths,
		Timeout: 10 * time.Second,
		// 主机指纹首次接受、之后比对：换过机器或中间人会被发现。
		// 终端是给「自己的机器」用的，不搞 known_hosts 文件那一套复杂流程。
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			fp := ssh.FingerprintSHA256(key)
			if h.HostKeyFP != "" && h.HostKeyFP != fp {
				return fmt.Errorf("主机指纹变了（原来 %s，现在是 %s），可能换了机器或有中间人；确认无误后删除该主机重新添加", h.HostKeyFP, fp)
			}
			sshHostRememberFP(h.ID, fp)
			return nil
		},
	}
	d := net.Dialer{Timeout: 10 * time.Second}
	conn, err := d.Dial("tcp", addr)
	if err != nil {
		return nil, friendSSHError(h, err)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		return nil, friendSSHError(h, err)
	}
	if markUsed {
		sshHostMarkUsed(h.ID)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// friendSSHError 把 x/crypto 的英文报错换成用户能照着做的说法。
// 认证失败是最常见的：服务端允许密码、但账号或密码不对，原文只有
// "ssh: unable to authenticate, attempted methods [none password]"，看不出来该改什么。
func friendSSHError(h SshHost, err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	addr := net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
	switch {
	case strings.Contains(msg, "unable to authenticate"),
		strings.Contains(msg, "no supported methods remain"),
		strings.Contains(msg, "permission denied"):
		method := "密码"
		if h.Auth == "key" {
			method = "私钥"
		}
		return fmt.Errorf("认证被 %s 拒绝了：用户「%s」的%s不对，或者这台机器不允许该用户用%s登录。"+
			"先确认端口没填错（现在是 %d），再点「编辑」把%s填对",
			addr, h.User, method, method, h.Port, method)
	case strings.Contains(msg, "handshake failed") && strings.Contains(msg, "no common algorithm"):
		return fmt.Errorf("%s 的 SSH 版本太老（或太新），和当前客户端没有共同算法；升级对端的 OpenSSH 再试", addr)
	case errors.Is(err, io.EOF):
		return fmt.Errorf("%s 的 22 端口能通但握手被直接断开，通常是 SSH 服务没开或端口被别的服务占用", addr)
	case strings.Contains(msg, "no route to host"):
		return fmt.Errorf("到 %s 没有路由：检查地址、子网，以及面板所在设备能否访问这个网段", addr)
	case strings.Contains(msg, "connection refused"):
		return fmt.Errorf("%s 拒绝连接：SSH 服务没启动，或者端口填错了（现在是 %d）", addr, h.Port)
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timeout"):
		return fmt.Errorf("连 %s 超时（10 秒没响应）：地址不通或被防火墙拦了", addr)
	case strings.Contains(msg, "no such host"):
		return fmt.Errorf("解析不了主机名「%s」：换成 IP，或者检查面板所在设备的 DNS", h.Host)
	}
	return err
}

/* ---------------- HTTP ---------------- */

func apiSshHosts(w http.ResponseWriter, r *http.Request) {
	list := sshHostList()
	// 本机固定第一位，其余按最近使用排
	local := list[0]
	local.LastUsed = atomic.LoadInt64(&localUsed)
	rest := list[1:]
	sort.SliceStable(rest, func(i, j int) bool {
		if rest[i].LastUsed != rest[j].LastUsed {
			return rest[i].LastUsed > rest[j].LastUsed
		}
		return rest[i].Name < rest[j].Name
	})
	views := make([]SshHostView, 0, len(list))
	views = append(views, local.view())
	for _, h := range rest {
		views = append(views, h.view())
	}
	ok(w, map[string]any{"hosts": views, "max_sessions": termMaxSessions})
}

func apiSshHostSave(w http.ResponseWriter, r *http.Request) {
	var in SshHost
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	h, err := sshHostUpsert(in)
	if err != nil {
		fail(w, err)
		return
	}
	ok(w, h.view())
}

func apiSshHostDelete(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if err := sshHostDelete(in.ID); err != nil {
		fail(w, err)
		return
	}
	ok(w, map[string]any{"deleted": in.ID})
}

// 试连：不建 PTY，只跑一条 uname 把系统信息带回来，用户能确认账号密码对不对
func apiSshTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	h, found := sshHostByID(in.ID)
	if !found {
		fail(w, errors.New("主机不存在"))
		return
	}
	if h.Kind == "local" {
		name, _ := os.Hostname()
		ok(w, map[string]any{"ms": 0, "banner": "本机（" + name + "），不开网络连接", "fp": ""})
		return
	}
	t0 := time.Now()
	cli, err := sshDial(h)
	if err != nil {
		fail(w, err)
		return
	}
	defer cli.Close()
	sess, err := cli.NewSession()
	if err != nil {
		fail(w, fmt.Errorf("开会话失败：%v", err))
		return
	}
	defer sess.Close()
	out, _ := sess.Output("uname -srm 2>/dev/null || echo unknown")
	ms := time.Since(t0).Milliseconds()
	fp := h.HostKeyFP
	if now, ok := sshHostByID(h.ID); ok {
		fp = now.HostKeyFP
	}
	ok(w, map[string]any{
		"ms":     ms,
		"banner": strings.TrimSpace(string(out)),
		"fp":     fp,
	})
}
