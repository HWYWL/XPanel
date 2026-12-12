package main

// SSH 终端会话：浏览器 ⇄ WebSocket ⇄ ssh.Session(PTY) ⇄ 远端 shell。
//
// WebSocket 是手写的 RFC 6455 服务端最小实现（项目零依赖，不引 gorilla）：
// 只做浏览器会用到的那几条——文本/二进制帧、分片续帧、ping/pong、close。
// 下行（服务端→浏览器）永远不掩码，上行必须解掩码，这两点最容易写错。
//
// 帧约定：
//   二进制帧 = 原始终端数据（双向）
//   文本帧   = JSON 控制消息：{"type":"resize","cols":120,"rows":30}、{"type":"exit","code":0}

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/creack/pty"
	"golang.org/x/crypto/ssh"
)

const (
	wsGUID          = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	termMaxSessions = 8
	wsMaxMessage    = 1 << 20 // 单条消息 1MB 上限，超了直接断
	wsWriteTO       = 10 * time.Second
	wsReadTO        = 90 * time.Second // 靠 25 秒一次的 ping/pong 续命，空闲终端不会被掐
)

var termActive int32 // 当前会话数

type wsConn struct {
	c  net.Conn
	br *bufio.Reader
	bw *bufio.Writer
	mu sync.Mutex // 输出 goroutine、pong、close 帧会并发写，必须串起来
}

func (w *wsConn) write(op byte, p []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := w.c.SetWriteDeadline(time.Now().Add(wsWriteTO)); err != nil {
		return err
	}
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|op)
	n := len(p)
	switch {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], uint64(n))
		hdr = append(hdr, b[:]...)
	}
	if _, err := w.bw.Write(hdr); err != nil {
		return err
	}
	if _, err := w.bw.Write(p); err != nil {
		return err
	}
	return w.bw.Flush()
}

func (w *wsConn) writeJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.write(0x1, b)
}

// readMessage 读一条完整消息（自动拼接分片），顺手回 pong
func (w *wsConn) readMessage() (byte, []byte, error) {
	var (
		op  byte
		buf []byte
	)
	for {
		if err := w.c.SetReadDeadline(time.Now().Add(wsReadTO)); err != nil {
			return 0, nil, err
		}
		b0, err := w.br.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		b1, err := w.br.ReadByte()
		if err != nil {
			return 0, nil, err
		}
		fin := b0&0x80 != 0
		opcode := b0 & 0x0F
		masked := b1&0x80 != 0
		ln := int(b1 & 0x7F)
		switch ln {
		case 126:
			var b [2]byte
			if _, err := io.ReadFull(w.br, b[:]); err != nil {
				return 0, nil, err
			}
			ln = int(binary.BigEndian.Uint16(b[:]))
		case 127:
			var b [8]byte
			if _, err := io.ReadFull(w.br, b[:]); err != nil {
				return 0, nil, err
			}
			ln = int(binary.BigEndian.Uint64(b[:]))
		}
		if ln > wsMaxMessage {
			return 0, nil, errors.New("消息过大")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(w.br, mask[:]); err != nil {
				return 0, nil, err
			}
		}
		payload := make([]byte, ln)
		if ln > 0 {
			if _, err := io.ReadFull(w.br, payload); err != nil {
				return 0, nil, err
			}
		}
		// 浏览器发来的帧一定带掩码；不带的按协议错误处理（宁可断开也不猜）
		if !masked {
			return 0, nil, errors.New("客户端帧未掩码")
		}
		for i := range payload {
			payload[i] ^= mask[i%4]
		}

		switch opcode {
		case 0x8: // close
			return 0x8, nil, io.EOF
		case 0x9: // ping
			_ = w.write(0xA, payload)
			continue
		case 0xA: // pong：把读 deadline 顶回去就够了
			continue
		case 0x1, 0x2: // 新消息
			if fin {
				return opcode, payload, nil
			}
			op, buf = opcode, payload
			continue
		case 0x0: // 续帧
			buf = append(buf, payload...)
			if len(buf) > wsMaxMessage {
				return 0, nil, errors.New("分片消息过大")
			}
			if fin {
				return op, buf, nil
			}
		}
	}
}

