package main

/* 快捷桌面：飞牛桌面图标的集中管理页（复刻牛管家同名页）
   桌面图标不在「我们的」清单里，而在飞牛自己的库里（trim_sac）：
     · entry               —— 每个图标一条入口，协议 / 端口 / 路径存在 entry.url 这个 JSON 里
     · user_desktop_entry  —— 「谁的桌面上有它」，飞牛桌面只认这张表
   app 以 root 运行，pg_hba 的 peer 映射把 root 认成 trim_sac_admin，psql 直连即可，
   不引 postgres 驱动（和本应用其它页一样：能 shell 就不加依赖）。 */

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	qdApp        = "com.yi.xiaofeiniu"
	// 只有本页建的两类条目算「桌面图标」；本应用在应用中心那条入口（.Application）不算
	qdSvcRe = "^com\\.yi\\.xiaofeiniu\\.(custom|docker)\\."
	qdSvcPrefix  = qdApp + "."
	qdGateway    = "/app/com-yi-xiaofeiniu"
	qdIconStatic = "/app-center-static/serviceicon/" + qdApp + "/ui/images/"
	qdIconAPI    = "/api/docker/desktop/icon"
)

/* ---------------- 数据库 ---------------- */

var qdHomeWarn = regexp.MustCompile(`(?m)^.*(Could not chdir|password for|sudo).*$`)

// qdPSQL 跑一条 psql 语句，返回标准输出（-tA：不要表头、不要对齐）
func qdPSQL(db, sql string) (string, error) { return qdPSQLUser("trim_sac_admin", db, sql) }

// qdPSQLUser 指定数据库角色执行（pg_hba：trim_sac 只认 trim_sac_admin，别的库要 postgres）
func qdPSQLUser(user, db, sql string) (string, error) {
	ctx, cancel := contextWithTimeout(25 * time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "psql", "-U", user, "-d", db,
		"-v", "ON_ERROR_STOP=1", "-A", "-t", "-q", "-c", sql)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := qdHomeWarn.ReplaceAllString(errb.String(), "")
		msg = strings.TrimSpace(msg)
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return strings.TrimSpace(out.String()), nil
}

func qdQ(sql string) (string, error) { return qdPSQL("trim_sac", sql) }

// qdStr 把字符串包成 SQL 字面量（单引号翻倍，杜绝注入）
func qdStr(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// qdInts 把 uid 列表拼成 array[...] 字面量
func qdInts(v []int) string {
	parts := make([]string, 0, len(v))
	for _, n := range v {
		parts = append(parts, strconv.Itoa(n))
	}
	if len(parts) == 0 {
		parts = append(parts, "0")
	}
	return "array[" + strings.Join(parts, ",") + "]"
}

var qdUserCache struct {
	mu   sync.Mutex
	at   time.Time
	uids []int
}

// qdUserIDs 这台 NAS 上的用户（桌面图标的可见范围按它算）
func qdUserIDs() []int {
	c := &qdUserCache
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uids != nil && time.Since(c.at) < time.Minute {
		return c.uids
	}
	// trim 库（用户表）用 postgres 身份读：root 在 pg_ident 里映射到 postgres，
	// trim_sac_admin 只被允许连 trim_sac。
	out, err := qdPSQLUser("postgres", "trim", "select coalesce(json_agg(uid order by uid), '[]')::text from users")
	if err != nil {
		return []int{1000}
	}
	var uids []int
	if json.Unmarshal([]byte(out), &uids) != nil || len(uids) == 0 {
		uids = []int{1000}
	}
	c.uids, c.at = uids, time.Now()
	return uids
}

// qdAppID 本应用在应用中心里的 id（entry.app_id 要它，装不上时退回 89）
func qdAppID() int {
	out, err := qdQ("select coalesce(max(app_id), 0) from entry where app_name = " + qdStr(qdApp))
	if err == nil {
		if n, e := strconv.Atoi(strings.TrimSpace(out)); e == nil && n > 0 {
			return n
		}
	}
	return 89
}

/* ---------------- 条目解析 ---------------- */

var qdPortTail = regexp.MustCompile(`-p(\d+)$`)

// qdContainerOf 从 service 里取出容器名（自定义条目返回空）
func qdContainerOf(svc string) string {
	s := strings.TrimPrefix(svc, qdSvcPrefix)
	if !strings.HasPrefix(s, "docker.") {
		return ""
	}
	s = strings.TrimPrefix(s, "docker.")
	return qdPortTail.ReplaceAllString(s, "")
}

// qdTitleOf 解析 entry.title：既是 JSON 字符串，也可能是 {zh-CN: …} 这种多语言表
func qdTitleOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		var t string
		if json.Unmarshal([]byte(s), &t) == nil {
			return t
		}
		var m map[string]string
		if json.Unmarshal([]byte(s), &m) == nil {
			for _, k := range []string{"zh-CN", "zh", "zh-TW", "en-US", "en", "ja-JP"} {
				if m[k] != "" {
					return m[k]
				}
			}
			for _, v := range m {
				return v
			}
		}
		if strings.TrimSpace(s) != "" && !strings.HasPrefix(strings.TrimSpace(s), "{") {
			return s
		}
	}
	return ""
}

type qdEntryURL struct {
	Protocol string          `json:"protocol"`
	Host     string          `json:"host"`
	Port     json.RawMessage `json:"port"`
	Path     string          `json:"path"`
	RPath    string          `json:"rpath"`
	App      string          `json:"app"`
}

// qdURLOf 解析 entry.url（库里存的是 JSON 文本，所以先当字符串再解一层）
func qdURLOf(raw json.RawMessage) qdEntryURL {
	var u qdEntryURL
	var s string
	if json.Unmarshal(raw, &s) == nil {
		_ = json.Unmarshal([]byte(s), &u)
	} else {
		_ = json.Unmarshal(raw, &u)
	}
	return u
}

// qdPortOf entry.url 里的端口可能是 "8096" 也可能是 8096
func qdPortOf(u qdEntryURL) int {
	if len(u.Port) == 0 {
		return 0
	}
	var s string
	if json.Unmarshal(u.Port, &s) == nil {
		n, _ := strconv.Atoi(strings.TrimSpace(s))
		return n
	}
	var n int
	if json.Unmarshal(u.Port, &n) == nil {
		return n
	}
	return 0
}

type qdRow struct {
	ID      int64           `json:"id"`
	Svc     string          `json:"svc"`
	Title   json.RawMessage `json:"title"`
	Icon    string          `json:"icon"`
	OType   string          `json:"otype"`
	URL     json.RawMessage `json:"url"`
	Disp    *bool           `json:"disp"`
	Created string          `json:"created"`
	UIDs    []int           `json:"uids"`
}

