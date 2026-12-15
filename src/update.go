package main

// 检查更新：直接问 GitHub Releases（软件源收录不了第三方包，这条路才靠谱）。
//
// 两条通道，先 API 后 Atom：
//  1. api.github.com/.../releases/latest —— 信息最全，但未带 token 时按 IP 限流
//     每小时 60 次，超了就是 403。用户那台 x86 机、或代理后面的共享出口，
//     很容易撞上，表现为「连不上 GitHub（GitHub 返回 403）」。
//  2. github.com/.../releases.atom —— 普通的 Atom feed，不是 API，不吃限流额度，
//     只要网页能打开就能拿到最新 tag。信息少一点（没有 draft/prerelease 标记），
//     对本项目够用：我们只发正式版。

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 默认更新源是官方仓库：这是 XPanel 自己发的包，用户点「检查更新」就该能用，
// 不该要求他先设一个环境变量。fork 或私有部署用 XPANEL_UPDATE_REPO=owner/repo
// 覆盖；明确不想联网的（比如完全内网）设 XPANEL_UPDATE_REPO=off 关掉。
//
// 只有用户点按钮时才会发请求，没有任何后台轮询——所以默认开着不违反
// 「面板本身不产生任何对外请求」那条。
const defaultUpdateRepo = "HWYWL/XPanel"

var (
	updateRepoAPI  string
	updateRepoAtom string
	updateRepoPage string
	updateRepoSlug string // owner/repo，前端拼 Releases 链接用
	updateRepoOff  bool   // 被 XPANEL_UPDATE_REPO=off 显式关掉
)

func initUpdateRepo() {
	repo := strings.TrimSpace(os.Getenv("XPANEL_UPDATE_REPO"))
	switch strings.ToLower(repo) {
	case "off", "none", "-", "0", "false":
		updateRepoOff = true
		return
	}
	if repo == "" {
		repo = defaultUpdateRepo
	}
	updateRepoSlug = repo
	updateRepoAPI = "https://api.github.com/repos/" + repo + "/releases/latest"
	updateRepoAtom = "https://github.com/" + repo + "/releases.atom"
	updateRepoPage = "https://github.com/" + repo + "/releases"
}

var (
	reAtomLink = regexp.MustCompile(`<link rel="alternate" type="text/html" href="([^"]+)"/>`)
	reAtomTime = regexp.MustCompile(`<updated>([^<]+)</updated>`)
	reTagSlug  = regexp.MustCompile(`/tag/([^/"?#]+)`)
)

type updateInfo struct {
	OK        bool   `json:"ok"`
	Current   string `json:"current"`
	Repo      string `json:"repo,omitempty"` // 前端用它拼「去 Releases」的链接，fork 才不会指回官方
	Latest    string `json:"latest"`
	Tag       string `json:"tag"`
	URL       string `json:"url"`
	Published string `json:"published"`
	Source    string `json:"source,omitempty"` // api / atom，排查时能看出走的哪条
	Newer     bool   `json:"newer"`
	Error     string `json:"error,omitempty"`
}

var (
	updMu   sync.Mutex
	updVal  updateInfo
	updAt   time.Time
	updBusy bool
)

func verCmp(a, b string) int {
	re := regexp.MustCompile(`\d+`)
	pa := re.FindAllString(strings.TrimPrefix(a, "v"), -1)
	pb := re.FindAllString(strings.TrimPrefix(b, "v"), -1)
	n := len(pa)
	if len(pb) > n {
		n = len(pb)
	}
	for i := 0; i < n; i++ {
		x, y := 0, 0
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			if x > y {
				return 1
			}
			return -1
		}
	}
	return 0
}

// updateClient 走设置页里那个代理：文案写明「面板联网（AI / 检查更新）走这个代理」，
// 用裸 client 只会认环境变量，用户配了代理也白配。每条通道各取一个 client，
// 免得互相改 Timeout。
func updateClient() *http.Client {
	cli := httpClientFor(true)
	// 8s 对首次经代理连 GitHub 偏紧（DNS + TLS 握手，国内出口偶尔要 5s 以上），
	// 但也不能太长：按钮转圈等 20 秒比失败还难受。
	cli.Timeout = 12 * time.Second
	return cli
}

func updateGet(url, accept string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("User-Agent", "xpanel/"+version)
	resp, err := updateClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode == 403 || resp.StatusCode == 429 {
		return nil, errors.New("接口限流（" + strconv.Itoa(resp.StatusCode) + "）")
	}
	if resp.StatusCode != 200 {
		return nil, errors.New("返回 " + strconv.Itoa(resp.StatusCode))
	}
	return body, nil
}

