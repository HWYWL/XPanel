package main

// 应用商店（多软件源）
//
// 数据来源是一份 apps.json 索引（conversun/fnos-apps 的约定格式），本文件负责：
//   · 软件源配置：默认内置 conversun/fnos-apps，可以改、可以加多个，可单独停用
//   · 索引抓取：github 仓库页 / tree 分支 / 直接 apps.json 地址都认，多源并发拉、合并去重
//   · 安装包：按当前架构从 release 资产里选包，下载完交给 appcenter-cli 安装
//
// 装包走的是飞牛自己的 appcenter-cli，不自己解 fpk、不自己写桌面数据，出问题也只影响这一条。

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	stDefaultSrcID = "fnos-apps"
	stConfigFile   = "store.json"
	stCacheFile    = "store_cache.json"
	stPkgDir       = "pkgs"
	stIconDir      = "store_icons"
	// 下载回退：GitHub 直连被卡时按顺序换镜像前缀（前缀 + 原始 github 地址）
	stMirrors = "|https://ghfast.top/|https://ghproxy.net/"
)

type StSource struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
	Builtin bool   `json:"builtin,omitempty"`

	// 以下是运行时状态，不写盘
	OK        bool   `json:"ok"`
	Count     int    `json:"count"`
	Error     string `json:"error,omitempty"`
	FetchedAt string `json:"fetched_at,omitempty"`
}

type StConfig struct {
	Sources    []StSource `json:"sources"`
	ProxyURL   string     `json:"proxy_url"`
	SyncMins   int        `json:"sync_interval_mins"`
	AutoDelete bool       `json:"auto_delete_pkg"`
	AutoUpdate bool       `json:"auto_update_apps"`
}

type StApp struct {
	Slug            string   `json:"slug"`
	Appname         string   `json:"appname"`
	FilePrefix      string   `json:"file_prefix"`
	DisplayName     string   `json:"display_name"`
	Description     string   `json:"description"`
	Version         string   `json:"version"`
	FpkVersion      string   `json:"fpk_version"`
	ReleaseTag      string   `json:"release_tag"`
	ServicePort     int      `json:"service_port"`
	HomepageURL     string   `json:"homepage_url"`
	IconURL         string   `json:"icon_url"`
	Platforms       []string `json:"platforms"`
	UpdatedAt       string   `json:"updated_at"`
	DownloadCount   int64    `json:"download_count"`
	AppType         string   `json:"app_type"`
	Category        string   `json:"category"`
	PostInstallNote string   `json:"post_install_note"`

	// 有的源直接给出安装包地址，有就优先用
	FpkURL string `json:"fpk_url,omitempty"`

	Src     string `json:"src"`
	SrcName string `json:"src_name"`
}

type stCache struct {
	UpdatedAt string                 `json:"updated_at"`
	Sources   map[string]stCacheItem `json:"sources"`
}

type stCacheItem struct {
	Apps      []StApp `json:"apps"`
	FetchedAt string  `json:"fetched_at"`
	Error     string  `json:"error,omitempty"`
}

var (
	stMu     sync.Mutex // 保护 stCfg / stCacheV 这两个全局
	stCatMu  sync.Mutex // 目录构建串行化：并发拉取会重复抓取，也会并发写缓存 map
	stCfg    *StConfig
	stCacheV *stCache
)

/* ---------------- 配置 ---------------- */

func stDefaultConfig() *StConfig {
	return &StConfig{
		Sources: []StSource{{
			ID: stDefaultSrcID, Name: "fnOS Apps",
			URL: "https://github.com/conversun/fnos-apps", Enabled: true, Builtin: true,
		}},
		SyncMins:   30,
		AutoDelete: true,
	}
}

func stLoad() *StConfig {
	stMu.Lock()
	defer stMu.Unlock()
	return stLoadLocked()
}

// stLoadLocked 调用方需持有 stMu
func stLoadLocked() *StConfig {
	if stCfg != nil {
		return stCfg
	}
	c := stDefaultConfig()
	if b, err := os.ReadFile(dataPath(stConfigFile)); err == nil {
		var got StConfig
		if json.Unmarshal(b, &got) == nil && len(got.Sources) > 0 {
			if got.SyncMins <= 0 {
				got.SyncMins = 30
			}
			changed := false
			for i := range got.Sources {
				// 老配置里的 id 可能与当前解析规则不一致（地址改过），统一按地址重算一遍
				if id, _, _, _, _, _ := stSourceMeta(got.Sources[i].URL); id != "" && id != got.Sources[i].ID {
					got.Sources[i].ID = id
					changed = true
				}
				if got.Sources[i].ID == stDefaultSrcID {
					got.Sources[i].Builtin = true
				}
			}
			if changed {
				// id 变了缓存键就对不上，直接作废，下一次请求按新键重新拉一遍
				_ = os.Remove(dataPath(stCacheFile))
				// 顺手把归一化后的配置写回磁盘，别每次启动都算一遍
				_ = os.WriteFile(dataPath(stConfigFile), stMarshalCfg(&got), 0o600)
			}
			c = &got
		}
	}
	stCfg = c
	return stCfg
}