type QdItem struct {
	Service     string `json:"service"`
	Kind        string `json:"kind"`
	Container   string `json:"container"`
	ContainerID string `json:"containerId"`
	Image       string `json:"image"`
	Title       string `json:"title"`
	Protocol    string `json:"protocol"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	PrivatePort int    `json:"privatePort"`
	Path        string `json:"path"`
	OpenType    string `json:"openType"`
	IconFile    string `json:"iconFile"`
	IconURL     string `json:"iconUrl"`
	IconCustom  bool   `json:"iconCustom"`
	UIDs        []int  `json:"uids"`
	AllUsers    bool   `json:"allUsers"`
	OnDesktop   *bool  `json:"onDesktop"`
	CreatedAt   string `json:"createdAt"`
	Orphan      bool   `json:"orphan"`
	Disabled    bool   `json:"disabled"`
}

func qdBool(p *bool) bool { return p != nil && *p }

// qdRows 读本应用写进 entry 的全部图标条目
func qdRows() ([]qdRow, error) {
	sql := `select coalesce(json_agg(t order by t.id), '[]')::text from (
	  select e.id as id, e.service_name as svc, e.title as title, e.icon as icon,
	         e.open_type as otype, e.url as url, e.is_display as disp,
	         to_char(e.created_at, 'YYYY-MM-DD HH24:MI') as created,
	         coalesce((select json_agg(d.uid order by d.uid) from user_desktop_entry d
	                    where d.service_name = e.service_name and d.is_deleted = false), '[]'::json) as uids
	  from entry e where e.service_name ~ ` + qdStr(qdSvcRe) + `
	) t`
	out, err := qdQ(sql)
	if err != nil {
		return nil, err
	}
	var rows []qdRow
	if out == "" {
		return nil, nil
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// qdItemOf 把一条库记录拼成前端要的形状：容器是否还在、这条在不在当前用户桌面上
func qdItemOf(r qdRow, ct map[string]DkCtr, uid int, users int) QdItem {
	u := qdURLOf(r.URL)
	ctr := qdContainerOf(r.Svc)
	it := QdItem{
		Service:   r.Svc,
		Kind:      "container",
		Container: ctr,
		Title:     qdTitleOf(r.Title),
		Protocol:  u.Protocol,
		Host:      u.Host,
		Port:      qdPortOf(u),
		Path:      u.Path,
		OpenType:  r.OType,
		CreatedAt: r.Created,
		UIDs:      r.UIDs,
		Disabled:  !qdBool(r.Disp),
	}
	if it.Protocol != "https" {
		it.Protocol = "http"
	}
	if it.OpenType != "iframe" {
		it.OpenType = "url"
	}
	if u.RPath != "" {
		it.Path = u.RPath
	}
	if it.Path == "" {
		it.Path = "/"
	}
	if ctr == "" {
		it.Kind = "custom"
	} else if c, ok := ct[ctr]; ok {
		it.ContainerID, it.Image = c.ID, c.Image
	} else {
		it.Orphan = true
	}
	it.IconFile = filepath.Base(r.Icon)
	if p := qdIconFileFor(r.Icon); p != "" {
		it.IconURL = qdIconURL(it.Service, p)
		it.IconCustom = qdIsCustomIcon(it.Service)
	}
	if len(r.UIDs) >= users && users > 0 {
		it.AllUsers = true
	}
	for _, x := range r.UIDs {
		if x == uid {
			on := true
			it.OnDesktop = &on
		}
	}
	if it.OnDesktop == nil {
		off := false
		it.OnDesktop = &off
	}
	return it
}

// qdStrays 桌面上有、entry 里没有的残留（早期版本写过、清单丢了）
func qdStrays() []map[string]any {
	sql := `select coalesce(json_agg(t), '[]')::text from (
	  select d.service_name as service, min(d.uid) as uid from user_desktop_entry d
	  where d.app_name = ` + qdStr(qdApp) + ` and d.service_name ~ ` + qdStr(qdSvcRe) + ` and d.is_deleted = false
	    and not exists (select 1 from entry e where e.service_name = d.service_name)
	  group by d.service_name) t`
	out, err := qdQ(sql)
	if err != nil || out == "" {
		return nil
	}
	var rows []struct {
		Service string `json:"service"`
		UID     int    `json:"uid"`
	}
	if json.Unmarshal([]byte(out), &rows) != nil {
		return nil
	}
	res := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		res = append(res, map[string]any{
			"service": r.Service,
			"title":   r.Service,
			"url":     "",
			"uid":     r.UID,
		})
	}
	return res
}

// apiQdDesk 一个入口四种方法：读清单 / 新增 / 编辑 / 移除（与前端一一对应）
func apiQdDesk(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "GET":
		apiQdList(w, r)
	case "POST":
		apiQdCreate(w, r)
	case "PUT":
		apiQdUpdate(w, r)
	case "DELETE":
		apiQdDelete(w, r)
	default:
		writeJSON(w, 405, map[string]any{"ok": false, "error": "不支持的方法"})
	}
}

func apiQdList(w http.ResponseWriter, r *http.Request) {
	rows, err := qdRows()
	if err != nil {
		fail(w, fmt.Errorf("读飞牛桌面清单失败：%s", err.Error()))
		return
	}
	ct := map[string]DkCtr{}
	for _, c := range dkContainers() {
		ct[c.Name] = c
	}
	uids := qdUserIDs()
	uid := uids[0]
	items := make([]QdItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, qdItemOf(row, ct, uid, len(uids)))
	}
	ok(w, map[string]any{
		"uid":    strconv.Itoa(uid),
		"items":  items,
		"strays": qdStrays(),
		"users":  uids,
		"ip":     localIP(),
	})
}

/* ---------------- 图标文件 ---------------- */

var qdIconDirOnce struct {
	mu sync.Mutex
	v  string
}

// qdIconDir 飞牛桌面读图标的静态目录（<应用目录>/ui/images），装机目录不可写时退回数据目录
func qdIconDir() string {
	c := &qdIconDirOnce
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.v != "" {
		return c.v
	}
	var cands []string
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(filepath.Dir(exe)), "ui", "images"))
	}
	cands = append(cands, "/vol1/@appcenter/"+qdApp+"/ui/images")
	for _, d := range cands {
		if st, err := os.Stat(filepath.Dir(d)); err == nil && st.IsDir() {
			c.v = d
			return d
		}
	}
	c.v = dataPath("icons")
	_ = os.MkdirAll(c.v, 0o755)
	return c.v
}

// qdSlug service → 文件名片段（只留 a-z0-9-，中文标题退化成 icon）
func qdSlug(s string) string {
	var b strings.Builder
	prev := false
	for _, r := range strings.ToLower(s) {
		okc := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if okc {
			b.WriteRune(r)
			prev = false
			continue
		}
		if !prev {
			b.WriteByte('-')
			prev = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		out = "icon"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

func qdIconName(service string) string {
	return "qd-" + qdSlug(strings.TrimPrefix(service, qdSvcPrefix))
}

// qdIconFileFor entry.icon（/app-center-static/.../qd-x_{0}.png）→ 本地 64px 文件
func qdIconFileFor(icon string) string {
	base := filepath.Base(strings.TrimSpace(icon))
	// 只认本页写出来的图（qd-*.png）：别把应用自己的图标当成桌面图标的图
	if base == "" || base == "." || !strings.HasPrefix(base, "qd-") || !strings.HasSuffix(base, ".png") {
		return ""
	}
	p := filepath.Join(qdIconDir(), strings.ReplaceAll(base, "{0}", "64"))
	if st, err := os.Stat(p); err == nil && st.Size() > 0 {
		return p
	}
	return ""
}

func qdIconURL(service, path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return qdIconAPI + "?service=" + url.QueryEscape(service) + "&v=" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

// 记录哪些是用户自己挑的图（卡片上的「自定义图标」标签用）
type qdIconStore struct {
	Custom map[string]bool `json:"custom"`
}

var qdIconMu sync.Mutex

func qdIconStoreLoad() qdIconStore {
	s := qdIconStore{Custom: map[string]bool{}}
	b, err := os.ReadFile(dataPath("quickdesk-icons.json"))
	if err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if s.Custom == nil {
		s.Custom = map[string]bool{}
	}
	return s
}

func qdIconStoreSave(s qdIconStore) {
	b, _ := json.MarshalIndent(s, "", " ")
	_ = os.WriteFile(dataPath("quickdesk-icons.json"), b, 0o644)
}

func qdIsCustomIcon(service string) bool {
	qdIconMu.Lock()
	defer qdIconMu.Unlock()
	return qdIconStoreLoad().Custom[service]
}

func qdMarkIcon(service string, custom bool) {
	qdIconMu.Lock()
	defer qdIconMu.Unlock()
	s := qdIconStoreLoad()
	if custom {
		s.Custom[service] = true
	} else {
		delete(s.Custom, service)
	}
	qdIconStoreSave(s)
}

/* ---------------- 图片缩放 / 编码 ---------------- */

// qdSquare 等比缩放后贴到正方形透明画布中央（图标不能变形，也不能缩成一小点）
func qdSquare(src image.Image, size int) *image.NRGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewNRGBA(image.Rect(0, 0, size, size))
	}
	scale := math.Min(float64(size)/float64(sw), float64(size)/float64(sh))
	dw, dh := int(math.Round(float64(sw)*scale)), int(math.Round(float64(sh)*scale))
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	ox, oy := (size-dw)/2, (size-dh)/2
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	// 面积平均采样：缩小时不闪烁，放大时也不至于糊成一团
	for y := 0; y < dh; y++ {
		sy0 := b.Min.Y + y*sh/dh
		sy1 := b.Min.Y + (y+1)*sh/dh
		if sy1 <= sy0 {
			sy1 = sy0 + 1
		}
		for x := 0; x < dw; x++ {
			sx0 := b.Min.X + x*sw/dw
			sx1 := b.Min.X + (x+1)*sw/dw
			if sx1 <= sx0 {
				sx1 = sx0 + 1
			}
			var r, g, bl, a, n uint32
			for yy := sy0; yy < sy1; yy++ {
				for xx := sx0; xx < sx1; xx++ {
					cr, cg, cb, ca := src.At(xx, yy).RGBA()
					r += cr
					g += cg
					bl += cb
					a += ca
					n++
				}
			}
			if n == 0 {
				continue
			}
			dst.SetNRGBA(ox+x, oy+y, color.NRGBA{
				R: uint8(r / n >> 8), G: uint8(g / n >> 8), B: uint8(bl / n >> 8), A: uint8(a / n >> 8),
			})
		}
	}
	return dst
}

// qdTile 没抓到图时先铺一块品牌色方块，桌面上的图标至少不是白板
func qdTile(size int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dst.SetNRGBA(x, y, color.NRGBA{R: 0x16, G: 0x5d, B: 0xff, A: 0xff})
		}
	}
	return dst
}

// qdWriteIcon 落盘 64 / 256 两个尺寸，返回 entry.icon 里要写的静态地址。
// 同时往数据目录留一份备份：重装应用会把 ui/images 清掉，靠备份还能还原回来。
func qdWriteIcon(service string, img image.Image) (string, error) {
	dir := qdIconDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := qdIconName(service)
	for _, sz := range []int{64, 256} {
		buf := &bytes.Buffer{}
		src := img
		if src == nil {
			src = qdTile(sz)
		}
		if err := png.Encode(buf, qdSquare(src, sz)); err != nil {
			return "", err
		}
		file := fmt.Sprintf("%s_%d.png", name, sz)
		_ = os.WriteFile(filepath.Join(dir, file), buf.Bytes(), 0o644)
		_ = os.WriteFile(filepath.Join(qdIconBackupDir(), file), buf.Bytes(), 0o644)
	}
	return qdIconStatic + name + "_{0}.png", nil
}

// qdIconBackupDir 图标备份目录（跟数据目录走，重装不丢）
func qdIconBackupDir() string {
	d := dataPath("icons")
	_ = os.MkdirAll(d, 0o755)
	return d
}

// qdRestoreIcons 启动时把备份图镜像回 ui/images（重装 / 清缓存之后桌面图标不会变白板）
func qdRestoreIcons() {
	rows, err := qdRows()
	if err != nil {
		return
	}
	dir := qdIconDir()
	for _, r := range rows {
		base := filepath.Base(r.Icon)
		if !strings.HasPrefix(base, "qd-") {
			continue
		}
		for _, sz := range []string{"64", "256"} {
			dst := filepath.Join(dir, strings.ReplaceAll(base, "{0}", sz))
			if st, err := os.Stat(dst); err == nil && st.Size() > 0 {
				continue
			}
			src := filepath.Join(qdIconBackupDir(), strings.ReplaceAll(base, "{0}", sz))
			if b, err := os.ReadFile(src); err == nil && len(b) > 0 {
				_ = os.WriteFile(dst, b, 0o644)
			}
		}
	}
}

// qdDecode 认得 png / jpeg / gif，以及 ico 里嵌的 png（favicon 最常见的那两种）
func qdDecode(b []byte) (image.Image, error) {
	if len(b) > 8 && b[0] == 0x00 && b[1] == 0x00 && b[2] == 0x01 && b[3] == 0x00 {
		if img, ok := qdDecodeICO(b); ok {
			return img, nil
		}
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	return img, err
}

// qdDecodeICO 只取 ICO 里最大的那张；内嵌 PNG 直接解，BMP 条目按 32 位 BGRA 还原
func qdDecodeICO(b []byte) (image.Image, bool) {
	if len(b) < 22 {
		return nil, false
	}
	n := int(b[4]) | int(b[5])<<8
	best, bestPx := -1, 0
	var data []byte
	var w, h int
	for i := 0; i < n; i++ {
		off := 6 + i*16
		if off+16 > len(b) {
			break
		}
		iw, ih := int(b[off]), int(b[off+1])
		if iw == 0 {
			iw = 256
		}
		if ih == 0 {
			ih = 256
		}
		size := int(b[off+8]) | int(b[off+9])<<8 | int(b[off+10])<<16 | int(b[off+11])<<24
		pos := int(b[off+12]) | int(b[off+13])<<8 | int(b[off+14])<<16 | int(b[off+15])<<24
		if size <= 0 || pos <= 0 || pos+size > len(b) {
			continue
		}
		if iw*ih > bestPx {
			bestPx, best, data, w, h = iw*ih, i, b[pos:pos+size], iw, ih
		}
	}
	if best < 0 {
		return nil, false
	}
	// 内嵌 PNG（Vista 之后的 favicon 基本都是）
	if len(data) > 8 && data[0] == 0x89 && data[1] == 'P' {
		if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
			return img, true
		}
		return nil, false
	}
	// 传统 DIB：BITMAPINFOHEADER + 自下而上的 BGRA
	if len(data) < 40 {
		return nil, false
	}
	hdr := int(data[0]) | int(data[1])<<8 | int(data[2])<<16 | int(data[3])<<24
	bpp := int(data[14]) | int(data[15])<<8
	if hdr < 40 || bpp != 32 {
		return nil, false
	}
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	px := 40
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			if px+3 >= len(data) {
				return img, true
			}
			img.SetNRGBA(x, y, color.NRGBA{R: data[px+2], G: data[px+1], B: data[px], A: data[px+3]})
			px += 4
		}
	}
	return img, true
}

/* ---------------- 抓 favicon ---------------- */

var qdHTTP = &http.Client{
	Timeout: 8 * time.Second,
	Transport: &http.Transport{
		// 内网服务多半是自签证书：抓图标时不能因为证书链断了就失败
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
	},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 5 {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

// qdFetchFavicon 先按页面里的 <link rel=icon> 抓，再退回 /favicon.ico
func qdFetchFavicon(target string) image.Image {
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return nil
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		u.Scheme = "http"
	}
	var cands []string
	if body, err := qdHTTPGet(u.String()); err == nil {
		for _, m := range qdLinkIcon.FindAllStringSubmatch(string(body), -1) {
			if h := qdAttrHref(m[1]); h != "" {
				if hu, err := u.Parse(h); err == nil {
					cands = append(cands, hu.String())
				}
			}
		}
	}
	cands = append(cands, u.Scheme+"://"+u.Host+"/favicon.ico")
	for _, c := range cands {
		b, err := qdHTTPGet(c)
		if err != nil || len(b) < 40 {
			continue
		}
		if img, err := qdDecode(b); err == nil {
			return img
		}
	}
	return nil
}

func qdHTTPGet(u string) ([]byte, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) Xiaofeiniu/1.0")
	resp, err := qdHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

var (
	qdLinkIcon = regexp.MustCompile(`(?is)<link[^>]+rel\s*=\s*["']?[^"'>]*icon[^"'>]*["']?[^>]*>`)
	qdHrefAttr = regexp.MustCompile(`(?is)href\s*=\s*["']([^"']+)["']`)
)

func qdAttrHref(tag string) string {
	if m := qdHrefAttr.FindStringSubmatch(tag); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

/* ---------------- 写入 ---------------- */

// qdURLJSON 组装 entry.url：url 打开只存地址；窗口内打开多存一个 app（飞牛按它把页面装进窗口）
func qdURLJSON(service, protocol, host string, port int, path, openType string) string {
	if protocol != "https" {
		protocol = "http"
	}
	m := map[string]string{"protocol": protocol, "port": strconv.Itoa(port), "path": path}
	if host != "" {
		m["host"] = host
	}
	if openType == "iframe" {
		m["rpath"] = path
		m["app"] = qdGateway + "/?open=" + url.QueryEscape(service)
		m["path"] = m["app"]
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// qdSaveEntry 新建一条 entry（同一事务里带上当前用户的桌面项）
func qdSaveEntry(service, title, icon, openType, urlJSON string, uids []int) error {
	gw := ""
	if openType == "iframe" {
		gw = qdGateway
	}
	tj, _ := json.Marshal(title)
	sql := fmt.Sprintf(`insert into entry
	  (source, app_name, service_name, app_id, app_type, title, icon, open_type, gateway_prefix, url,
	   is_display, micro_app, native_app, state, status, feature, file, app_source, created_at, updated_at)
	  values ('trim.app-center', %s, %s, %d, 'installed', %s, %s, %s, %s, %s,
	          true, false, false, 'running', null, '{}', '[]', 'thirdparty', now(), now());`,
		qdStr(qdApp), qdStr(service), qdAppID(), qdStr(string(tj)), qdStr(icon), qdStr(openType), qdStr(gw), qdStr(urlJSON))
	sql += qdDeskInsertSQL(service, uids)
	_, err := qdQ(sql)
	return err
}

// qdDeskInsertSQL 往「谁的桌面上有它」里补行（已有的跳过，sort 接着往后排）
func qdDeskInsertSQL(service string, uids []int) string {
	return fmt.Sprintf(`insert into user_desktop_entry
	  (uid, parent_id, item_type, app_name, service_name, entry_id, name, folder_path, sort, is_deleted, created_at, updated_at)
	  select u, 0, 'entry', %s, %s, null, '', '',
	         coalesce((select max(sort) from user_desktop_entry where uid = u), 0) + 10, false, now(), now()
	  from unnest(%s) as u
	  where not exists (select 1 from user_desktop_entry d where d.uid = u and d.service_name = %s);`,
		qdStr(qdApp), qdStr(service), qdInts(uids), qdStr(service))
}

// qdUniqueService 生成不撞车的 service（自定义图标同名不同端口时加 -2、-3）
func qdUniqueService(base string, taken map[string]bool) string {
	if !taken[base] {
		return base
	}
	for i := 2; i < 200; i++ {
		s := base + "-" + strconv.Itoa(i)
		if !taken[s] {
			return s
		}
	}
	return base + "-" + strconv.FormatInt(time.Now().Unix()%100000, 10)
}

func qdTakenServices() map[string]bool {
	out := map[string]bool{}
	rows, err := qdRows()
	if err != nil {
		return out
	}
	for _, r := range rows {
		out[r.Svc] = true
	}
	return out
}

type qdSaveReq struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Title    string `json:"title"`
	Protocol string `json:"protocol"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Path     string `json:"path"`
	OpenType string `json:"openType"`
	AllUsers bool   `json:"allUsers"`
	Ports    []struct {
		Port     int    `json:"port"`
		Protocol string `json:"protocol"`
		Path     string `json:"path"`
		Title    string `json:"title"`
	} `json:"ports"`
}

func apiQdCreate(w http.ResponseWriter, r *http.Request) {
	var req qdSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, fmt.Errorf("参数不对：%s", err.Error()))
		return
	}
	uids := qdUserIDs()
	if !req.AllUsers {
		uids = uids[:1]
	}
	taken := qdTakenServices()
	// 同一个地址不重复建：飞牛桌面上出现两个一模一样的图标只会让人莫名其妙
	existingAddr := map[string]string{}
	if rows, err := qdRows(); err == nil {
		for _, r := range rows {
			u := qdURLOf(r.URL)
			key := qdAddrKey(u.Protocol, u.Host, qdPortOf(u), u.RPath)
			if u.RPath == "" {
				key = qdAddrKey(u.Protocol, u.Host, qdPortOf(u), u.Path)
			}
			existingAddr[key] = qdTitleOf(r.Title)
		}
	}

	type one struct {
		Port     int    `json:"port"`
		Service  string `json:"service"`
		Title    string `json:"title"`
	}
	created := []one{}
	failed := []map[string]any{}

	add := func(container, title, protocol, host string, port int, path, openType string) {
		if port < 1 || port > 65535 {
			failed = append(failed, map[string]any{"port": port, "reason": "端口不在 1~65535 之间"})
			return
		}
		if path == "" {
			path = "/"
		}
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		var svc string
		if container != "" {
			svc = qdSvcPrefix + "docker." + qdSlug(container) + "-p" + strconv.Itoa(port)
			if taken[svc] {
				failed = append(failed, map[string]any{"port": port, "reason": "这个容器的这个端口已经有桌面图标了"})
				return
			}
		} else {
			// 纯中文标题的 slug 会退化成 icon：这种用端口当标识，免得一堆 custom.icon-2/3
			slug := qdSlug(title)
			if slug == "icon" {
				slug = "p" + strconv.Itoa(port)
			}
			svc = qdUniqueService(qdSvcPrefix+"custom."+slug, taken)
		}
		if strings.TrimSpace(title) == "" {
			title = container
		}
		if strings.TrimSpace(title) == "" {
			title = "桌面图标"
		}
		if container == "" {
			key := qdAddrKey(protocol, host, port, path)
			if t, dup := existingAddr[key]; dup {
				failed = append(failed, map[string]any{"port": port, "reason": "这个地址已经有桌面图标了：" + t})
				return
			}
		}
		// 默认先指向标准静态地址：抓到 favicon 就顺手把图写进去（抓不到就不写文件，
		// 卡片按首字母方块显示，和参考应用一致，不留一块空白图）
		icon := qdIconStatic + qdIconName(svc) + "_{0}.png"
		if img := qdFetchFavicon(qdBuildURL(protocol, host, port, path)); img != nil {
			if p, err := qdWriteIcon(svc, img); err == nil {
				icon = p
			}
		}
		if err := qdSaveEntry(svc, title, icon, openType, qdURLJSON(svc, protocol, host, port, path, openType), uids); err != nil {
			failed = append(failed, map[string]any{"port": port, "reason": qdFirstLine(err.Error())})
			return
		}
		taken[svc] = true
		qdStorePut(qdSaved{
			Service: svc, Title: title, Protocol: protocol, Host: host, Port: port,
			Path: path, OpenType: openType, AllUsers: req.AllUsers,
		})
		created = append(created, one{Port: port, Service: svc, Title: title})
	}

	if req.Name != "" && len(req.Ports) > 0 {
		for _, p := range req.Ports {
			ot := req.OpenType
			if ot != "iframe" {
				ot = "url"
			}
			add(req.Name, p.Title, p.Protocol, req.Host, p.Port, p.Path, ot)
		}
	} else {
		ot := req.OpenType
		if ot != "iframe" {
			ot = "url"
		}
		add("", req.Title, req.Protocol, req.Host, req.Port, req.Path, ot)
	}
	if len(created) == 0 && len(failed) == 0 {
		fail(w, fmt.Errorf("没填地址，没法添加"))
		return
	}
	ok(w, map[string]any{"created": created, "failed": failed})
}

// qdAddrKey 地址去重用的键（本机地址把主机归一成空，换 IP 访问时不会重复加）
func qdAddrKey(protocol, host string, port int, path string) string {
	if protocol != "https" {
		protocol = "http"
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || h == "localhost" || h == "127.0.0.1" || h == strings.ToLower(localIP()) {
		h = ""
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return protocol + "|" + h + "|" + strconv.Itoa(port) + "|" + path
}

// qdBuildURL 拼完整地址（写 entry.url 之外还要拿去抓 favicon）
func qdBuildURL(protocol, host string, port int, path string) string {
	if protocol != "https" {
		protocol = "http"
	}
	if host == "" {
		host = localIP()
	}
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return protocol + "://" + host + ":" + strconv.Itoa(port) + path
}

func apiQdUpdate(w http.ResponseWriter, r *http.Request) {
	var req qdSaveReq
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, fmt.Errorf("参数不对：%s", err.Error()))
		return
	}
	svc := strings.TrimSpace(r.URL.Query().Get("service"))
	if svc == "" {
		fail(w, fmt.Errorf("缺少 service"))
		return
	}
	if !strings.HasPrefix(svc, qdSvcPrefix) {
		fail(w, fmt.Errorf("这条图标不属于本应用，不能改"))
		return
	}
	if req.Port < 1 || req.Port > 65535 {
		fail(w, fmt.Errorf("端口不在 1~65535 之间"))
		return
	}
	path := req.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	ot := req.OpenType
	if ot != "iframe" {
		ot = "url"
	}
	gw := ""
	if ot == "iframe" {
		gw = qdGateway
	}
	tj, _ := json.Marshal(req.Title)
	sql := fmt.Sprintf(`update entry set title = %s, url = %s, open_type = %s, gateway_prefix = %s,
	  updated_at = now() where service_name = %s;`,
		qdStr(string(tj)), qdStr(qdURLJSON(svc, req.Protocol, req.Host, req.Port, path, ot)), qdStr(ot), qdStr(gw), qdStr(svc))
	// 可见范围：勾上「所有用户」就补齐，取消就把别人的桌面项收掉，只留自己
	uids := qdUserIDs()
	if req.AllUsers {
		sql += qdDeskInsertSQL(svc, uids)
	} else {
		sql += fmt.Sprintf(`delete from user_desktop_entry where service_name = %s and uid <> %d;`,
			qdStr(svc), uids[0])
		sql += qdDeskInsertSQL(svc, uids[:1])
	}
	if _, err := qdQ(sql); err != nil {
		fail(w, fmt.Errorf("保存失败：%s", qdFirstLine(err.Error())))
		return
	}
	qdStorePatch(svc, func(v *qdSaved) {
		v.Title, v.Protocol, v.Host, v.Port, v.Path = req.Title, req.Protocol, req.Host, req.Port, path
		v.OpenType, v.AllUsers = ot, req.AllUsers
	})
	ok(w, map[string]any{"service": svc, "iconUrl": qdItemIconURL(svc)})
}

// qdItemIconURL 当前条目的图标地址（没有图给空串，卡片退首字母）
func qdItemIconURL(service string) string {
	rows, err := qdRows()
	if err != nil {
		return ""
	}
	for _, r := range rows {
		if r.Svc == service {
			if p := qdIconFileFor(r.Icon); p != "" {
				return qdIconURL(service, p)
			}
		}
	}
	return ""
}

func apiQdDelete(w http.ResponseWriter, r *http.Request) {
	svc := strings.TrimSpace(r.URL.Query().Get("service"))
	if svc == "" {
		fail(w, fmt.Errorf("缺少 service"))
		return
	}
	if !strings.HasPrefix(svc, qdSvcPrefix) {
		fail(w, fmt.Errorf("只能移除本应用创建的桌面图标"))
		return
	}
	sql := fmt.Sprintf(`delete from user_desktop_entry where service_name = %s;
	  delete from entry where service_name = %s;`, qdStr(svc), qdStr(svc))
	if _, err := qdQ(sql); err != nil {
		fail(w, fmt.Errorf("移除失败：%s", qdFirstLine(err.Error())))
		return
	}
	// 图标文件一起清掉，免得 ui/images 里堆一堆没人用的图
	name := qdIconName(svc)
	for _, sz := range []int{64, 256} {
		_ = os.Remove(filepath.Join(qdIconDir(), fmt.Sprintf("%s_%d.png", name, sz)))
	}
	qdMarkIcon(svc, false)
	qdStoreDel(svc)
	ok(w, map[string]any{"service": svc})
}

func apiQdToggle(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
		On      bool   `json:"on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, err)
		return
	}
	svc := strings.TrimSpace(req.Service)
	if !strings.HasPrefix(svc, qdSvcPrefix) {
		fail(w, fmt.Errorf("只能改本应用创建的桌面图标"))
		return
	}
	sql := fmt.Sprintf(`update entry set is_display = %t, updated_at = now() where service_name = %s;`, req.On, qdStr(svc))
	if req.On {
		sql += qdDeskInsertSQL(svc, qdUserIDs())
	} else {
		sql += fmt.Sprintf(`delete from user_desktop_entry where service_name = %s;`, qdStr(svc))
	}
	if _, err := qdQ(sql); err != nil {
		fail(w, fmt.Errorf("操作失败：%s", qdFirstLine(err.Error())))
		return
	}
	qdStorePatch(svc, func(v *qdSaved) { v.Disabled = !req.On })
	ok(w, map[string]any{"service": svc, "on": req.On})
}

func apiQdPlace(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, err)
		return
	}
	svc := strings.TrimSpace(req.Service)
	if !strings.HasPrefix(svc, qdSvcPrefix) {
		fail(w, fmt.Errorf("只能放回本应用创建的桌面图标"))
		return
	}
	if _, err := qdQ(qdDeskInsertSQL(svc, qdUserIDs()[:1])); err != nil {
		fail(w, fmt.Errorf("放回失败：%s", qdFirstLine(err.Error())))
		return
	}
	ok(w, map[string]any{"service": svc})
}