func wsAcceptKey(key string) string {
	h := sha1.Sum([]byte(key + wsGUID))
	return base64.StdEncoding.EncodeToString(h[:])
}

func wsUpgrade(w http.ResponseWriter, r *http.Request) (*wsConn, error) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		return nil, errors.New("不是 WebSocket 请求")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if key == "" {
		return nil, errors.New("缺少 Sec-WebSocket-Key")
	}
	hj, okHj := w.(http.Hijacker)
	if !okHj {
		return nil, errors.New("当前连接不支持接管")
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	resp := "HTTP/1.1 101 Switching Protocols\r\n" +
		"Upgrade: websocket\r\n" +
		"Connection: Upgrade\r\n" +
		"Sec-WebSocket-Accept: " + wsAcceptKey(key) + "\r\n\r\n"
	if _, err := rw.WriteString(resp); err != nil {
		conn.Close()
		return nil, err
	}
	if err := rw.Flush(); err != nil {
		conn.Close()
		return nil, err
	}
	// hijack 之后 http.Server 不再插手：超时、keepalive 全归这里管
	_ = conn.SetDeadline(time.Time{})
	return &wsConn{c: conn, br: rw.Reader, bw: rw.Writer}, nil
}

// termChan 把「远端 SSH PTY」和「本机 PTY」抹平成同一套读写/resize/等待
type termChan struct {
	readers []io.Reader
	in      io.Writer
	resize  func(cols, rows int) error
	wait    func() int
	close   func()
}

func openSshTerm(h SshHost, cols, rows int) (*termChan, error) {
	cli, err := sshDial(h)
	if err != nil {
		return nil, err
	}
	sess, err := cli.NewSession()
	if err != nil {
		cli.Close()
		return nil, fmt.Errorf("开会话失败：%v", err)
	}
	modes := ssh.TerminalModes{
		ssh.ECHO:          1,
		ssh.TTY_OP_ISPEED: 14400,
		ssh.TTY_OP_OSPEED: 14400,
	}
	if err := sess.RequestPty("xterm-256color", rows, cols, modes); err != nil {
		sess.Close()
		cli.Close()
		return nil, fmt.Errorf("申请 PTY 失败：%v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		sess.Close()
		cli.Close()
		return nil, err
	}
	stdout, _ := sess.StdoutPipe()
	stderr, _ := sess.StderrPipe()
	if err := sess.Shell(); err != nil {
		sess.Close()
		cli.Close()
		return nil, fmt.Errorf("启动 shell 失败：%v", err)
	}
	tc := &termChan{
		readers: []io.Reader{stdout, stderr},
		in:      stdin,
		resize:  func(c, r int) error { return sess.WindowChange(r, c) },
		wait: func() int {
			if err := sess.Wait(); err != nil {
				var ee *ssh.ExitError
				if errors.As(err, &ee) {
					return ee.ExitStatus()
				}
				return -1
			}
			return 0
		},
		close: func() { sess.Close(); cli.Close() },
	}
	return tc, nil
}

// 本机终端：直接在本机开一个 PTY 跑 $SHELL，不经过网络、不需要密码。
// 面板本身以 root 运行，所以这就是一个 root shell —— 和「面板能在本机做什么」的能力一致。
func openLocalTerm(cols, rows int) (*termChan, error) {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if shell == "" {
		shell = "/bin/bash"
	}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
	}
	cmd := exec.Command(shell)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	// 起手目录优先 $HOME，其次 root 的家目录，都没有就落在 /（systemd 环境下 HOME 常常是空的）
	if dir := os.Getenv("HOME"); dir != "" {
		cmd.Dir = dir
	} else if home, err := os.UserHomeDir(); err == nil && home != "" {
		cmd.Dir = home
	} else if os.Getuid() == 0 {
		if _, err := os.Stat("/root"); err == nil {
			cmd.Dir = "/root"
		}
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	if err != nil {
		return nil, fmt.Errorf("本机开 shell 失败：%v", err)
	}
	return &termChan{
		readers: []io.Reader{f},
		in:      f,
		resize:  func(c, r int) error { return pty.Setsize(f, &pty.Winsize{Rows: uint16(r), Cols: uint16(c)}) },
		wait: func() int {
			err := cmd.Wait()
			if err == nil {
				return 0
			}
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return ee.ExitCode()
			}
			return -1
		},
		close: func() {
			_ = f.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
		},
	}, nil
}

