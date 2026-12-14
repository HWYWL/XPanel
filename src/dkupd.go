package main

// Docker 镜像更新检查：只比 manifest digest，不下载层。
//
// 顺序是刻意的：
//  1. 先看本地 RepoDigests。没有 RepoDigest 说明镜像是本地 build 出来的（或者远端仓库已经没了），
//     这种情况标「本地」，不算失败 —— 以前把这种一律算「连不上」，于是「0 个能连上仓库」。
//  2. 有 digest 的走 registry v2：按实测延迟逐个试启用的加速源（daemon.json 里的 mirrors 也算），
//     最后才回原仓库。加速源只代理 Docker Hub，ghcr / quay 这类直接问原仓库。
//  3. 拿到 Docker-Content-Digest 与本地比对；多架构索引则找本机平台那一条再比。
//
// 结果按「最新 / 有更新 / 本地 / 连不上 / 需登录」分类，附上用的哪个源、花了多少毫秒。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	updLatest = "latest"
	updUpdate = "update"
	updLocal  = "local"
	updFail   = "unreachable"
	updAuth   = "auth"
)

// 一次要四种清单都接受，否则 registry 可能回一个 schema1 的旧格式
const dkManifestAccept = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

type dkUpdItem struct {
	Ref    string `json:"ref"`
	Status string `json:"status"` // latest / update / local / unreachable / auth
	Local  string `json:"local,omitempty"`
	Remote string `json:"remote,omitempty"`
	Source string `json:"source,omitempty"` // 这次问的是哪个源
	MS     int64  `json:"ms,omitempty"`
	Note   string `json:"note,omitempty"` // 悬停显示的完整原因
}

type dkRegSrc struct {
	Base string
	Name string
	Orig bool // 原仓库（不是加速源）
}

/* ---------------- 镜像名 / 本地 digest ---------------- */

// dkSplitRepo 把镜像名拆成 registry 与仓库路径；不带 registry 的按 Docker Hub 算
func dkSplitRepo(name string) (host, path string) {
	name = strings.TrimPrefix(name, "docker.io/")
	name = strings.TrimPrefix(name, "index.docker.io/")
	name = strings.TrimPrefix(name, "registry-1.docker.io/")
	if i := strings.IndexByte(name, '/'); i > 0 {
		first := name[:i]
		if strings.ContainsAny(first, ".:") || first == "localhost" {
			return first, name[i+1:]
		}
	}
	if !strings.Contains(name, "/") {
		name = "library/" + name
	}
	return "registry-1.docker.io", name
}

func dkDigestOnly(s string) string {
	if i := strings.LastIndexByte(s, '@'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func dkShortDigest(s string) string {
	if len(s) > 19 {
		return s[:19] + "…"
	}
	return s
}

// dkLocalInfo 取本地的 RepoDigests 与平台：一条 docker 命令，不联网
func dkLocalInfo(ref string) (digests []string, osName, arch string) {
	out, err := dkExec("image", "inspect", "--format",
		"{{json .RepoDigests}}|{{.Os}}|{{.Architecture}}", ref)
	if err != nil || out == "" {
		return nil, "", ""
	}
	f := strings.SplitN(out, "|", 3)
	_ = json.Unmarshal([]byte(f[0]), &digests)
	if len(f) > 1 {
		osName = strings.TrimSpace(f[1])
	}
	if len(f) > 2 {
		arch = strings.TrimSpace(f[2])
	}
	return digests, osName, arch
}

// dkPickDigest 从 RepoDigests 里挑出与镜像名对应的那条（一个镜像可能被打了多个仓库名）。
// 先找完全一致的，再退而求其次找后缀匹配的（带镜像站前缀的那种）。
func dkPickDigest(digests []string, repo string) (name, digest string) {
	if len(digests) == 0 {
		return "", ""
	}
	nameOf := func(d string) string {
		if i := strings.LastIndexByte(d, '@'); i >= 0 {
			return d[:i]
		}
		return d
	}
	for _, d := range digests {
		if nameOf(d) == repo {
			return nameOf(d), dkDigestOnly(d)
		}
	}
	for _, d := range digests {
		n := nameOf(d)
		if strings.HasSuffix(n, "/"+repo) || strings.HasSuffix(repo, "/"+n) {
			return n, dkDigestOnly(d)
		}
	}
	return nameOf(digests[0]), dkDigestOnly(digests[0])
}

/* ---------------- 源的选择 ---------------- */

// dkUpdSources 排好序的候选源：实测延迟快的加速源在前，原仓库最后。
// 只有 Docker Hub 的镜像才用加速源 —— 其它 registry 的路径前缀对不上，问了也白问。
func dkUpdSources(host string) []dkRegSrc {
	if host != "registry-1.docker.io" && host != "docker.io" && host != "index.docker.io" {
		return []dkRegSrc{{Base: "https://" + host, Name: host, Orig: true}}
	}
	set := getDkSet()

	type cand struct {
		url, name string
		ms        int
		tested    bool
	}
	var list []cand
	seen := map[string]bool{}

	testOf := func(u string) (int, bool) {
		for _, m := range set.Mirrors {
			if strings.EqualFold(strings.TrimSuffix(m.URL, "/"), strings.TrimSuffix(u, "/")) {
				if t, ok := set.Tests[m.ID]; ok && t.Err == "" && t.MS > 0 {
					return t.MS, true
				}
				return 0, false
			}
		}
		return 0, false
	}

	for _, m := range set.Mirrors {
		if !m.On {
			continue
		}
		u := strings.TrimSuffix(strings.TrimSpace(m.URL), "/")
		if u == "" || seen[strings.ToLower(u)] {
			continue
		}
		seen[strings.ToLower(u)] = true
		ms, ok := testOf(u)
		list = append(list, cand{url: u, name: m.Name, ms: ms, tested: ok})
	}
	// daemon.json 里的 mirrors 也参与：命令行 docker pull 走的就是它们
	for _, u := range dkDaemonMirrors() {
		u = strings.TrimSuffix(strings.TrimSpace(u), "/")
		if u == "" || seen[strings.ToLower(u)] {
			continue
		}
		seen[strings.ToLower(u)] = true
		ms, ok := testOf(u)
		list = append(list, cand{url: u, name: dkMirrorName(u) + "（daemon.json）", ms: ms, tested: ok})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].tested != list[j].tested {
			return list[i].tested // 测过的排前面
		}
		if list[i].tested {
			return list[i].ms < list[j].ms
		}
		return false
	})

	out := make([]dkRegSrc, 0, len(list)+1)
	for _, c := range list {
		base := c.url
		if !strings.Contains(base, "://") {
			base = "https://" + base
		}
		out = append(out, dkRegSrc{Base: base, Name: c.name})
	}
	out = append(out, dkRegSrc{Base: "https://registry-1.docker.io", Name: "原仓库", Orig: true})
	return out
}