/* ---------------- 端口探测 ---------------- */

// qdPortKind 探一个端口像不像网页：html / redirect / json / other / closed
func qdPortKind(protocol string, port int) (kind, frame, label string, https bool) {
	tr := &http.Transport{
		TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
		DisableKeepAlives: true,
		DialContext:       (&net.Dialer{Timeout: 1500 * time.Millisecond}).DialContext,
	}
	cl := &http.Client{
		Timeout:   2500 * time.Millisecond,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	try := func(proto string) (*http.Response, error) {
		req, err := http.NewRequest("GET", proto+"://127.0.0.1:"+strconv.Itoa(port)+"/", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 Xiaofeiniu/1.0")
		return cl.Do(req)
	}
	resp, err := try(protocol)
	usedProto := protocol
	if err != nil && protocol != "https" {
		// http 打不开时再试一次 https：只开 https 的服务很常见
		if r2, e2 := try("https"); e2 == nil {
			resp, err, usedProto = r2, nil, "https"
		}
	}
	if err != nil || resp == nil {
		return "closed", "unknown", "", false
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4096)
	frame = "ok"
	if xf := strings.ToLower(resp.Header.Get("X-Frame-Options")); strings.Contains(xf, "deny") || strings.Contains(xf, "sameorigin") {
		frame = "blocked"
	}
	if csp := strings.ToLower(resp.Header.Get("Content-Security-Policy")); strings.Contains(csp, "frame-ancestors") {
		frame = "blocked"
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		kind = "redirect"
	case strings.Contains(ct, "text/html"):
		kind = "html"
	case strings.Contains(ct, "json"):
		kind = "json"
	default:
		kind = "other"
	}
	if usedProto == "https" && protocol != "https" {
		label = "仅 https"
	}
	return kind, frame, label, usedProto == "https"
}

func qdScore(kind string) int {
	switch kind {
	case "html":
		return 3
	case "redirect":
		return 2
	case "json":
		return 1
	}
	return 0
}

// apiQdPorts 探这个容器对外发布的端口，并给出推荐顺序
func apiQdPorts(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		fail(w, fmt.Errorf("缺少容器名"))
		return
	}
	if !dockerAvailable() {
		fail(w, fmt.Errorf("这台机器上没有 docker"))
		return
	}
	raw, err := dkExec("inspect", name, "--format", "{{json .NetworkSettings.Ports}}|{{.HostConfig.NetworkMode}}")
	if err != nil {
		fail(w, fmt.Errorf("%s", qdFirstLine(err.Error())))
		return
	}
	parts := strings.SplitN(raw, "|", 2)
	bind := map[string][]struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	}{}
	_ = json.Unmarshal([]byte(parts[0]), &bind)
	mode := ""
	if len(parts) > 1 {
		mode = strings.TrimSpace(parts[1])
	}
	type portRow struct {
		Port    int    `json:"port"`
		Private int    `json:"private"`
		Proto   string `json:"proto"`
		HTTPS   bool   `json:"https"`
		Kind    string `json:"kind"`
		Frame   string `json:"frame"`
		Score   int    `json:"score"`
		Label   string `json:"label"`
	}
	rows := []portRow{}
	seen := map[int]bool{}
	for spec, list := range bind {
		pp := 0
		if i := strings.IndexByte(spec, '/'); i > 0 {
			pp, _ = strconv.Atoi(spec[:i])
		}
		proto := "tcp"
		if strings.HasSuffix(spec, "/udp") {
			proto = "udp"
		}
		for _, b := range list {
			hp, _ := strconv.Atoi(b.HostPort)
			if hp < 1 || seen[hp] {
				continue
			}
			seen[hp] = true
			row := portRow{Port: hp, Private: pp, Proto: proto, Kind: "other", Frame: "unknown"}
			if proto == "tcp" {
				row.Kind, row.Frame, row.Label, row.HTTPS = qdPortKind("http", hp)
				row.Score = qdScore(row.Kind)
			}
			rows = append(rows, row)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Port < rows[j].Port })
	want := append([]portRow{}, rows...)
	sort.SliceStable(want, func(i, j int) bool { return want[i].Score > want[j].Score })
	rec := []int{}
	for _, p := range want {
		if p.Score > 0 && len(rec) < 2 {
			rec = append(rec, p.Port)
		}
	}
	ok(w, map[string]any{"ports": rows, "recommend": rec, "ip": localIP(), "mode": mode})
}