// stMarshalCfg 只把配置本身写进文件：ok/count/fetched_at 这些是运行时状态，
// 落盘下次读出来会误导（比如显示「0 个应用」但其实还没拉）。
func stMarshalCfg(c *StConfig) []byte {
	type srcCfg struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		URL     string `json:"url"`
		Enabled bool   `json:"enabled"`
		Builtin bool   `json:"builtin,omitempty"`
	}
	type cfgCfg struct {
		Sources    []srcCfg `json:"sources"`
		ProxyURL   string   `json:"proxy_url"`
		SyncMins   int      `json:"sync_interval_mins"`
		AutoDelete bool     `json:"auto_delete_pkg"`
		AutoUpdate bool     `json:"auto_update_apps"`
	}
	out := cfgCfg{ProxyURL: c.ProxyURL, SyncMins: c.SyncMins, AutoDelete: c.AutoDelete, AutoUpdate: c.AutoUpdate}
	for _, s := range c.Sources {
		out.Sources = append(out.Sources, srcCfg{ID: s.ID, Name: s.Name, URL: s.URL, Enabled: s.Enabled, Builtin: s.Builtin})
	}
	b, _ := json.MarshalIndent(out, "", " ")
	return b
}

func stSave(c *StConfig) error {
	b := stMarshalCfg(c)
	if err := os.WriteFile(dataPath(stConfigFile), b, 0o600); err != nil {
		return err
	}
	stMu.Lock()
	stCfg = c
	// 源变了，缓存整体作废
	stCacheV = nil
	stMu.Unlock()
	_ = os.Remove(dataPath(stCacheFile))
	return nil
}

/* ---------------- 软件源地址解析 ---------------- */

// stSourceMeta 把一个用户填的地址拆成「源 id / 展示名 / 索引候选地址」。
// 认这几种写法：
//
//	https://github.com/owner/repo
//	https://github.com/owner/repo/tree/branch[/sub]
//	owner/repo
//	https://raw.githubusercontent.com/owner/repo/branch/apps.json（或任意 .json 地址）
func stSourceMeta(raw string) (id, name, owner, repo, branch string, candidates []string) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return
	}
	lower := strings.ToLower(s)

	if strings.HasSuffix(lower, ".json") {
		// 直接给索引地址：没有 owner/repo 概念，id 用地址哈希
		id = "src-" + stHash8(s)
		u, err := url.Parse(s)
		if err == nil {
			name = u.Host
			if p := strings.Trim(u.Path, "/"); p != "" {
				name = u.Host + "/" + p
			}
		} else {
			name = s
		}
		candidates = []string{s}
		return
	}

	// github 仓库 / tree
	if i := strings.Index(lower, "github.com/"); i >= 0 {
		rest := s[i+len("github.com/"):]
		parts := strings.Split(rest, "/")
		if len(parts) >= 2 {
			owner, repo = parts[0], parts[1]
			if len(parts) >= 4 && parts[2] == "tree" {
				branch = strings.Join(parts[3:], "/")
			}
		}
	} else if !strings.Contains(s, "://") && strings.Count(s, "/") == 1 {
		p := strings.Split(s, "/")
		owner, repo = p[0], p[1]
	}

	if owner != "" && repo != "" {
		repo = strings.TrimSuffix(repo, ".git")
		id = strings.ToLower(owner + "-" + repo)
		// 内置源固定用 fnos-apps 这个 id：改过一次地址也别让缓存和「内置」标记丢掉
		if strings.EqualFold(owner, "conversun") && strings.EqualFold(repo, "fnos-apps") {
			id = stDefaultSrcID
		}
		name = owner + "/" + repo
		branches := []string{branch}
		if branch == "" {
			branches = []string{"main", "master"}
		}
		for _, b := range branches {
			candidates = append(candidates,
				fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s/apps.json", owner, repo, b))
		}
		// jsDelivr 在国内通常比 raw 稳，作为兜底
		bb := branch
		if bb == "" {
			bb = "main"
		}
		candidates = append(candidates, fmt.Sprintf("https://cdn.jsdelivr.net/gh/%s/%s@%s/apps.json", owner, repo, bb))
		return
	}

	// 其它情况（自建静态服务）：当作目录，试 index.json / apps.json
	id = "src-" + stHash8(s)
	name = s
	candidates = []string{strings.TrimSuffix(s, "/") + "/apps.json", strings.TrimSuffix(s, "/") + "/index.json"}
	return
}

func stHash8(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:])[:8]
}

/* ---------------- HTTP ---------------- */