/* ---------------- registry v2 ---------------- */

type dkRegClient struct {
	c      *http.Client
	mu     sync.Mutex
	tokens map[string]string
}

var dkReg = &dkRegClient{
	c:      &http.Client{Timeout: 8 * time.Second},
	tokens: map[string]string{},
}

// 常见的 Docker Hub 加速站：镜像名里带了它们的，其实还是 Docker Hub 的镜像
var dkKnownMirrorHosts = []string{
	"docker.1ms.run", "docker.m.daocloud.io", "dockerproxy.net", "dockerproxy.cool",
	"docker.1panel.live", "hub.rat.dev", "docker.1panelproxy.com", "dockerpull.com",
	"dockerhub.icu", "hub.fast360.xyz", "docker.anyhub.us.kg",
}

// dkIsMirrorHost 这个 registry 域名是不是加速站（加速站的镜像名只是前缀不同，仓库路径一样）
func dkIsMirrorHost(host string) bool {
	host = strings.ToLower(host)
	for _, h := range dkKnownMirrorHosts {
		if host == h {
			return true
		}
	}
	for _, m := range getDkSet().Mirrors {
		if strings.EqualFold(dkMirrorName(m.URL), host) {
			return true
		}
	}
	for _, u := range dkDaemonMirrors() {
		if strings.EqualFold(dkMirrorName(u), host) {
			return true
		}
	}
	return false
}

type dkManResp struct {
	code      int
	digest    string
	media     string
	body      []byte
	challenge string
	err       error
}

func (r *dkRegClient) get(rawURL, token string) dkManResp {
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return dkManResp{err: err}
	}
	req.Header.Set("Accept", dkManifestAccept)
	req.Header.Set("User-Agent", "xpanel")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := r.c.Do(req)
	if err != nil {
		return dkManResp{err: err}
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	dig := resp.Header.Get("Docker-Content-Digest")
	if dig == "" && resp.StatusCode == 200 && len(b) > 0 {
		sum := sha256.Sum256(b)
		dig = "sha256:" + hex.EncodeToString(sum[:])
	}
	return dkManResp{
		code:      resp.StatusCode,
		digest:    dig,
		media:     resp.Header.Get("Content-Type"),
		body:      b,
		challenge: resp.Header.Get("WWW-Authenticate"),
	}
}

func dkParseChallenge(h string) (realm, service, scope string) {
	h = strings.TrimSpace(h)
	if i := strings.IndexByte(h, ' '); i > 0 && strings.EqualFold(h[:i], "Bearer") {
		h = h[i+1:]
	}
	for _, part := range strings.Split(h, ",") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		v := strings.Trim(kv[1], `"`)
		switch strings.ToLower(kv[0]) {
		case "realm":
			realm = v
		case "service":
			service = v
		case "scope":
			scope = v
		}
	}
	return
}