func openTerm(h SshHost, cols, rows int) (*termChan, error) {
	if h.Kind == "local" {
		sshHostMarkUsed(h.ID)
		return openLocalTerm(cols, rows)
	}
	return openSshTerm(h, cols, rows)
}

// apiTermWS 一次连接就是一条终端；断线即会话结束，不做断线重连（远端 shell 已随连接销毁）
func apiTermWS(w http.ResponseWriter, r *http.Request) {
	hostID := r.URL.Query().Get("host")
	cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
	rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
	if cols < 20 || cols > 500 {
		cols = 100
	}
	if rows < 5 || rows > 200 {
		rows = 30
	}

	if atomic.LoadInt32(&termActive) >= termMaxSessions {
		http.Error(w, "同时打开的终端太多（上限 "+strconv.Itoa(termMaxSessions)+" 个）", 429)
		return
	}

	h, found := sshHostByID(hostID)
	if !found {
		http.Error(w, "主机不存在", 400)
		return
	}

	// 先连再升级：失败时能用普通 HTTP 状态码把原因说清楚，
	// 升级之后再报错就只剩一条不透明的关闭帧
	tc, err := openTerm(h, cols, rows)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}

	ws, err := wsUpgrade(w, r)
	if err != nil {
		tc.close()
		return
	}
	atomic.AddInt32(&termActive, 1)
	defer atomic.AddInt32(&termActive, -1)
	defer tc.close()

	var once sync.Once
	stop := func() {
		once.Do(func() {
			tc.close()
			ws.c.Close()
		})
	}

	// 输出 → 浏览器
	pump := func(rd io.Reader, sz int) {
		buf := make([]byte, sz)
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				if e := ws.write(0x2, buf[:n]); e != nil {
					stop()
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	for i, rd := range tc.readers {
		sz := 16 << 10
		if i > 0 {
			sz = 4 << 10
		}
		go pump(rd, sz)
	}

	// 心跳：空闲终端靠它把读 deadline 顶回去，否则 90 秒就被当成断了
	go func() {
		t := time.NewTicker(25 * time.Second)
		defer t.Stop()
		for range t.C {
			if err := ws.write(0x9, nil); err != nil {
				return
			}
		}
	}()

	// 浏览器输入 → 远端；控制消息单独处理
	go func() {
		for {
			op, data, err := ws.readMessage()
			if err != nil {
				stop()
				return
			}
			if op == 0x2 {
				if _, err := tc.in.Write(data); err != nil {
					stop()
					return
				}
				continue
			}
			var m struct {
				Type string `json:"type"`
				Cols int    `json:"cols"`
				Rows int    `json:"rows"`
			}
			if json.Unmarshal(data, &m) != nil {
				continue
			}
			if m.Type == "resize" && m.Cols >= 20 && m.Rows >= 5 {
				_ = tc.resize(m.Cols, m.Rows)
			}
		}
	}()

	code := tc.wait()
	_ = ws.writeJSON(map[string]any{"type": "exit", "code": code})
	_ = ws.write(0x8, nil)
	stop()
}

func registerTermRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/term/ws", apiTermWS)
}