/* ---------------- 图标设置 ---------------- */

// apiQdIconAuto 按条目地址抓 favicon
func apiQdIconAuto(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, err)
		return
	}
	rows, err := qdRows()
	if err != nil {
		fail(w, err)
		return
	}
	var hit *qdRow
	for i := range rows {
		if rows[i].Svc == req.Service {
			hit = &rows[i]
			break
		}
	}
	if hit == nil {
		fail(w, fmt.Errorf("找不到这条图标"))
		return
	}
	u := qdURLOf(hit.URL)
	target := qdBuildURL(u.Protocol, u.Host, qdPortOf(u), u.RPath)
	if u.RPath == "" {
		target = qdBuildURL(u.Protocol, u.Host, qdPortOf(u), u.Path)
	}
	img := qdFetchFavicon(target)
	if img == nil {
		ok(w, map[string]any{"ok": false, "source": "none", "iconUrl": ""})
		return
	}
	icon, err := qdWriteIcon(req.Service, img)
	if err != nil {
		fail(w, fmt.Errorf("图标写不进去：%s", err.Error()))
		return
	}
	if _, err := qdQ(fmt.Sprintf("update entry set icon = %s, updated_at = now() where service_name = %s;", qdStr(icon), qdStr(req.Service))); err != nil {
		fail(w, err)
		return
	}
	qdMarkIcon(req.Service, false)
	ok(w, map[string]any{"ok": true, "source": "port", "iconUrl": qdItemIconURL(req.Service)})
}