// token 走一次匿名 token 流程：Docker Hub 连公开镜像也要 token，没有它永远 401
func (r *dkRegClient) token(challenge string) string {
	realm, service, scope := dkParseChallenge(challenge)
	if realm == "" {
		return ""
	}
	q := url.Values{}
	if service != "" {
		q.Set("service", service)
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	resp, err := r.c.Get(realm + "?" + q.Encode())
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var v struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v) != nil {
		return ""
	}
	if v.Token != "" {
		return v.Token
	}
	return v.AccessToken
}

func (r *dkRegClient) cachedToken(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tokens[key]
}

func (r *dkRegClient) storeToken(key, tok string) {
	r.mu.Lock()
	r.tokens[key] = tok
	r.mu.Unlock()
}

func (r *dkRegClient) manifest(base, repo, ref string) dkManResp {
	raw := strings.TrimSuffix(base, "/") + "/v2/" + repo + "/manifests/" + ref
	key := base + "|" + repo
	res := r.get(raw, r.cachedToken(key))
	if res.err == nil && res.code == 401 {
		if tok := r.token(res.challenge); tok != "" {
			r.storeToken(key, tok)
			res = r.get(raw, tok)
		}
	}
	return res
}

// dkIndexChild 多架构索引里本机平台那一条的 digest；单架构清单返回空。
// 不看 Content-Type：有些镜像站把它写成 application/json，body 里照样是索引。
func dkIndexChild(body []byte, media, osName, arch string) string {
	var idx struct {
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				Architecture string `json:"architecture"`
				OS           string `json:"os"`
			} `json:"platform"`
		} `json:"manifests"`
	}
	if json.Unmarshal(body, &idx) != nil {
		return ""
	}
	for _, m := range idx.Manifests {
		if m.Platform.OS == osName && m.Platform.Architecture == arch {
			return m.Digest
		}
	}
	return ""
}

/* ---------------- 单台检查 ---------------- */

// dkSrcHealth 一轮检查里各源的健康度：某个源已经连续失败，就不必让后面每张镜像都等它超时
type dkSrcHealth struct {
	mu   sync.Mutex
	fail map[string]int
}

func newDkSrcHealth() *dkSrcHealth { return &dkSrcHealth{fail: map[string]int{}} }

func (h *dkSrcHealth) bad(base string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.fail[base] >= 2
}

func (h *dkSrcHealth) mark(base string, bad bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if bad {
		h.fail[base]++
	} else {
		delete(h.fail, base)
	}
}

func dkCheckImage(im DkImg, health *dkSrcHealth) dkUpdItem {
	ref := im.Repo + ":" + im.Tag
	item := dkUpdItem{Ref: ref}

	digests, osName, arch := dkLocalInfo(ref)
	if len(digests) == 0 {
		item.Status = updLocal
		item.Note = "镜像没有 RepoDigest：本地构建的，或远端仓库已经没有了，不参与更新比较"
		return item
	}
	name, local := dkPickDigest(digests, im.Repo)
	item.Local = local
	if local == "" {
		item.Status = updLocal
		item.Note = "本地只有镜像 ID、没有 manifest digest，无法与远端比较"
		return item
	}
	host, repo := dkSplitRepo(name)
	// 用加速站前缀拉下来的镜像（docker.m.daocloud.io/foo/bar）本质还是 Docker Hub 的，
	// 归回去才能跟普通名字共用一套源，也不会被加速站当成「需登录」的私有仓库
	if dkIsMirrorHost(host) {
		host = "registry-1.docker.io"
		if !strings.Contains(repo, "/") {
			repo = "library/" + repo
		}
	}

	deadline := time.Now().Add(20 * time.Second)
	lastErr := ""
	for _, s := range dkUpdSources(host) {
		if health.bad(s.Base) {
			continue
		}
		if time.Now().After(deadline) {
			lastErr = "多个源都没在 20 秒内答上来"
			break
		}
		t0 := time.Now()
		res := dkReg.manifest(s.Base, repo, im.Tag)
		ms := time.Since(t0).Milliseconds()

		if res.err != nil {
			health.mark(s.Base, true)
			lastErr = s.Name + "：" + res.err.Error()
			continue
		}
		switch res.code {
		case http.StatusUnauthorized, http.StatusForbidden:
			if s.Orig {
				item.Status, item.Source, item.MS = updAuth, s.Name, ms
				item.Note = s.Name + " 要求登录（私有仓库或限流），没法比较 digest"
				return item
			}
			health.mark(s.Base, true)
			lastErr = fmt.Sprintf("%s：HTTP %d（需要登录）", s.Name, res.code)
			continue
		case http.StatusNotFound:
			// 404 是「这个 tag 没有」，不是源坏了，别记账
			lastErr = s.Name + "：这个 tag 不存在（404）"
			continue
		case http.StatusOK:
			health.mark(s.Base, false)
			// 继续往下比
		default:
			health.mark(s.Base, true)
			lastErr = fmt.Sprintf("%s：HTTP %d", s.Name, res.code)
			continue
		}

		item.Source, item.MS, item.Remote = s.Name, ms, res.digest
		if res.digest == local {
			item.Status = updLatest
			item.Note = "远端 manifest digest 与本地一致"
			return item
		}
		if child := dkIndexChild(res.body, res.media, osName, arch); child != "" && child == local {
			item.Status = updLatest
			item.Note = "多架构索引里本机平台那一条与本地一致"
			return item
		}
		item.Status = updUpdate
		item.Note = "远端 digest 与本地不同：" + dkShortDigest(local) + " → " + dkShortDigest(res.digest)
		return item
	}

	item.Status = updFail
	item.Note = lastErr
	if item.Note == "" {
		item.Note = "所有源都没连上"
	}
	return item
}