func stClient(timeout time.Duration) *http.Client {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   14 * time.Second,
		ResponseHeaderTimeout: 25 * time.Second,
	}
	if p := strings.TrimSpace(stLoad().ProxyURL); p != "" {
		if u, err := url.Parse(p); err == nil && u.Host != "" {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func stGetText(rawURL string, timeout time.Duration) ([]byte, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xpanel/"+version)
	req.Header.Set("Accept", "application/json,text/plain,*/*")
	res, err := stClient(timeout).Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errString("HTTP " + strconv.Itoa(res.StatusCode))
	}
	return io.ReadAll(io.LimitReader(res.Body, 32<<20))
}

/* ---------------- 抓索引 ---------------- */

func stFetchSource(src StSource) ([]StApp, error) {
	_, _, _, _, _, cands := stSourceMeta(src.URL)
	if len(cands) == 0 {
		return nil, errString("这个地址看不懂，填 github 仓库地址或 apps.json 地址")
	}
	var lastErr error
	for _, c := range cands {
		b, err := stGetText(c, 25*time.Second)
		if err != nil {
			lastErr = err
			continue
		}
		apps, err := stParseIndex(b)
		if err != nil {
			lastErr = err
			continue
		}
		for i := range apps {
			apps[i].Src = src.ID
			apps[i].SrcName = src.Name
		}
		return apps, nil
	}
	if lastErr == nil {
		lastErr = errString("拉不到索引")
	}
	return nil, lastErr
}

// stParseIndex 兼容 {apps:[...]}（fnOS Apps 约定）与裸数组两种格式
func stParseIndex(b []byte) ([]StApp, error) {
	var wrap struct {
		Apps []StApp `json:"apps"`
	}
	if err := json.Unmarshal(b, &wrap); err == nil && len(wrap.Apps) > 0 {
		return stCleanApps(wrap.Apps), nil
	}
	var arr []StApp
	if err := json.Unmarshal(b, &arr); err == nil && len(arr) > 0 {
		return stCleanApps(arr), nil
	}
	return nil, errString("索引格式不认识（不是 apps.json）")
}

func stCleanApps(in []StApp) []StApp {
	out := make([]StApp, 0, len(in))
	for _, a := range in {
		if a.Slug == "" {
			a.Slug = a.Appname
		}
		if a.Appname == "" {
			a.Appname = a.Slug
		}
		if a.DisplayName == "" {
			a.DisplayName = a.Appname
		}
		if a.AppType == "" {
			a.AppType = "native"
		}
		if a.Category == "" {
			a.Category = "other"
		}
		if a.Platforms == nil {
			a.Platforms = []string{}
		}
		out = append(out, a)
	}
	return out
}

/* ---------------- 缓存 ---------------- */

// stCacheLoadLocked 调用方需持有 stMu
func stCacheLoadLocked() *stCache {
	if stCacheV != nil {
		return stCacheV
	}
	c := &stCache{Sources: map[string]stCacheItem{}}
	if b, err := os.ReadFile(dataPath(stCacheFile)); err == nil {
		var got stCache
		if json.Unmarshal(b, &got) == nil && got.Sources != nil {
			c = &got
		}
	}
	stCacheV = c
	return stCacheV
}

// stCachePutLocked 调用方需持有 stMu
func stCachePutLocked(c *stCache) {
	stCacheV = c
	if b, err := json.Marshal(c); err == nil {
		_ = os.WriteFile(dataPath(stCacheFile), b, 0o600)
	}
}

/* ---------------- 目录（多源合并） ---------------- */

type stCatalogResp struct {
	Cached      bool       `json:"cached"`
	Catalog     any        `json:"catalog"`
	Sources     []StSource `json:"sources"`
	Error       string     `json:"error,omitempty"`
	Arch        string     `json:"arch"`
	GeneratedAt string     `json:"generated_at"`
}

// stCatalog 拉全部启用的源并合并。force=true 时无视 TTL 重新拉。
//
// 三件事必须守住：
//  1. 全程串行（stCatMu）：并发的清单/图标请求会同时进来，缓存 map 不能并发写；
//  2. 需要抓的源并发抓：一个慢源不该把整页拖到十几秒；
//  3. 拉失败的源也记时间（2 分钟内不重试），否则一个坏地址会让每次请求都撞它一遍。
func stCatalog(force bool) ([]StApp, []StSource, bool, string) {
	stCatMu.Lock()
	defer stCatMu.Unlock()

	stMu.Lock()
	cfg := stLoadLocked()
	cache := stCacheLoadLocked()
	stMu.Unlock()

	ttl := time.Duration(cfg.SyncMins) * time.Minute
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	now := time.Now()

	type result struct {
		apps []StApp
		err  error
	}
	need := map[string]bool{}
	results := map[string]result{}
	var resMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)

	fresh := func(item stCacheItem) bool {
		if item.FetchedAt == "" {
			return false
		}
		keep := ttl
		if item.Error != "" && len(item.Apps) == 0 {
			keep = 2 * time.Minute
		}
		t, err := time.Parse(time.RFC3339, item.FetchedAt)
		if err != nil {
			return false
		}
		return now.Sub(t) <= keep
	}

	for _, s := range cfg.Sources {
		if !s.Enabled {
			continue
		}
		if force || !fresh(cache.Sources[s.ID]) {
			if need[s.ID] {
				continue
			}
			need[s.ID] = true
			wg.Add(1)
			go func(src StSource) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				apps, err := stFetchSource(src)
				resMu.Lock()
				results[src.ID] = result{apps: apps, err: err}
				resMu.Unlock()
			}(s)
		}
	}
	wg.Wait()

	srcs := make([]StSource, 0, len(cfg.Sources))
	all := make([]StApp, 0, 256)
	anyErr := []string{}
	cachedAll := true
	merged := map[string]bool{}
	dirty := false

	for _, s := range cfg.Sources {
		item := cache.Sources[s.ID]
		if r, ok2 := results[s.ID]; ok2 {
			cachedAll = false
			if r.err != nil {
				s.OK = len(item.Apps) > 0
				s.Error = stShortErr(r.err)
				s.Count = len(item.Apps)
				s.FetchedAt = item.FetchedAt
				if len(item.Apps) == 0 {
					item = stCacheItem{FetchedAt: now.Format(time.RFC3339), Error: s.Error}
					cache.Sources[s.ID] = item
					s.FetchedAt = item.FetchedAt
				}
				if !s.OK {
					anyErr = append(anyErr, s.Name+"："+s.Error)
				}
			} else {
				item = stCacheItem{Apps: r.apps, FetchedAt: now.Format(time.RFC3339)}
				cache.Sources[s.ID] = item
				s.OK = true
				s.Count = len(r.apps)
				s.FetchedAt = item.FetchedAt
			}
			cache.UpdatedAt = now.Format(time.RFC3339)
			dirty = true
		} else {
			s.OK = item.Error == ""
			s.Count = len(item.Apps)
			s.FetchedAt = item.FetchedAt
			s.Error = item.Error
			if !s.Enabled && s.Count > 0 {
				s.OK = true
			}
			if s.Error != "" && len(item.Apps) == 0 {
				anyErr = append(anyErr, s.Name+"："+s.Error)
			}
		}
		srcs = append(srcs, s)
		if !s.Enabled {
			continue
		}
		// 合并：同一个 appname 只留第一个源（先配的优先）
		for _, a := range item.Apps {
			key := strings.ToLower(a.Appname)
			if key == "" {
				key = strings.ToLower(a.Slug)
			}
			if merged[key] {
				continue
			}
			merged[key] = true
			all = append(all, a)
		}
	}
	if dirty {
		stMu.Lock()
		stCachePutLocked(cache)
		stMu.Unlock()
	}
	sort.SliceStable(all, func(i, j int) bool {
		// 市场自己的条目（fnos-apps-store）永远第一，其余保持源里的顺序
		si := strings.EqualFold(all[i].Slug, "fnos-apps-store")
		sj := strings.EqualFold(all[j].Slug, "fnos-apps-store")
		return si != sj && si
	})
	return all, srcs, cachedAll, strings.Join(anyErr, "；")
}

