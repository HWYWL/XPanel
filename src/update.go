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

// 更新源是可配置的：XPanel 是通用项目，不该把版本检查写死到某个仓库。
// XPANEL_UPDATE_REPO=owner/repo 才启用；没配就明确告诉用户「未配置」，而不是报网络错误。
var (
	updateRepoAPI  string
	updateRepoAtom string
	updateRepoPage string
)

func initUpdateRepo() {
	repo := strings.TrimSpace(os.Getenv("XPANEL_UPDATE_REPO"))
	if repo == "" {
		return
	}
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
	cli.Timeout = 8 * time.Second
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

func fetchLatestRelease() updateInfo {
	info := updateInfo{Current: version}
	e1 := info.fromAPI()
	if e1 == nil {
		return info
	}
	// API 多半是被限流了，换 Atom：不是 API，不吃 60 次/小时的额度
	info = updateInfo{Current: version}
	e2 := info.fromAtom()
	if e2 == nil {
		return info
	}
	info.Error = "GitHub " + e1.Error() + "；备用通道也失败：" + e2.Error()
	return info
}

// apiUpdateCheck 带 10 分钟缓存：无论走哪条通道，用户连点几次「检查更新」
// 都不该打十几次网络请求。
func apiUpdateCheck(w http.ResponseWriter, r *http.Request) {
	updMu.Lock()
	if !updAt.IsZero() && time.Since(updAt) < 10*time.Minute {
		v := updVal
		updMu.Unlock()
		ok(w, v)
		return
	}
	updMu.Unlock()

	if updateRepoAPI == "" {
		ok(w, updateInfo{OK: false, Current: version,
			Error: "未配置更新源。自建部署不需要在线检查更新；想启用就设 XPANEL_UPDATE_REPO=owner/repo 后重启"})
		return
	}
	info := fetchLatestRelease()
	updMu.Lock()
	updVal, updAt = info, time.Now()
	updMu.Unlock()
	ok(w, info)
}
