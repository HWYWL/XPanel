package main

import (
	"bufio"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type AppInfo struct {
	Name      string `json:"name"`
	Title     string `json:"title"`
	Version   string `json:"version"`
	Desc      string `json:"desc"`
	Maintain  string `json:"maintainer"`
	Source    string `json:"source"`
	Port      string `json:"port"`
	Running   bool   `json:"running"`
	Icon      string `json:"icon"`
	URL       string `json:"url"`
	Installed string `json:"installed"`
}

func parseManifest(p string) map[string]string {
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	m := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		i := strings.Index(line, "=")
		if i <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:i])
		v := strings.TrimSpace(line[i+1:])
		if strings.HasPrefix(v, "\"") || strings.HasSuffix(v, "\"") {
			// 官方清单里有 desc="""...""" 这种多重引号写法，全部剥掉
			v = strings.Trim(v, "\"")
		}
		if k == "changelog" {
			continue
		}
		if _, exists := m[k]; !exists {
			m[k] = v
		}
	}
	return m
}

// readI18nCommon 读取飞牛应用的 i18n/zh 文件，返回 [common] 段键值。
// 官方应用的 manifest 里常写 display_name="${common.display_name}"，
// 真实文案放在 i18n 中，不解析就会把占位符直接显示出来。
func readI18nCommon(appDir string) map[string]string {
	out := map[string]string{}
	for _, n := range []string{"zh", "zh-CN", "zh_CN"} {
		b, err := os.ReadFile(filepath.Join(appDir, "i18n", n))
		if err != nil {
			continue
		}
		section := ""
		sc := bufio.NewScanner(strings.NewReader(string(b)))
		sc.Buffer(make([]byte, 1024*1024), 1024*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = strings.Trim(line, "[]")
				continue
			}
			if section != "common" {
				continue
			}
			i := strings.Index(line, "=")
			if i <= 0 {
				continue
			}
			k := strings.TrimSpace(line[:i])
			v := strings.Trim(strings.TrimSpace(line[i+1:]), "\"")
			if _, ok := out[k]; !ok {
				out[k] = v
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

// resolveI18n 把 ${common.display_name} / $"common.desc" 这类占位符换成 i18n 文案。
func resolveI18n(v string, i18n map[string]string) string {
	if v == "" || (!strings.Contains(v, "${") && !strings.Contains(v, "$\"")) {
		return v
	}
	s := v
	for i := 0; i < 8; i++ {
		start := strings.Index(s, "${")
		endCh, endLen := "}", 1
		if start < 0 {
			start = strings.Index(s, "$\"")
			endCh, endLen = "\"", 1
		}
		if start < 0 {
			break
		}
		rel := strings.Index(s[start+2:], endCh)
		if rel < 0 {
			break
		}
		key := s[start+2 : start+2+rel]
		rep := ""
		if strings.Contains(key, ".") {
			parts := strings.SplitN(key, ".", 2)
			if parts[0] == "common" {
				rep = i18n[parts[1]]
			}
		} else {
			rep = i18n[key]
		}
		s = s[:start] + rep + s[start+2+rel+endLen:]
	}
	return strings.Trim(strings.TrimSpace(s), "\"")
}

// cleanHTML 去掉官方描述里的标签与实体，压成一行，供列表展示。
func cleanHTML(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	depth := 0
	for _, r := range s {
		switch r {
		case '<':
			depth++
		case '>':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 {
				b.WriteRune(r)
			}
		}
	}
	out := b.String()
	rep := [][2]string{
		{"&nbsp;", " "}, {"&lt;", "<"}, {"&gt;", ">"}, {"&quot;", "\""},
		{"&#39;", "'"}, {"&amp;", "&"}, {"\\n", " "}, {"\n", " "}, {"\t", " "},
	}
	for _, r := range rep {
		out = strings.ReplaceAll(out, r[0], r[1])
	}
	return strings.Join(strings.Fields(out), " ")
}

func installedApps() []AppInfo {
	entries, _ := os.ReadDir(plat.AppsDir)
	ports := listeningPorts()
	portSet := map[string]bool{}
	for _, p := range ports {
		portSet[p.Port] = true
	}
	var out []AppInfo
	for _, e := range entries {
		name := e.Name()
		base := filepath.Join(plat.AppsDir, name)
		m := parseManifest(filepath.Join(base, "manifest"))
		if m == nil {
			continue
		}
		a := AppInfo{
			Name:      name,
			Title:     m["display_name"],
			Version:   m["version"],
			Desc:      m["desc"],
			Maintain:  m["maintainer"],
			Source:    m["source"],
			Port:      m["service_port"],
			Installed: m["install_time"],
		}
		if strings.Contains(a.Title, "$") || strings.Contains(a.Desc, "$") {
			i18n := readI18nCommon(base)
			a.Title = resolveI18n(a.Title, i18n)
			a.Desc = resolveI18n(a.Desc, i18n)
		}
		a.Desc = cleanHTML(a.Desc)
		if a.Title == "" || strings.Contains(a.Title, "$") {
			a.Title = name
		}
		if a.Port != "" && portSet[a.Port] {
			a.Running = true
		}
		if fi, err := os.Stat(filepath.Join(base, "target", "app.sock")); err == nil && fi.Mode()&os.ModeSocket != 0 {
			a.Running = true
		}
		type iconCand struct {
			rel  string
			isUI bool
		}
		for _, cand := range []iconCand{
			{"ICON.PNG", false}, {"ICON_256.PNG", false},
			{"ui/images/icon_64.png", true}, {"ui/images/icon_128.png", true},
		} {
			if _, err := os.Stat(filepath.Join(base, filepath.FromSlash(cand.rel))); err == nil {
				a.Icon = "/api/appicon?name=" + name
				if cand.isUI {
					a.Icon += "&size=ui"
				}
				break
			}
		}
		if p := m["service_port"]; p != "" {
			a.URL = "http://" + localIP() + ":" + p
		}
		out = append(out, a)
	}
	return out
}

func localIP() string {
	// 优先物理网卡与 OVS 桥（飞牛常用 eth0-ovs），避开 docker0/br-* 这类内部网桥
	for _, kind := range []string{"eth", "ovs", "wifi"} {
		for _, i := range interfaces() {
			if i.HasV4 && i.Kind == kind && i.IP != "" {
				return i.IP
			}
		}
	}
	for _, i := range interfaces() {
		if i.HasV4 && i.IP != "" && i.Kind != "bridge" {
			return i.IP
		}
	}
	for _, i := range interfaces() {
		if i.HasV4 && i.IP != "" {
			return i.IP
		}
	}
	return "127.0.0.1"
}

func apiApps(w http.ResponseWriter, r *http.Request) {
	apps := installedApps()
	running := 0
	for _, a := range apps {
		if a.Running {
			running++
		}
	}
	ok(w, map[string]any{"apps": apps, "total": len(apps), "running": running})
}

func apiAppIcon(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !safeToken(name) {
		http.NotFound(w, r)
		return
	}
	size := r.URL.Query().Get("size")
	var path string
	switch size {
	case "256":
		path = filepath.Join(plat.AppsDir, name, "ICON_256.PNG")
	case "ui":
		path = filepath.Join(plat.AppsDir, name, "ui", "images", "icon_64.png")
	default:
		path = filepath.Join(plat.AppsDir, name, "ICON.PNG")
		if _, err := os.Stat(path); err != nil {
			path = filepath.Join(plat.AppsDir, name, "ICON_256.PNG")
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

func apiAbout(w http.ResponseWriter, r *http.Request) {
	st, _ := os.Stat(filepath.Join(plat.AppsDir, plat.AppID))
	var inst string
	if st != nil {
		inst = st.ModTime().Format("2006-01-02 15:04")
	}
	ok(w, map[string]any{
		"version":   version,
		"build":     buildNum,
		"installed": inst,
		"go":        goVersion(),
		"host":      hostname(),
		"os":        osPrettyName(),
		"kernel":    kernelRelease(),
		"arch":      archName(),
		"uptime":    uptimeText(),
		"cores":     cpuCores(),
		"mem":       fmtBytes(readMemInfo().Total),
		"data_dir":  dataDir,
		"app_id":    plat.AppID,
		"fnos":      plat.FnOS,
	})
}

func goVersion() string {
	// 构建期注入的常量即可，避免运行时依赖
	return "1.22"
}

func atoi(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}