func stShortErr(err error) string {
	s := strings.TrimSpace(err.Error())
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

/* ---------------- 已安装 ---------------- */

// stOfficialApps 哪些应用是飞牛官方应用中心装的
//
// 官方商店装的应用在 appcenter 库里有 source_id，本地 fpk 装的是空串。
// 应用中心对这些应用会回 10371（LocalAppNotAllowUpdate），不允许本地包覆盖，
// 所以列表上要先把它们标出来，别让用户点了「更新」才发现得去应用中心。
//
// 查询走 su postgres + psql（root 下 peer 认证只对 postgres 用户成立），结果缓存 60 秒。
var (
	stOffMu   sync.Mutex
	stOffData map[string]bool
	stOffAt   time.Time
)

func stOfficialApps() map[string]bool {
	stOffMu.Lock()
	defer stOffMu.Unlock()
	if stOffData != nil && time.Since(stOffAt) < 60*time.Second {
		return stOffData
	}
	out := map[string]bool{}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "su", "postgres", "-c",
		`psql -d appcenter -A -t -F '|' -c "select app_name, coalesce(source_id,'') from app"`)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	if b, err := cmd.Output(); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			parts := strings.Split(line, "|")
			if len(parts) < 2 {
				continue
			}
			if strings.TrimSpace(parts[1]) != "" {
				out[strings.ToLower(strings.TrimSpace(parts[0]))] = true
			}
		}
	}
	stOffData = out
	stOffAt = time.Now()
	return out
}

func stIsOfficial(appname string) bool {
	name := strings.ToLower(strings.TrimSpace(appname))
	if name == "" {
		return false
	}
	return stOfficialApps()[name]
}

