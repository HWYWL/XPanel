//go:build linux

package main

/* 抓包：系统里不一定有 tcpdump，这里直接用 AF_PACKET 原始套接字
   自己收帧、自己写 pcap，下载下来 Wireshark 能直接打开。
   只有 Linux 有 AF_PACKET，其他平台的同名 handler 在 netdiag_cap_other.go。 */

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type NDCap struct {
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	At    string `json:"at"`
	Secs  int    `json:"secs"`
	Pkts  int    `json:"pkts"`
	Iface string `json:"iface"`
	Note  string `json:"note"`
}

type ndCapState struct {
	Running bool   `json:"running"`
	Iface   string `json:"iface"`
	Pkts    int    `json:"pkts"`
	Bytes   int64  `json:"bytes"`
	File    string `json:"file"`
	Left    int    `json:"left"`
	Err     string `json:"err"`
}

var (
	capMu    sync.Mutex
	capState = ndCapState{}
	capStop  chan bool
)

func ndCapDir() string {
	d := dataPath("capture")
	_ = os.MkdirAll(d, 0755)
	return d
}

func apiNDCapture(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("抓包"); err != nil {
		fail(w, err)
		return
	}
	capMu.Lock()
	st := capState
	capMu.Unlock()
	ok(w, map[string]any{
		"state": st,
		"list":  ndCapList(),
		"nics":  ndCapNics(),
		"root":  os.Geteuid() == 0,
	})
}

func ndCapNics() []string {
	out := []string{}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		if strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "veth") ||
			strings.HasPrefix(i.Name, "br-") || i.Name == "ovs-system" {
			continue
		}
		if strings.HasPrefix(i.Name, "eth") {
			out = append([]string{i.Name}, out...)
			continue
		}
		out = append(out, i.Name)
	}
	return out
}