// fill 把拿到的 tag / 链接 / 时间写进去，各通道共用
func (info *updateInfo) fill(tag, url, published string) {
	info.OK = true
	info.Tag = tag
	info.Latest = strings.TrimPrefix(tag, "v")
	info.URL = url
	if published != "" {
		if t, err := time.Parse(time.RFC3339, published); err == nil {
			info.Published = t.Format("2006-01-02")
		}
	}
	info.Newer = verCmp(info.Latest, version) > 0
}

func (info *updateInfo) fromAPI() error {
	body, err := updateGet(updateRepoAPI, "application/vnd.github+json")
	if err != nil {
		return err
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
	}
	if err := json.Unmarshal(body, &rel); err != nil {
		return errors.New("响应不是 JSON")
	}
	if rel.TagName == "" {
		return errors.New("响应里没有版本号")
	}
	url := rel.HTMLURL
	if url == "" {
		url = updateRepoPage + "/tag/" + rel.TagName
	}
	info.Source = "api"
	info.fill(rel.TagName, url, rel.PublishedAt)
	return nil
}

func (info *updateInfo) fromAtom() error {
	body, err := updateGet(updateRepoAtom, "application/atom+xml")
	if err != nil {
		return err
	}
	txt := string(body)
	// 只看第一条 entry：feed 头部的 <updated> 是整份 feed 的时间，别拿错
	if i := strings.Index(txt, "<entry>"); i >= 0 {
		txt = txt[i:]
	}
	m := reAtomLink.FindStringSubmatch(txt)
	if len(m) < 2 {
		return errors.New("feed 里没有版本条目")
	}
	url := m[1]
	tm := reTagSlug.FindStringSubmatch(url)
	if len(tm) < 2 {
		return errors.New("条目链接里没有 tag")
	}
	pub := ""
	if t := reAtomTime.FindStringSubmatch(txt); len(t) >= 2 {
		pub = t[1]
	}
	info.Source = "atom"
	info.fill(tm[1], url, pub)
	return nil
}

// fetchLatestRelease 两条通道并发问，谁先成功用谁。
//
// 以前是先 API 再 Atom 串着等：API 被限流、被墙或者 TLS 握手超时时，用户要瞪着
// 按钮转 12 秒才轮到备用通道，而 Atom 往往一两秒就能回来。
func fetchLatestRelease() updateInfo {
	base := updateInfo{Current: version, Repo: updateRepoSlug}
	apiCh := make(chan updateInfo, 1)
	atomCh := make(chan updateInfo, 1)
	go func() {
		info := base
		if err := info.fromAPI(); err != nil {
			info.Error = err.Error()
		}
		apiCh <- info
	}()
	go func() {
		info := base
		if err := info.fromAtom(); err != nil {
			info.Error = err.Error()
		}
		atomCh <- info
	}()

	var apiInfo, atomInfo updateInfo
	for gotAPI, gotAtom := false, false; !(gotAPI && gotAtom); {
		select {
		case r := <-apiCh:
			apiInfo, gotAPI = r, true
			if r.OK {
				return r
			}
			apiCh = nil
		case r := <-atomCh:
			atomInfo, gotAtom = r, true
			if r.OK {
				return r
			}
			atomCh = nil
		}
	}
	// 两条通道都失败了：把两边的错误都带上（API 多半是被限流）
	info := base
	info.Error = "GitHub " + apiInfo.Error + "；备用通道也失败：" + atomInfo.Error
	return info
}

// apiUpdateCheck 带 10 分钟缓存：无论走哪条通道，用户连点几次「检查更新」
// 都不该打十几次网络请求。
func apiUpdateCheck(w http.ResponseWriter, r *http.Request) {
	// 成功的结果缓存 10 分钟；失败只缓存 30 秒——网络抖一下就让人等十分钟不能重试，
	// 比不缓存还糟。
	updMu.Lock()
	if !updAt.IsZero() {
		ttl := 10 * time.Minute
		if !updVal.OK {
			ttl = 30 * time.Second
		}
		if time.Since(updAt) < ttl {
			v := updVal
			updMu.Unlock()
			ok(w, v)
			return
		}
	}
	updMu.Unlock()

	if updateRepoAPI == "" {
		msg := "在线检查更新已关闭（XPANEL_UPDATE_REPO=off）"
		if !updateRepoOff {
			msg = "没有可用的更新源"
		}
		ok(w, updateInfo{OK: false, Current: version, Error: msg})
		return
	}
	info := fetchLatestRelease()
	updMu.Lock()
	updVal, updAt = info, time.Now()
	updMu.Unlock()
	ok(w, info)
}
