package main

/* 开机自启的服务：三种系统三套东西。
   - systemd：systemctl list-unit-files / enable / disable
   - OpenWrt 的 procd：/etc/init.d/<name> enabled|enable|disable|start|stop，
     运行状态得问 ubus（procd 自己的 RPC）
   - macOS 的 launchd：launchctl list / load -w / unload -w

   面板只把结果整理成 SvcAuto，界面不用关心底下是哪个 init。 */

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// svcAutoPlat 按目标机的 init 取「开机自启项」
func svcAutoPlat() []SvcAuto {
	switch hostPlatGet().Init {
	case "procd":
		return svcAutoProcd()
	case "launchd":
		return svcAutoLaunchd()
	}
	return nil
}

/* ---------------- OpenWrt / procd ---------------- */

func svcAutoProcd() []SvcAuto {
	const script = `for f in /etc/init.d/*; do
  [ -x "$f" ] || continue
  n=${f##*/}
  if "$f" enabled >/dev/null 2>&1; then en=1; else en=0; fi
  echo "$n|$en"
done`
	out, err := runCmd("sh", "-c", script)
	if err != nil {
		return nil
	}
	running := procdRunning()
	var res []SvcAuto
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) < 2 || f[0] == "" {
			continue
		}
		name := f[0]
		// busybox 的 init 脚本名字里没有 .service 后缀，和 systemd 那套保持一致地去掉
		it := SvcAuto{
			Type: "procd", Name: name, Kind: "sys",
			Enabled: f[1] == "1", Important: svcIsImportant(name),
			What: "OpenWrt 服务", Effect: "开机自动启动",
		}
		if st, ok := running[name]; ok {
			it.State = st
		} else {
			it.State = "stopped"
		}
		res = append(res, it)
	}
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].Enabled != res[j].Enabled {
			return res[i].Enabled
		}
		return res[i].Name < res[j].Name
	})
	return res
}

// procdRunning 问一次 ubus：service list 的 JSON 里每个服务有 instances，
// 任一实例 running 且带 pid 就算在跑。ubus 不可用就返回空表（状态显示 stopped）。
func procdRunning() map[string]string {
	out := map[string]string{}
	b, err := runCmd("ubus", "call", "service", "list")
	if err != nil || b == "" {
		return out
	}
	var raw map[string]struct {
		Instances map[string]struct {
			Running bool `json:"running"`
			PID     int  `json:"pid"`
		} `json:"instances"`
	}
	if json.Unmarshal([]byte(b), &raw) != nil {
		return out
	}
	for name, svc := range raw {
		for _, inst := range svc.Instances {
			if inst.Running && inst.PID > 0 {
				out[name] = "running"
				break
			}
		}
	}
	return out
}

/* ---------------- macOS / launchd ---------------- */

// launchdPlistDirs 只看「装进来的」那些，不列 Apple 自带的上百个系统服务
var launchdPlistDirs = []string{"/Library/LaunchDaemons", "/Library/LaunchAgents"}

func svcAutoLaunchd() []SvcAuto {
	loaded := launchdLoaded()
	var res []SvcAuto
	seen := map[string]bool{}
	for _, dir := range launchdPlistDirs {
		list, err := hostGlob(dir + "/*.plist")
		if err != nil {
			continue
		}
		for _, p := range list {
			label := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], ".plist")
			if seen[label] {
				continue
			}
			seen[label] = true
			it := SvcAuto{
				Type: "launchd", Name: label, Kind: "sys",
				Enabled: true, Important: svcIsImportant(label),
				What: "launchd 守护项", Effect: "登录 / 开机自动启动",
			}
			if st, ok := loaded[label]; ok {
				it.State = st
			} else if strings.HasPrefix(dir, "/Library/LaunchDaemons") && !isRootUser() {
				// 非 root 的 launchctl list 看不到系统守护项：别断言「没在跑」，
				// 标成未知，界面会显示 — 而不是骗人说已停止
				it.State = "unknown"
			} else {
				it.Enabled, it.State = false, "stopped"
			}
			res = append(res, it)
		}
	}
	sort.SliceStable(res, func(i, j int) bool {
		if res[i].Enabled != res[j].Enabled {
			return res[i].Enabled
		}
		return res[i].Name < res[j].Name
	})
	return res
}

// launchdLoaded launchctl list 的三列：PID、上次退出码、Label（PID 为 - 表示没在跑）
func launchdLoaded() map[string]string {
	out := map[string]string{}
	b, err := runCmd("launchctl", "list")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(b, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 || f[2] == "Label" {
			continue
		}
		if f[0] == "-" {
			out[f[2]] = "stopped"
		} else {
			out[f[2]] = "running"
		}
	}
	return out
}

/* ---------------- 动作分发 ---------------- */

// svcDoAction 起停服务。返回给界面看的错误文本。
func svcDoAction(action, name string) error {
	switch hostPlatGet().Init {
	case "procd":
		out, err := runCmd("/etc/init.d/"+name, action)
		if err != nil {
			return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
		}
		return nil
	case "launchd":
		if action == "restart" {
			runCmd("launchctl", "stop", name)
			time.Sleep(300 * time.Millisecond)
			action = "start"
		}
		out, err := runCmd("launchctl", action, name)
		if err != nil {
			return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
		}
		return nil
	}
	out, err := runCmd("systemctl", action, name)
	if err != nil {
		return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
	}
	return nil
}

// svcDoToggle 开关开机自启
func svcDoToggle(name string, enable bool) error {
	switch hostPlatGet().Init {
	case "procd":
		act := "disable"
		if enable {
			act = "enable"
		}
		out, err := runCmd("/etc/init.d/"+name, act)
		if err != nil {
			return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
		}
		return nil
	case "launchd":
		path := launchdPlistPath(name)
		if path == "" {
			return fmt.Errorf("找不到 %s 的 plist", name)
		}
		act := "unload"
		if enable {
			act = "load"
		}
		out, err := runCmd("launchctl", act, "-w", path)
		if err != nil {
			return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
		}
		return nil
	}
	act := "disable"
	if enable {
		act = "enable"
	}
	out, err := runCmd("systemctl", act, name)
	if err != nil {
		return fmt.Errorf("%s %s", strings.TrimSpace(out), err)
	}
	return nil
}

func launchdPlistPath(label string) string {
	for _, dir := range launchdPlistDirs {
		p := dir + "/" + label + ".plist"
		if _, err := hostStat(p); err == nil {
			return p
		}
	}
	return ""
}

// isRootUser 面板是以什么身份连的这台机器
func isRootUser() bool {
	return currentOSUser() == "root"
}