// apiQdIconData 上传的图片（JSON + base64 data URL）
func apiQdIconData(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
		Data    string `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 12<<20)).Decode(&req); err != nil {
		fail(w, fmt.Errorf("图片没读上来：%s", err.Error()))
		return
	}
	raw := req.Data
	if i := strings.Index(raw, ","); i > 0 && strings.Contains(raw[:i], "base64") {
		raw = raw[i+1:]
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		fail(w, fmt.Errorf("图片数据坏了"))
		return
	}
	if len(b) > 8<<20 {
		fail(w, fmt.Errorf("图片超过 8MB 了，先压小一点"))
		return
	}
	img, err := qdDecode(b)
	if err != nil {
		fail(w, fmt.Errorf("这个文件不是图片（支持 png / jpg / gif / ico）"))
		return
	}
	qdApplyIconImage(w, req.Service, img, true)
}

// apiQdIconPath 用 NAS 上已有的图片
func apiQdIconPath(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
		Path    string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		fail(w, err)
		return
	}
	p := strings.TrimSpace(req.Path)
	if !strings.HasPrefix(p, "/") {
		fail(w, fmt.Errorf("只认绝对路径"))
		return
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		fail(w, fmt.Errorf("读不到这个文件"))
		return
	}
	if st.Size() > 8<<20 {
		fail(w, fmt.Errorf("图片太大（超过 8MB）"))
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		fail(w, fmt.Errorf("读不到这个文件"))
		return
	}
	img, err := qdDecode(b)
	if err != nil {
		fail(w, fmt.Errorf("这个文件不是图片（支持 png / jpg / gif / ico）"))
		return
	}
	qdApplyIconImage(w, req.Service, img, true)
}

func qdApplyIconImage(w http.ResponseWriter, service string, img image.Image, custom bool) {
	service = strings.TrimSpace(service)
	if !strings.HasPrefix(service, qdSvcPrefix) {
		fail(w, fmt.Errorf("只能改本应用创建的桌面图标"))
		return
	}
	icon, err := qdWriteIcon(service, img)
	if err != nil {
		fail(w, fmt.Errorf("图标写不进去：%s", err.Error()))
		return
	}
	if _, err := qdQ(fmt.Sprintf("update entry set icon = %s, updated_at = now() where service_name = %s;", qdStr(icon), qdStr(service))); err != nil {
		fail(w, err)
		return
	}
	qdMarkIcon(service, custom)
	ok(w, map[string]any{"ok": true, "iconUrl": qdItemIconURL(service)})
}

// apiQdIcon 卡片上的图标：目录里没有就 404（前端退首字母方块）
func apiQdIcon(w http.ResponseWriter, r *http.Request) {
	svc := r.URL.Query().Get("service")
	if svc == "" {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(qdIconDir(), qdIconName(svc)+"_64.png")
	b, err := os.ReadFile(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=600")
	_, _ = w.Write(b)
}

/* ---------------- NAS 目录浏览（换图标用） ---------------- */

var qdImgRe = regexp.MustCompile(`(?i)\.(png|jpe?g|webp|gif|bmp|ico)$`)

func apiQdDirList(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSpace(r.URL.Query().Get("path"))
	if p == "" {
		p = "/vol1"
	}
	if !strings.HasPrefix(p, "/") {
		fail(w, fmt.Errorf("只认绝对路径"))
		return
	}
	ents, err := os.ReadDir(p)
	if err != nil {
		fail(w, fmt.Errorf("读目录失败：%s", qdFirstLine(err.Error())))
		return
	}
	type row struct {
		Name  string `json:"name"`
		Path  string `json:"path"`
		IsDir bool   `json:"is_dir"`
	}
	out := []row{}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(p, e.Name())
		if e.IsDir() {
			out = append(out, row{Name: e.Name(), Path: full, IsDir: true})
			continue
		}
		if qdImgRe.MatchString(e.Name()) {
			out = append(out, row{Name: e.Name(), Path: full})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	parent := filepath.Dir(p)
	if parent == "." {
		parent = "/"
	}
	ok(w, map[string]any{"path": p, "parent": parent, "entries": out})
}

/* ---------------- 容器图标（添加弹窗里那个小图） ---------------- */

var qdCtrIconCache = struct {
	mu sync.Mutex
	m  map[string]qdIconHit
}{m: map[string]qdIconHit{}}

type qdIconHit struct {
	b  []byte
	at time.Time
}

// apiQdCtrIcon 按容器名 + 镜像去找图标：先看它发布的网页端口有没有 favicon
func apiQdCtrIcon(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" || !dockerAvailable() {
		http.NotFound(w, r)
		return
	}
	c := &qdCtrIconCache
	c.mu.Lock()
	if hit, ok := c.m[name]; ok && time.Since(hit.at) < 30*time.Minute {
		b := hit.b
		c.mu.Unlock()
		if len(b) == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "private, max-age=1800")
		_, _ = w.Write(b)
		return
	}
	c.mu.Unlock()

	var buf bytes.Buffer
	if img := qdCtrIconImage(name); img != nil {
		_ = png.Encode(&buf, qdSquare(img, 64))
	}
	c.mu.Lock()
	if len(c.m) > 200 {
		c.m = map[string]qdIconHit{}
	}
	c.m[name] = qdIconHit{b: buf.Bytes(), at: time.Now()}
	c.mu.Unlock()
	if buf.Len() == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "private, max-age=1800")
	_, _ = w.Write(buf.Bytes())
}

// qdCtrIconImage 容器网页端口的 favicon（没有就 nil）
func qdCtrIconImage(name string) image.Image {
	raw, err := dkExec("inspect", name, "--format", "{{json .NetworkSettings.Ports}}")
	if err != nil {
		return nil
	}
	ports := map[string][]struct {
		HostPort string `json:"HostPort"`
	}{}
	if json.Unmarshal([]byte(raw), &ports) != nil {
		return nil
	}
	for _, list := range ports {
		for _, b := range list {
			p, _ := strconv.Atoi(b.HostPort)
			if p < 1 {
				continue
			}
			if img := qdFetchFavicon("http://127.0.0.1:" + strconv.Itoa(p) + "/"); img != nil {
				return img
			}
		}
	}
	return nil
}

/* ---------------- 窗口内打开（?open=<service>） ---------------- */

// apiQdView 桌面窗口里内嵌的那一页：给出条目真实地址 + 能不能嵌
func apiQdView(w http.ResponseWriter, r *http.Request) {
	svc := r.URL.Query().Get("service")
	rows, err := qdRows()
	if err != nil {
		fail(w, err)
		return
	}
	for _, row := range rows {
		if row.Svc != svc {
			continue
		}
		u := qdURLOf(row.URL)
		path := u.RPath
		if path == "" {
			path = u.Path
		}
		target := qdBuildURL(u.Protocol, u.Host, qdPortOf(u), path)
		title := qdTitleOf(row.Title)
		ok(w, map[string]any{
			"service": svc,
			"title":   title,
			"url":     target,
			"frame":   qdFrameOf(target),
		})
		return
	}
	fail(w, fmt.Errorf("这条桌面图标已经不存在了（可能刚被移除）"))
}

// qdFrameOf 这个地址允许不允许被窗口内嵌
func qdFrameOf(target string) string {
	resp, err := qdHTTP.Get(target)
	if err != nil {
		return "unknown"
	}
	defer resp.Body.Close()
	if xf := strings.ToLower(resp.Header.Get("X-Frame-Options")); strings.Contains(xf, "deny") || strings.Contains(xf, "sameorigin") {
		return "blocked"
	}
	if csp := strings.ToLower(resp.Header.Get("Content-Security-Policy")); strings.Contains(csp, "frame-ancestors") {
		return "blocked"
	}
	return "ok"
}

// qdFirstLine 数据库 / docker 的长报错只留第一行有用的话
func qdFirstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i > 0 {
		s = s[:i]
	}
	s = strings.ReplaceAll(s, "ERROR:  ", "")
	s = strings.ReplaceAll(s, "ERROR: ", "")
	if len(s) > 160 {
		s = s[:160]
	}
	return s
}

/* ---------------- 自己的清单（重装 / 清库之后靠它对账复原） ----------------
   飞牛在卸载应用时会删掉 entry 里属于本应用的条目，但 user_desktop_entry 还在 ——
   不自己留一份清单，用户每次升级小飞牛，桌面图标就全没了（卡片也全空）。
   所以每加一条就记一份到数据目录，启动时按它把 entry 补回来。 */

type qdSaved struct {
	Service   string `json:"service"`
	Title     string `json:"title"`
	Protocol  string `json:"protocol"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Path      string `json:"path"`
	OpenType  string `json:"openType"`
	AllUsers  bool   `json:"allUsers"`
	Disabled  bool   `json:"disabled"`
	UpdatedAt string `json:"updatedAt"`
}

