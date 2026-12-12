package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// USB 设备：从 sysfs 读总线和设备号，顺带把落在 /dev/sdX 上的块设备标出来，
// 这样插着的 U 盘 / 硬盘盒能直接做容量校验。

type UsbDevice struct {
	Bus       string `json:"bus"`
	Device    string `json:"device"`
	VIDPID    string `json:"vid_pid"`
	Name      string `json:"name"`
	Vendor    string `json:"vendor"`
	BlockDev  string `json:"block_dev"`
	SizeBytes uint64 `json:"size_bytes"`
	SpeedMbps int    `json:"speed_mbps"`
}

type UsbVerify struct {
	State     string `json:"state"` // idle/running/done/error
	Dev       string `json:"dev"`
	WrittenMB int64  `json:"written_mb"`
	TotalMB   int64  `json:"total_mb"`
	Ok        bool   `json:"ok"`
	Message   string `json:"message"`
	Error     string `json:"error"`
	ActualMB  int64  `json:"actual_mb"`
}

var (
	usbMu     sync.Mutex
	usbVerify = UsbVerify{State: "idle"}
	usbCancel atomic.Bool
)

// usbBlockMap USB 设备名（如 1-1）→ /dev/sdX
func usbBlockMap() map[string]struct {
	Dev  string
	Size uint64
} {
	out := map[string]struct {
		Dev  string
		Size uint64
	}{}
	entries, _ := hostReadDir("/sys/block")
	for _, e := range entries {
		n := e.Name()
		if !strings.HasPrefix(n, "sd") && !strings.HasPrefix(n, "mmcblk") {
			continue
		}
		link, err := filepath.EvalSymlinks("/sys/block/" + n)
		if err != nil || !strings.Contains(link, "/usb") {
			continue
		}
		// .../usb1/1-1/1-1:1.0/host0/target0:0:0/0:0:0:0
		parts := strings.Split(link, "/")
		usbName := ""
		for i, p := range parts {
			if p == "usb1" || strings.HasPrefix(p, "usb") {
				if i+1 < len(parts) {
					usbName = parts[i+1]
				}
				break
			}
		}
		if usbName == "" {
			continue
		}
		size, _ := strconv.ParseUint(readTrim("/sys/block/"+n+"/size"), 10, 64)
		out[usbName] = struct {
			Dev  string
			Size uint64
		}{"/dev/" + n, size * 512}
	}
	return out
}

func usbDevices() []UsbDevice {
	blocks := usbBlockMap()
	entries, _ := hostReadDir("/sys/bus/usb/devices")
	var out []UsbDevice
	for _, e := range entries {
		n := e.Name()
		if strings.Contains(n, ":") {
			continue
		}
		dir := "/sys/bus/usb/devices/" + n
		vid := readTrim(dir + "/idVendor")
		if vid == "" || vid == "1d6b" { // 根集线器不算外接设备
			continue
		}
		pid := readTrim(dir + "/idProduct")
		d := UsbDevice{
			Bus:    readTrim(dir + "/busnum"),
			Device: readTrim(dir + "/devnum"),
			VIDPID: vid + ":" + pid,
			Name:   readTrim(dir + "/product"),
			Vendor: readTrim(dir + "/manufacturer"),
		}
		if d.Name == "" {
			d.Name = d.Vendor
		}
		if d.Name == "" {
			d.Name = "USB 设备 " + d.VIDPID
		}
		if sp, err := strconv.Atoi(readTrim(dir + "/speed")); err == nil {
			d.SpeedMbps = sp
		}
		if b, okb := blocks[n]; okb {
			d.BlockDev = b.Dev
			d.SizeBytes = b.Size
		}
		out = append(out, d)
	}
	return out
}

func apiHwUSB(w http.ResponseWriter, r *http.Request) {
	devs := usbDevices()
	if devs == nil {
		devs = []UsbDevice{}
	}
	ok(w, map[string]any{"devices": devs})
}