func stInstalled() (map[string]string, []map[string]any) {
	versions := map[string]string{}
	list := []map[string]any{}
	seen := map[string]bool{}
	official := stOfficialApps()
	for _, a := range installedApps() {
		name := strings.ToLower(a.Name)
		versions[name] = a.Version
		status := "stopped"
		if a.Running {
			status = "running"
		}
		list = append(list, map[string]any{
			"appname": a.Name, "display_name": a.Title, "version": a.Version,
			"status": status, "service_port": atoiSafe(a.Port),
			"official": official[name],
		})
		seen[name] = true
	}
	_ = seen
	sort.Slice(list, func(i, j int) bool {
		return strings.ToLower(list[i]["display_name"].(string)) < strings.ToLower(list[j]["display_name"].(string))
	})
	return versions, list
}

/* ---------------- 架构与安装包 ---------------- */

// stArchTag 挑 release 资产后缀：这套仓库用 arm / x86 两个标记
func stArchTag() string {
	switch runtime.GOARCH {
	case "arm64", "arm":
		return "arm"
	default:
		return "x86"
	}
}

// stFpkURL 解析安装包地址：
//  1. 索引里直接给了 fpk_url 就用它
//  2. 用 GitHub API 查这个 release 的资产，按架构挑 .fpk（最准）
//  3. 兜底按命名规则拼：<prefix>_<fpk_version>_<arch>.fpk
func stFpkURL(a StApp) (string, error) {
	if s := strings.TrimSpace(a.FpkURL); s != "" {
		return s, nil
	}
	_, _, owner, repo, _, _ := stSourceMetaStrict(a.Src)
	tag := strings.TrimSpace(a.ReleaseTag)
	arch := stArchTag()
	prefix := a.FilePrefix
	if prefix == "" {
		prefix = a.Appname
	}
	fver := a.FpkVersion
	if fver == "" {
		fver = a.Version
	}

	if owner != "" && repo != "" && tag != "" {
		cands := []string{
			fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/tags/%s", owner, repo, url.PathEscape(tag)),
		}
		for _, u := range cands {
			if b, err := stGetText(u, 20*time.Second); err == nil {
				var rel struct {
					Assets []struct {
						Name string `json:"name"`
						Size int64  `json:"size"`
						URL  string `json:"browser_download_url"`
					} `json:"assets"`
				}
				if json.Unmarshal(b, &rel) == nil && len(rel.Assets) > 0 {
					var fallback string
					for _, as := range rel.Assets {
						n := strings.ToLower(as.Name)
						if !strings.HasSuffix(n, ".fpk") {
							continue
						}
						if strings.Contains(n, "_"+arch+".fpk") || strings.Contains(n, "-"+arch+".fpk") ||
							strings.Contains(n, arch+"64") && arch == "arm" {
							return as.URL, nil
						}
						if fallback == "" {
							fallback = as.URL
						}
					}
					if fallback != "" {
						return fallback, nil
					}
				}
			}
		}
		if owner != "" && repo != "" {
			return fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s_%s_%s.fpk",
				owner, repo, tag, prefix, fver, arch), nil
		}
	}
	return "", errString("这个应用没有可下载的安装包（索引里缺少 release 信息）")
}

// stSourceMetaStrict 从源 id 反查 owner/repo：源 id 是 owner-repo 小写拼的，
// 找不到就退回配置里的 URL 再解析一次。
func stSourceMetaStrict(srcID string) (id, name, owner, repo, branch string, cands []string) {
	for _, s := range stLoad().Sources {
		if s.ID == srcID {
			return stSourceMeta(s.URL)
		}
	}
	return
}

// stDownload 下载安装包，失败按镜像前缀回退。pct 回调进度（0~1）。
func stDownload(rawURL, dst string, pct func(float64)) (string, error) {
	mirrors := []string{""}
	for _, m := range strings.Split(stMirrors, "|") {
		if strings.TrimSpace(m) != "" {
			mirrors = append(mirrors, strings.TrimSpace(m))
		}
	}
	var lastErr error
	for _, m := range mirrors {
		u := m + rawURL
		n, err := stDownloadOne(u, dst, pct)
		if err == nil {
			if n < 1024 {
				lastErr = errString("下载到的文件太小，不像安装包")
				continue
			}
			return u, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errString("下载失败")
	}
	return "", lastErr
}

func stDownloadOne(rawURL, dst string, pct func(float64)) (int64, error) {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "xpanel/"+version)
	cli := stClient(0) // 大文件不要整体超时，靠下面的空闲读超时兜底
	res, err := cli.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return 0, errString("HTTP " + strconv.Itoa(res.StatusCode))
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	total := res.ContentLength
	var got int64
	buf := make([]byte, 128<<10)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				return got, werr
			}
			got += int64(n)
			if pct != nil && total > 0 {
				pct(float64(got) / float64(total))
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				break
			}
			return got, rerr
		}
	}
	return got, nil
}

/* ---------------- 任务进度 ---------------- */