/* ---------------- 汇总 ---------------- */

func dkUpdRank(s string) int {
	switch s {
	case updUpdate:
		return 0
	case updAuth:
		return 1
	case updFail:
		return 2
	case updLatest:
		return 3
	default:
		return 4
	}
}

// dkUpdatesCheckAll 并行查一遍所有镜像，结果进缓存并返回给接口
func dkUpdatesCheckAll() map[string]any {
	imgs := dkImages()
	items := make([]dkUpdItem, 0, len(imgs))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	health := newDkSrcHealth()

	for _, im := range imgs {
		if im.Dangling || im.Repo == "<none>" || im.Tag == "<none>" {
			continue
		}
		wg.Add(1)
		go func(im DkImg) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			it := dkCheckImage(im, health)
			mu.Lock()
			items = append(items, it)
			mu.Unlock()
		}(im)
	}
	wg.Wait()

	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := dkUpdRank(items[i].Status), dkUpdRank(items[j].Status)
		if ri != rj {
			return ri < rj
		}
		return items[i].Ref < items[j].Ref
	})

	cnt := map[string]int{updLatest: 0, updUpdate: 0, updLocal: 0, updFail: 0, updAuth: 0}
	for _, it := range items {
		cnt[it.Status]++
	}

	dkUpdMu.Lock()
	dkUpdVal = map[string]any{
		"count":       cnt[updUpdate],
		"checked_at":  time.Now().Format("15:04"),
		"checked_ts":  time.Now().Unix(),
		"auto":        getDkSet().AutoUpdate,
		"auto_count":  len(getDkSet().AutoCtrs),
		"detail":      items,
		"latest":      cnt[updLatest],
		"update":      cnt[updUpdate],
		"local":       cnt[updLocal],
		"unreachable": cnt[updFail],
		"auth":        cnt[updAuth],
		"reachable":   cnt[updLatest] + cnt[updUpdate] + cnt[updAuth],
	}
	dkUpdMu.Unlock()

	return map[string]any{
		"checked":     len(items),
		"latest":      cnt[updLatest],
		"update":      cnt[updUpdate],
		"local":       cnt[updLocal],
		"unreachable": cnt[updFail],
		"auth":        cnt[updAuth],
		"reachable":   cnt[updLatest] + cnt[updUpdate] + cnt[updAuth],
		"detail":      items,
	}
}

/* ---------------- 后台跑一轮（镜像页一打开就自动查） ---------------- */

var dkUpdBusy bool

// dkUpdRunning 有没有一轮检查正在跑
func dkUpdRunning() bool {
	dkUpdMu.Lock()
	defer dkUpdMu.Unlock()
	return dkUpdBusy
}

// dkUpdStartAsync 后台跑一轮；已经有一轮在跑就返回 false，不排队也不重复联网
func dkUpdStartAsync() bool {
	dkUpdMu.Lock()
	if dkUpdBusy {
		dkUpdMu.Unlock()
		return false
	}
	dkUpdBusy = true
	dkUpdMu.Unlock()
	go func() {
		defer func() {
			dkUpdMu.Lock()
			dkUpdBusy = false
			dkUpdMu.Unlock()
		}()
		dkUpdatesCheckAll()
	}()
	return true
}

// dkUpdRunSync 同步跑一轮（用户点按钮）；已经有一轮在跑就把 nil 交回去，别让两个请求打同一批仓库
func dkUpdRunSync() map[string]any {
	dkUpdMu.Lock()
	if dkUpdBusy {
		dkUpdMu.Unlock()
		return nil
	}
	dkUpdBusy = true
	dkUpdMu.Unlock()
	defer func() {
		dkUpdMu.Lock()
		dkUpdBusy = false
		dkUpdMu.Unlock()
	}()
	return dkUpdatesCheckAll()
}