type qdStoreFile struct {
	Items []qdSaved `json:"items"`
}

var qdStoreMu sync.Mutex

func qdStoreLoad() qdStoreFile {
	var s qdStoreFile
	if b, err := os.ReadFile(dataPath("quickdesk.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func qdStoreWrite(s qdStoreFile) {
	b, _ := json.MarshalIndent(s, "", " ")
	_ = os.WriteFile(dataPath("quickdesk.json"), b, 0o644)
}

func qdStorePut(it qdSaved) {
	qdStoreMu.Lock()
	defer qdStoreMu.Unlock()
	s := qdStoreLoad()
	it.UpdatedAt = time.Now().Format("2006-01-02 15:04")
	for i := range s.Items {
		if s.Items[i].Service == it.Service {
			s.Items[i] = it
			qdStoreWrite(s)
			return
		}
	}
	s.Items = append(s.Items, it)
	qdStoreWrite(s)
}

func qdStoreDel(service string) {
	qdStoreMu.Lock()
	defer qdStoreMu.Unlock()
	s := qdStoreLoad()
	out := s.Items[:0]
	for _, x := range s.Items {
		if x.Service != service {
			out = append(out, x)
		}
	}
	s.Items = out
	qdStoreWrite(s)
}

// qdStorePatch 改清单里某条的字段（改开关 / 改地址时用）
func qdStorePatch(service string, fn func(*qdSaved)) {
	qdStoreMu.Lock()
	defer qdStoreMu.Unlock()
	s := qdStoreLoad()
	for i := range s.Items {
		if s.Items[i].Service == service {
			fn(&s.Items[i])
			s.Items[i].UpdatedAt = time.Now().Format("2006-01-02 15:04")
			qdStoreWrite(s)
			return
		}
	}
}

func qdSavedOfRow(r qdRow) qdSaved {
	u := qdURLOf(r.URL)
	path := u.Path
	if u.RPath != "" {
		path = u.RPath
	}
	return qdSaved{
		Service:  r.Svc,
		Title:    qdTitleOf(r.Title),
		Protocol: u.Protocol,
		Host:     u.Host,
		Port:     qdPortOf(u),
		Path:     path,
		OpenType: r.OType,
		AllUsers: true,
		Disabled: !qdBool(r.Disp),
	}
}

// qdReconcile 启动对账：清单里有、库里没有 → 重建；库里多出来的 → 纳入清单；
// 开关开着但桌面项丢了 → 补回去。飞牛卸载应用会清 entry，这一步让图标自己长回来。
func qdReconcile() {
	rows, err := qdRows()
	if err != nil {
		return
	}
	have := map[string]qdRow{}
	for _, r := range rows {
		have[r.Svc] = r
	}
	users := qdUserIDs()
	s := qdStoreLoad()
	dirty := false

	for _, it := range s.Items {
		r, ok := have[it.Service]
		if !ok {
			uids := users
			if !it.AllUsers && len(uids) > 1 {
				uids = uids[:1]
			}
			icon := qdIconStatic + qdIconName(it.Service) + "_{0}.png"
			urlJSON := qdURLJSON(it.Service, it.Protocol, it.Host, it.Port, it.Path, it.OpenType)
			if err := qdSaveEntry(it.Service, it.Title, icon, it.OpenType, urlJSON, uids); err != nil {
				log.Printf("快捷桌面对账：重建 %s 失败：%v", it.Service, err)
				continue
			}
			if it.Disabled {
				_, _ = qdQ(fmt.Sprintf("update entry set is_display = false where service_name = %s;", qdStr(it.Service)))
				_, _ = qdQ(fmt.Sprintf("delete from user_desktop_entry where service_name = %s;", qdStr(it.Service)))
			}
			log.Printf("快捷桌面对账：已重建 %s", it.Service)
			continue
		}
		// 开关是开着的、桌面上却没有它（被清理 / 被右键移除过）：补回去
		if !it.Disabled && len(r.UIDs) == 0 {
			if _, err := qdQ(qdDeskInsertSQL(it.Service, users)); err == nil {
				log.Printf("快捷桌面对账：已放回桌面 %s", it.Service)
			}
		}
	}

	known := map[string]bool{}
	for _, it := range s.Items {
		known[it.Service] = true
	}
	for _, r := range rows {
		if !known[r.Svc] {
			s.Items = append(s.Items, qdSavedOfRow(r))
			dirty = true
		}
	}
	if dirty {
		qdStoreMu.Lock()
		qdStoreWrite(s)
		qdStoreMu.Unlock()
	}
}