type StJob struct {
	ID     string  `json:"id"`
	Slug   string  `json:"slug"`
	Name   string  `json:"name"`
	Action string  `json:"action"`
	Msg    string  `json:"msg"`
	Pct    float64 `json:"pct"`
	State  string  `json:"state"`
	Err    string  `json:"err,omitempty"`
	At     int64   `json:"at"`
}

var (
	stJobMu sync.Mutex
	stJobs  = map[string]*StJob{}
)

func stJobNew(slug, name, action string) *StJob {
	j := &StJob{
		ID:   stHash8(fmt.Sprintf("%s|%d|%d", slug, time.Now().UnixNano(), os.Getpid())),
		Slug: slug, Name: name, Action: action,
		Msg: "正在准备…", State: "running", At: time.Now().Unix(),
	}
	stJobMu.Lock()
	stJobs[j.ID] = j
	// 顺手清掉 2 小时前的
	for id, o := range stJobs {
		if time.Now().Unix()-o.At > 7200 {
			delete(stJobs, id)
		}
	}
	stJobMu.Unlock()
	return j
}

func stJobSet(j *StJob, pct float64, msg string) {
	stJobMu.Lock()
	j.Pct = pct
	if msg != "" {
		j.Msg = msg
	}
	j.At = time.Now().Unix()
	stJobMu.Unlock()
}

func stJobDone(j *StJob, msg string) {
	stJobMu.Lock()
	j.Pct = 100
	j.State = "done"
	if msg != "" {
		j.Msg = msg
	}
	stJobMu.Unlock()
}

func stJobFail(j *StJob, err error) {
	stJobMu.Lock()
	j.State = "failed"
	j.Err = stShortErr(err)
	j.Msg = "失败：" + j.Err
	stJobMu.Unlock()
}

func stJobGet(id string) *StJob {
	stJobMu.Lock()
	defer stJobMu.Unlock()
	if j, ok := stJobs[id]; ok {
		cp := *j
		return &cp
	}
	return nil
}

/* ---------------- 安装 / 卸载 ---------------- */

func stRunCLI(timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "appcenter-cli", args...).CombinedOutput()
	s := string(out)
	if err != nil {
		msg := strings.TrimSpace(s)
		if msg == "" {
			msg = err.Error()
		}
		return s, errString(stShortErr(errString(msg)))
	}
	// 这个 CLI 的退出码永远是 0，真失败时只在输出里写 [Error]，
	// 不认这一条会出现「界面说卸载完成、应用还在」的鬼话
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "[Error]") || strings.Contains(line, "Failed to ") {
			return s, errString(stCLIMsg(line))
		}
		// 已安装时 install-fpk 不打 [Error]，只丢一句
		// [Info]Application [x] is installed. 然后照常退出 0
		l := strings.TrimSpace(line)
		if strings.Contains(l, "Application [") && strings.HasSuffix(l, "is installed.") {
			return s, errString("应用中心说这个应用已经装过了（要升级请用「更新」）")
		}
	}
	return s, nil
}

// stCLIMsg 从 CLI 输出里挑一句人话：去掉 [Error] 前缀与多余空白
func stCLIMsg(line string) string {
	m := strings.TrimSpace(line)
	m = strings.ReplaceAll(m, "[Error]", "")
	m = strings.ReplaceAll(m, "[Info]", "")
	m = strings.TrimSpace(m)
	if m == "" {
		m = "应用中心拒绝了这次操作"
	}
	return m
}