func ndCapList() []NDCap {
	out := []NDCap{}
	ents, err := os.ReadDir(ndCapDir())
	if err != nil {
		return out
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".pcap") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		c := NDCap{Name: e.Name(), Size: fi.Size(), At: fi.ModTime().Format("01-02 15:04")}
		if b, err := os.ReadFile(filepath.Join(ndCapDir(), strings.TrimSuffix(e.Name(), ".pcap")+".json")); err == nil {
			var meta NDCap
			if json.Unmarshal(b, &meta) == nil {
				c.Pkts, c.Secs, c.Iface = meta.Pkts, meta.Secs, meta.Iface
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func apiNDCaptureStart(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("抓包"); err != nil {
		fail(w, err)
		return
	}
	var b struct {
		Iface  string `json:"iface"`
		Filter string `json:"filter"`
		Secs   int    `json:"secs"`
		Pkts   int    `json:"pkts"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	if b.Iface == "" {
		b.Iface = ndDefaultIface()
	}
	if b.Secs <= 0 || b.Secs > 30 {
		b.Secs = 10
	}
	if b.Pkts <= 0 || b.Pkts > 20000 {
		b.Pkts = 2000
	}
	capMu.Lock()
	if capState.Running {
		capMu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": false, "error": "已经在抓了，等这次结束"})
		return
	}
	name := "cap-" + time.Now().Format("20060102-150405") + ".pcap"
	capState = ndCapState{Running: true, Iface: b.Iface, File: name, Left: b.Secs}
	stop := make(chan bool, 1)
	capStop = stop
	capMu.Unlock()

	go ndCapRun(b.Iface, b.Filter, b.Secs, b.Pkts, name, stop)
	ok(w, map[string]any{"file": name})
}

func apiNDCaptureStop(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("抓包"); err != nil {
		fail(w, err)
		return
	}
	capMu.Lock()
	if capStop != nil {
		select {
		case capStop <- true:
		default:
		}
	}
	capMu.Unlock()
	ok(w, map[string]any{"stopped": true})
}

func apiNDCaptureDel(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("抓包"); err != nil {
		fail(w, err)
		return
	}
	name := filepath.Base(r.URL.Query().Get("name"))
	if name == "" || strings.Contains(name, "..") {
		writeJSON(w, 200, map[string]any{"ok": false, "error": "文件名不合法"})
		return
	}
	_ = os.Remove(filepath.Join(ndCapDir(), name))
	_ = os.Remove(filepath.Join(ndCapDir(), strings.TrimSuffix(name, ".pcap")+".json"))
	ok(w, map[string]any{"deleted": true})
}

func apiNDCaptureDownload(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.URL.Query().Get("name"))
	if name == "" || strings.Contains(name, "..") {
		http.Error(w, "bad name", 400)
		return
	}
	p := filepath.Join(ndCapDir(), name)
	if _, err := os.Stat(p); err != nil {
		http.Error(w, "not found", 404)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	http.ServeFile(w, r, p)
}

type ndFilter struct {
	Proto string // tcp / udp / icmp / ""
	Port  int
	Host  string
}

func ndParseFilter(s string) ndFilter {
	f := ndFilter{}
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return f
	}
	fs := strings.Fields(s)
	for i := 0; i < len(fs); i++ {
		switch fs[i] {
		case "tcp", "udp", "icmp":
			f.Proto = fs[i]
		case "port":
			if i+1 < len(fs) {
				f.Port, _ = strconv.Atoi(fs[i+1])
				i++
			}
		case "host":
			if i+1 < len(fs) {
				f.Host = fs[i+1]
				i++
			}
		}
	}
	return f
}

func (f ndFilter) match(pkt []byte) bool {
	if f.Proto == "" && f.Port == 0 && f.Host == "" {
		return true
	}
	if len(pkt) < 34 {
		return false
	}
	et := binary.BigEndian.Uint16(pkt[12:14])
	off := 14
	if et == 0x8100 && len(pkt) > 18 {
		off = 18
		et = binary.BigEndian.Uint16(pkt[16:18])
	}
	var proto string
	var src, dst net.IP
	var sp, dp int
	switch et {
	case 0x0800:
		if len(pkt) < off+20 {
			return false
		}
		ihl := int(pkt[off]&0x0f) * 4
		p := pkt[off+9]
		switch p {
		case 6:
			proto = "tcp"
		case 17:
			proto = "udp"
		case 1:
			proto = "icmp"
		}
		src = net.IP(pkt[off+12 : off+16])
		dst = net.IP(pkt[off+16 : off+20])
		if proto == "tcp" || proto == "udp" {
			if len(pkt) >= off+ihl+4 {
				sp = int(binary.BigEndian.Uint16(pkt[off+ihl : off+ihl+2]))
				dp = int(binary.BigEndian.Uint16(pkt[off+ihl+2 : off+ihl+4]))
			}
		}
	case 0x86DD:
		if len(pkt) < off+44 {
			return false
		}
		p := pkt[off+6]
		switch p {
		case 6:
			proto = "tcp"
		case 17:
			proto = "udp"
		case 58:
			proto = "icmp"
		}
		src = net.IP(pkt[off+8 : off+24])
		dst = net.IP(pkt[off+24 : off+40])
		if proto == "tcp" || proto == "udp" {
			if len(pkt) >= off+44 {
				sp = int(binary.BigEndian.Uint16(pkt[off+40 : off+42]))
				dp = int(binary.BigEndian.Uint16(pkt[off+42 : off+44]))
			}
		}
	default:
		return false
	}
	if f.Proto != "" && proto != f.Proto {
		return false
	}
	if f.Port != 0 && sp != f.Port && dp != f.Port {
		return false
	}
	if f.Host != "" {
		ip := net.ParseIP(f.Host)
		if ip == nil || (!ip.Equal(src) && !ip.Equal(dst)) {
			return false
		}
	}
	return true
}

// Linux 的 AF_PACKET 协议号要按网络字节序传（ETH_P_ALL = 0x0003 → 0x0300）
func htons(v uint16) uint16 { return v<<8 | v>>8 }

var htonsETHAll = htons(syscall.ETH_P_ALL)

func ndCapRun(iface, filter string, secs, maxPkts int, name string, stop chan bool) {
	defer func() {
		if r := recover(); r != nil {
			capMu.Lock()
			capState.Running = false
			capState.Err = fmt.Sprint(r)
			capMu.Unlock()
		}
	}()
	ifc, err := net.InterfaceByName(iface)
	if err != nil {
		ndCapFail("网卡不存在：" + iface)
		return
	}
	fd, err := syscall.Socket(syscall.AF_PACKET, syscall.SOCK_RAW, int(htonsETHAll))
	if err != nil {
		ndCapFail("打不开原始套接字（权限不足）：" + err.Error())
		return
	}
	defer syscall.Close(fd)
	// 收包超时设短一点，好让循环有机会看时间
	tv := syscall.Timeval{Sec: 0, Usec: 300000}
	_ = syscall.SetsockoptTimeval(fd, syscall.SOL_SOCKET, syscall.SO_RCVTIMEO, &tv)
	if err := syscall.Bind(fd, &syscall.SockaddrLinklayer{Protocol: htonsETHAll, Ifindex: ifc.Index}); err != nil {
		ndCapFail("绑定网卡失败：" + err.Error())
		return
	}
	f, err := os.Create(filepath.Join(ndCapDir(), name))
	if err != nil {
		ndCapFail("建文件失败：" + err.Error())
		return
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	// pcap 全局头
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr[0:], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(hdr[4:], 2)
	binary.LittleEndian.PutUint16(hdr[6:], 4)
	binary.LittleEndian.PutUint32(hdr[16:], 262144)
	binary.LittleEndian.PutUint32(hdr[20:], 1)
	bw.Write(hdr)

	flt := ndParseFilter(filter)
	buf := make([]byte, 262144)
	start := time.Now()
	pkts, bytes := 0, int64(0)
	finished := false
	for !finished {
		select {
		case <-stop:
			finished = true
			continue
		default:
		}
		if time.Since(start) >= time.Duration(secs)*time.Second {
			break
		}
		if pkts >= maxPkts {
			break
		}
		n, _, err := syscall.Recvfrom(fd, buf, 0)
		if err != nil || n <= 0 {
			if err == syscall.EAGAIN || err == syscall.EWOULDBLOCK || err == syscall.EINTR {
				continue
			}
			ndCapFail("收包失败：" + err.Error())
			break
		}
		if !flt.match(buf[:n]) {
			continue
		}
		now := time.Now()
		rec := make([]byte, 16)
		binary.LittleEndian.PutUint32(rec[0:], uint32(now.Unix()))
		binary.LittleEndian.PutUint32(rec[4:], uint32(now.Nanosecond()/1000))
		binary.LittleEndian.PutUint32(rec[8:], uint32(n))
		binary.LittleEndian.PutUint32(rec[12:], uint32(n))
		bw.Write(rec)
		bw.Write(buf[:n])
		pkts++
		bytes += int64(n) + 16
		if pkts%20 == 0 {
			capMu.Lock()
			capState.Pkts, capState.Bytes = pkts, bytes
			capState.Left = secs - int(time.Since(start).Seconds())
			if capState.Left < 0 {
				capState.Left = 0
			}
			capMu.Unlock()
		}
	}
	bw.Flush()
	f.Close()
	meta := NDCap{Pkts: pkts, Secs: int(time.Since(start).Seconds()), Iface: iface}
	mb, _ := json.Marshal(meta)
	_ = os.WriteFile(filepath.Join(ndCapDir(), strings.TrimSuffix(name, ".pcap")+".json"), mb, 0644)

	if pkts == 0 {
		// 一个包都没抓到，文件留着没意义
		_ = os.Remove(filepath.Join(ndCapDir(), name))
		capMu.Lock()
		failed := capState.Err != ""
		capMu.Unlock()
		if !failed {
			ndCapFail("这段时间内没有匹配的包（过滤器太严，或者网卡选错了）")
		}
		return
	}
	capMu.Lock()
	capState.Running = false
	capState.Pkts, capState.Bytes, capState.Left = pkts, bytes, 0
	capMu.Unlock()
}

func ndCapFail(msg string) {
	capMu.Lock()
	capState.Running = false
	capState.Err = msg
	capMu.Unlock()
}