func usbMountPoint(dev string) string {
	b, err := hostReadFile("/proc/mounts")
	if err != nil {
		return ""
	}
	best := ""
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		src := f[0]
		// /dev/sda1 也算，只要挂在 /media 之类的位置
		if src == dev || strings.HasPrefix(src, dev) {
			if len(src) > len(best) {
				best = f[1]
			}
		}
	}
	return best
}

func usbVerifyStatus() UsbVerify {
	usbMu.Lock()
	defer usbMu.Unlock()
	return usbVerify
}

func startUsbVerify(dev string) error {
	mnt := usbMountPoint(dev)
	if mnt == "" {
		return errString("这个设备没有挂载，先挂上再检测")
	}
	usbMu.Lock()
	if usbVerify.State == "running" {
		usbMu.Unlock()
		return errString("已经有一个检测在跑")
	}
	sizeMB := int64(512)
	if b, err := hostReadFile("/sys/block/" + strings.TrimPrefix(dev, "/dev/") + "/size"); err == nil {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err == nil && v > 0 {
			mb := v * 512 / (1024 * 1024)
			if mb > 0 && mb < sizeMB {
				sizeMB = mb
			}
		}
	}
	usbVerify = UsbVerify{State: "running", Dev: dev, TotalMB: sizeMB}
	usbCancel.Store(false)
	usbMu.Unlock()

	go func() {
		path := filepath.Join(mnt, ".xpanel-usbverify.tmp")
		f, err := os.Create(path)
		if err != nil {
			usbMu.Lock()
			usbVerify.State, usbVerify.Error = "error", "写入失败："+err.Error()
			usbVerify.Message = "无法在挂载点创建文件（只读或没权限）"
			usbMu.Unlock()
			return
		}
		defer func() {
			f.Close()
			_ = hostRemove(path)
		}()
		buf := make([]byte, 1<<20)
		var written int64
		for written < sizeMB {
			if usbCancel.Load() {
				usbMu.Lock()
				usbVerify.State = "done"
				usbVerify.Ok = false
				usbVerify.Message = "已取消检测"
				usbVerify.ActualMB = written
				usbMu.Unlock()
				return
			}
			n, werr := f.Write(buf)
			if n > 0 {
				written += int64(n)
				usbMu.Lock()
				usbVerify.WrittenMB = written / (1024 * 1024)
				usbMu.Unlock()
			}
			if werr != nil {
				_ = f.Sync()
				usbMu.Lock()
				usbVerify.State = "done"
				usbVerify.Ok = false
				usbVerify.ActualMB = written / (1024 * 1024)
				usbVerify.Error = werr.Error()
				usbVerify.Message = "只写进了 " + strconv.FormatInt(written/(1024*1024), 10) + " MB，实际容量小于标称"
				usbMu.Unlock()
				return
			}
		}
		_ = f.Sync()
		usbMu.Lock()
		usbVerify.State = "done"
		usbVerify.Ok = true
		usbVerify.ActualMB = written / (1024 * 1024)
		usbVerify.Message = "写入 " + strconv.FormatInt(usbVerify.ActualMB, 10) + " MB 全部成功，容量正常"
		usbMu.Unlock()
	}()
	return nil
}

func apiHwUSBVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		ok(w, usbVerifyStatus())
		return
	}
	var in struct {
		Dev string `json:"dev"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Dev == "" {
		fail(w, errString("缺少设备名"))
		return
	}
	if err := startUsbVerify(in.Dev); err != nil {
		fail(w, err)
		return
	}
	ok(w, usbVerifyStatus())
}

func apiHwUSBVerifyStatus(w http.ResponseWriter, r *http.Request) {
	ok(w, usbVerifyStatus())
}

func apiHwUSBVerifyStop(w http.ResponseWriter, r *http.Request) {
	usbCancel.Store(true)
	ok(w, usbVerifyStatus())
}