func stInstall(app StApp, action string) *StJob {
	j := stJobNew(app.Slug, app.DisplayName, action)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				stJobFail(j, fmt.Errorf("%v", r))
			}
		}()
		verb := "安装"
		if action == "upgrade" {
			verb = "更新"
		}
		stJobSet(j, 2, "解析下载地址")
		u, err := stFpkURL(app)
		if err != nil {
			stJobFail(j, err)
			return
		}
		name := app.Appname
		if name == "" {
			name = app.Slug
		}
		ver := app.FpkVersion
		if ver == "" {
			ver = app.Version
		}
		pkg := filepath.Join(dataPath(stPkgDir), fmt.Sprintf("%s_%s.fpk", stSafeName(name), stSafeName(ver)))
		stJobSet(j, 5, "开始下载安装包")
		used, err := stDownload(u, pkg, func(p float64) {
			stJobSet(j, 5+p*70, fmt.Sprintf("下载安装包 %d%%", int(p*100)))
		})
		if err != nil {
			stJobFail(j, fmt.Errorf("下载安装包失败：%s", stShortErr(err)))
			return
		}
		_ = used
		fi, err := os.Stat(pkg)
		if err != nil || fi.Size() < 1024 {
			stJobFail(j, errString("安装包为空，下载可能被拦截"))
			return
		}
		stJobSet(j, 78, fmt.Sprintf("%s中（%s）", verb, fmtBytes(uint64(fi.Size()))))
		if action == "upgrade" {
			// 升级只能走应用中心守护进程：CLI 的 install-fpk 对已装应用只会
			// 回一句「is installed」然后退出 0，用它升级等于什么都没做
			if err := stDaemonUpgrade(j, name, pkg); err != nil {
				if stLoad().AutoDelete {
					_ = os.Remove(pkg)
				}
				stJobFail(j, fmt.Errorf("%s失败：%s", verb, stShortErr(err)))
				return
			}
			if stLoad().AutoDelete {
				_ = os.Remove(pkg)
			}
			stJobDone(j, fmt.Sprintf("已升到 v%s，数据保留", stNone(ver)))
			return
		}
		if _, err := stRunCLI(15*time.Minute, "install-fpk", pkg); err != nil {
			stJobFail(j, fmt.Errorf("%s失败：%s", verb, stShortErr(err)))
			return
		}
		stJobSet(j, 94, "正在校验安装结果")
		time.Sleep(1200 * time.Millisecond)
		if got := stInstalledVersion(name); got == "" {
			stJobFail(j, errString("应用中心没把这个应用装上，请到「应用中心」看一眼"))
			return
		}
		if out, err := stRunCLI(60*time.Second, "status", name); err != nil {
			// 有的包 appname 与目录名不同：卸载不了不算安装失败，只在消息里说明
			_ = out
			stJobSet(j, 97, "已安装，状态未知")
		}
		if stLoad().AutoDelete {
			_ = os.Remove(pkg)
		}
		stJobDone(j, verb+"完成")
	}()
	return j
}

func stUninstall(app StApp) *StJob {
	j := stJobNew(app.Slug, app.DisplayName, "uninstall")
	go func() {
		name := app.Appname
		if name == "" {
			name = app.Slug
		}
		stJobSet(j, 10, "正在停止应用")
		_, _ = stRunCLI(3*time.Minute, "stop", name)
		stJobSet(j, 35, "正在卸载")
		if _, err := stRunCLI(6*time.Minute, "uninstall", name); err != nil {
			// 带共享目录的应用（大部分 Docker 应用）应用中心不允许命令行卸载，
			// 它要在界面上问「共享目录要不要一起删」，这不是我们能替用户决定的
			msg := stShortErr(err)
			if strings.Contains(msg, "Web UI") {
				msg = "这个应用带共享目录，需要到飞牛应用中心里卸载（命令行不提供）"
			}
			stJobFail(j, fmt.Errorf("卸载失败：%s", msg))
			return
		}
		stJobSet(j, 85, "清理残留")
		time.Sleep(800 * time.Millisecond)
		// CLI 说成功不代表真没了：目录还在就按失败报，别让界面骗人
		if _, err := os.Stat(filepath.Join(plat.AppsDir, name)); err == nil {
			stJobFail(j, errString("应用中心没有真正卸载掉，请到飞牛应用中心手动卸载"))
			return
		}
		stJobDone(j, "卸载完成（应用数据保留）")
	}()
	return j
}

func stSafeName(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if out == "" {
		out = "pkg"
	}
	if len(out) > 80 {
		out = out[:80]
	}
	return out
}

/* ---------------- 接口 ---------------- */

func apiStList(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("refresh") == "1"
	apps, srcs, cached, errText := stCatalog(force)
	catalog := map[string]any{
		"schema_version": 1,
		"generated_at":   time.Now().Format(time.RFC3339),
		"source":         map[string]any{"name": "多软件源", "url": ""},
		"apps":           apps,
	}
	if len(srcs) == 1 {
		catalog["source"] = map[string]any{"name": srcs[0].Name, "url": srcs[0].URL}
	}
	ok(w, map[string]any{
		"cached": cached, "catalog": catalog, "sources": srcs,
		"error": errText, "arch": stArchTag(), "total": len(apps),
	})
}

func apiStInstalled(w http.ResponseWriter, r *http.Request) {
	versions, list := stInstalled()
	ok(w, map[string]any{"available": true, "installed": list, "versions": versions})
}

func apiStConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		cfg := stLoad()
		_, srcs, _, _ := stCatalog(false)
		// 把运行时状态并进返回，设置弹窗里能直接看到每个源拉没拉到
		out := *cfg
		out.Sources = make([]StSource, 0, len(srcs))
		for _, s := range srcs {
			out.Sources = append(out.Sources, s)
		}
		ok(w, out)
		return
	}
	var body StConfig
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, fmt.Errorf("参数不对：%s", err.Error()))
		return
	}
	cfg := stLoad()
	cfg.ProxyURL = strings.TrimSpace(body.ProxyURL)
	if body.SyncMins > 0 {
		cfg.SyncMins = body.SyncMins
	}
	if cfg.SyncMins > 1440 {
		cfg.SyncMins = 1440
	}
	cfg.AutoDelete = body.AutoDelete
	cfg.AutoUpdate = body.AutoUpdate

	// 软件源：按用户提交的顺序落库，没名字的用地址里的 owner/repo 补
	seen := map[string]bool{}
	var list []StSource
	for _, s := range body.Sources {
		u := strings.TrimSpace(s.URL)
		if u == "" {
			continue
		}
		id, name, _, _, _, _ := stSourceMeta(u)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if n := strings.TrimSpace(s.Name); n != "" {
			name = n
		}
		list = append(list, StSource{ID: id, Name: name, URL: u, Enabled: s.Enabled, Builtin: id == stDefaultSrcID})
	}
	if len(list) == 0 {
		list = stDefaultConfig().Sources
	}
	cfg.Sources = list
	if err := stSave(cfg); err != nil {
		fail(w, err)
		return
	}
	go func() { _, _, _, _ = stCatalog(true) }()
	ok(w, map[string]any{"saved": true})
}

func apiStInstall(w http.ResponseWriter, r *http.Request) {
	stOpHandler(w, r, "install")
}

func apiStUpgrade(w http.ResponseWriter, r *http.Request) {
	stOpHandler(w, r, "upgrade")
}

func apiStUninstall(w http.ResponseWriter, r *http.Request) {
	stOpHandler(w, r, "uninstall")
}

func stOpHandler(w http.ResponseWriter, r *http.Request, action string) {
	var body struct {
		Slug string `json:"slug"`
		Src  string `json:"src"`
		Dry  bool   `json:"dry"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		fail(w, fmt.Errorf("参数不对：%s", err.Error()))
		return
	}
	slug := strings.TrimSpace(body.Slug)
	if slug == "" {
		fail(w, errString("缺少应用标识"))
		return
	}
	apps, _, _, _ := stCatalog(false)
	var found *StApp
	for i := range apps {
		if apps[i].Slug == slug || apps[i].Appname == slug {
			if body.Src == "" || apps[i].Src == body.Src {
				found = &apps[i]
				break
			}
		}
	}
	if found == nil {
		fail(w, fmt.Errorf("应用清单里没有 %s", slug))
		return
	}
	if !stCLIAvailable() {
		fail(w, errString("当前环境没有 appcenter-cli，无法在线安装"))
		return
	}
	// 官方商店装的应用，应用中心会回 10371 拒绝本地包覆盖：提前拦下来，给出明确去处
	if action == "upgrade" && (stIsOfficial(found.Appname) || stIsOfficial(found.Slug)) {
		fail(w, errString("这是飞牛官方应用中心安装的应用，飞牛不允许用本地安装包覆盖升级；请打开「应用中心 → 已安装」找到它点更新"))
		return
	}
	var j *StJob
	switch action {
	case "uninstall":
		j = stUninstall(*found)
	default:
		j = stInstall(*found, action)
	}
	ok(w, map[string]any{"task_id": j.ID})
}

func stCLIAvailable() bool {
	for _, p := range []string{"/usr/local/bin/appcenter-cli", "/usr/bin/appcenter-cli"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return true
		}
	}
	_, err := exec.LookPath("appcenter-cli")
	return err == nil
}

func apiStTask(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	j := stJobGet(id)
	if j == nil {
		fail(w, errString("任务不存在或已过期"))
		return
	}
	ok(w, j)
}

// apiStIcon 代理应用图标：GitHub raw 在国内经常很慢，这里抓一次存盘，之后直接读本地
func apiStIcon(w http.ResponseWriter, r *http.Request) {
	srcID := r.URL.Query().Get("src")
	slug := r.URL.Query().Get("slug")
	if !safeToken(slug) {
		http.NotFound(w, r)
		return
	}
	apps, _, _, _ := stCatalog(false)
	iconURL := ""
	for _, a := range apps {
		if a.Slug == slug && (srcID == "" || a.Src == srcID) {
			iconURL = a.IconURL
			break
		}
	}
	if iconURL == "" {
		http.NotFound(w, r)
		return
	}
	dir := dataPath(stIconDir)
	_ = os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, stHash8(iconURL)+filepath.Ext(iconURL))
	if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
		stServeImage(w, file, b)
		return
	}
	req, _ := http.NewRequest("GET", iconURL, nil)
	req.Header.Set("User-Agent", "xpanel/"+version)
	res, err := stClient(20 * time.Second).Do(req)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		http.NotFound(w, r)
		return
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if err != nil || len(b) == 0 {
		http.NotFound(w, r)
		return
	}
	_ = os.WriteFile(file, b, 0o644)
	stServeImage(w, file, b)
}

func stServeImage(w http.ResponseWriter, file string, b []byte) {
	ext := strings.ToLower(filepath.Ext(file))
	ct := "image/png"
	switch ext {
	case ".jpg", ".jpeg":
		ct = "image/jpeg"
	case ".webp":
		ct = "image/webp"
	case ".gif":
		ct = "image/gif"
	case ".svg":
		ct = "image/svg+xml"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
}
