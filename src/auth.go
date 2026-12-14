package main

// 登录鉴权。
//
// 面板可以直接暴露在裸服务器上，没有外层网关挡着，所有接口默认是裸的；
// 「打开网页就能拿到 root shell」这件事必须堵住。这里做最小可用的一套：
//
//   - 单管理员账号，密码 bcrypt 存 data/auth.json（0600）
//   - 首次打开没有密码 → 强制走设置页，设完才进面板
//   - 会话是随机 token 放 HttpOnly cookie，默认 12 小时，「记住我」30 天
//   - 同一 IP 连续失败 5 次锁 15 分钟，挡在线爆破
//   - XPANEL_NO_AUTH=1 可整体关掉（例如仍挂在自家反向代理后面），日志会明确警告
//
// 会话只放内存：面板重启就要重新登录。这是故意的——重启通常意味着升级或改动配置，
// 顺手踢掉所有会话比把 token 落盘更安全。

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	authCookie   = "xpanel_sid"
	sessTTL      = 12 * time.Hour
	sessTTLKeep  = 30 * 24 * time.Hour
	minPassLen   = 8
	maxFailPerIP = 5
	failWindow   = 15 * time.Minute
	authFilePerm = 0o600
)

type authFile struct {
	User      string `json:"user"`
	Hash      string `json:"hash"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

type session struct {
	user string
	exp  time.Time
}

var (
	authMu   sync.Mutex
	authData authFile
	sessions = map[string]session{}
	failures = map[string]*failRec{}
)

type failRec struct {
	n     int
	until time.Time
	seen  time.Time
}

func loadAuth() {
	b, err := os.ReadFile(dataPath("auth.json"))
	authMu.Lock()
	defer authMu.Unlock()
	if err != nil {
		authData = authFile{}
		return
	}
	var f authFile
	if json.Unmarshal(b, &f) == nil {
		authData = f
	}
}

func saveAuthLocked() error {
	b, _ := json.MarshalIndent(authData, "", "  ")
	return os.WriteFile(dataPath("auth.json"), b, authFilePerm)
}

func authInitialized() bool {
	authMu.Lock()
	defer authMu.Unlock()
	return authData.Hash != ""
}

// clientMode 桌面客户端形态：进程就跑在用户自己的电脑上、只监听回环，
// 同机的浏览器就是唯一使用者，再要求设一个管理员密码纯属添乱。
// 由 main 按「非 Linux 且监听 127.0.0.1」或 XPANEL_CLIENT=1 置位；
// 一旦有人改成 -listen 0.0.0.0，就退回服务器形态，鉴权照旧。
var clientMode bool

func authNoAuth() bool { return env("XPANEL_NO_AUTH", "") == "1" || clientMode }

/* ---------------- 会话 ---------------- */

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func sessionCreate(user string, keep bool) (string, time.Duration, error) {
	tok, err := newToken()
	if err != nil {
		return "", 0, err
	}
	ttl := sessTTL
	if keep {
		ttl = sessTTLKeep
	}
	authMu.Lock()
	sessions[tok] = session{user: user, exp: time.Now().Add(ttl)}
	// 顺手清过期，避免长期不重启时 map 只增不减
	now := time.Now()
	for k, s := range sessions {
		if now.After(s.exp) {
			delete(sessions, k)
		}
	}
	authMu.Unlock()
	return tok, ttl, nil
}

func sessionUser(r *http.Request) (string, bool) {
	c, err := r.Cookie(authCookie)
	if err != nil || c.Value == "" {
		return "", false
	}
	authMu.Lock()
	s, ok := sessions[c.Value]
	if ok && time.Now().After(s.exp) {
		delete(sessions, c.Value)
		ok = false
	}
	authMu.Unlock()
	if !ok {
		return "", false
	}
	return s.user, true
}

func sessionDrop(r *http.Request) {
	c, err := r.Cookie(authCookie)
	if err != nil {
		return
	}
	authMu.Lock()
	delete(sessions, c.Value)
	authMu.Unlock()
}

func sessionDropAll() {
	authMu.Lock()
	sessions = map[string]session{}
	authMu.Unlock()
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, tok string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     authCookie,
		Value:    tok,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name: authCookie, Value: "", Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	})
}

/* ---------------- 失败限流 ---------------- */

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// 只有「直连或可信反代」时才看 X-Forwarded-For，否则任何人加个头就能绕过限流。
// 判据是请求来自本机/内网。
func clientIPForLimit(r *http.Request) string {
	ip := clientIP(r)
	if isPrivateIP(ip) {
		if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			if i := strings.IndexByte(xf, ','); i > 0 {
				xf = xf[:i]
			}
			if v := strings.TrimSpace(xf); v != "" {
				return v
			}
		}
	}
	return ip
}

func failLocked(ip string) (bool, time.Duration) {
	authMu.Lock()
	defer authMu.Unlock()
	f, ok := failures[ip]
	if !ok {
		return false, 0
	}
	now := time.Now()
	if now.Before(f.until) {
		return true, f.until.Sub(now)
	}
	if now.Sub(f.seen) > failWindow {
		delete(failures, ip)
	}
	return false, 0
}

// failAdd 记录一次失败，返回还剩几次机会（0 = 这次把自己锁了）
func failAdd(ip string) int {
	authMu.Lock()
	defer authMu.Unlock()
	now := time.Now()
	f, ok := failures[ip]
	if !ok || now.Sub(f.seen) > failWindow {
		f = &failRec{}
		failures[ip] = f
	}
	f.n++
	f.seen = now
	if f.n >= maxFailPerIP {
		f.until = now.Add(failWindow)
		f.n = 0
		return 0
	}
	return maxFailPerIP - f.n
}

func failClear(ip string) {
	authMu.Lock()
	delete(failures, ip)
	authMu.Unlock()
}

/* ---------------- HTTP ---------------- */

func apiAuthStatus(w http.ResponseWriter, r *http.Request) {
	user, authed := sessionUser(r)
	authMu.Lock()
	name := authData.User
	authMu.Unlock()
	ok(w, map[string]any{
		"initialized": authInitialized(),
		"authed":      authed && !authNoAuthReq(r) || authNoAuthReq(r),
		"user":        name,
		"current":     user,
		"no_auth":     authNoAuthReq(r),
		// 桌面客户端：本机免登录，但「设置密码」是有意义的（手机从局域网进来要用）
		"client_mode": clientMode && !lanForcedAuth(r),
		"pass_min":    minPassLen, // 前端别自己写死「8 位」，以后调规则两边不会漂
		// 未初始化时告诉前端「这台机器现在允不允许初始化」，免得用户填完账号密码
		// 才收到一句 100 多字的拒绝说明。已初始化时无意义，一律给 true。
		"setup_allowed": authInitialized() || setupAllowed(r),
	})
}

// setup 是最危险的一个接口：面板刚装上、密码还没设的时候，谁先访问谁就成了管理员。
// 只放行两种来源：内网/本机（正常部署场景：在局域网里点开设置），
// 或带上了 XPANEL_SETUP_TOKEN 的请求（服务器只暴露公网时，用这条显式授权）。
func setupAllowed(r *http.Request) bool {
	want := strings.TrimSpace(os.Getenv("XPANEL_SETUP_TOKEN"))
	if want != "" && subtleEqual(r.Header.Get("X-Setup-Token"), want) {
		return true
	}
	ip := clientIP(r)
	if isPrivateIP(ip) {
		return true
	}
	return false
}

// 等长比较，避免按字符提前返回泄露长度信息
func subtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func apiAuthSetup(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	if authInitialized() {
		fail(w, errors.New("管理员账号已经设置过了；忘了密码就停掉面板，删掉数据目录里的 auth.json 再启动"))
		return
	}
	if !setupAllowed(r) {
		fail(w, errors.New("为了不让公网上的人抢先设密码，首次设置只接受本机/内网访问。"+
			"在局域网里打开这个地址完成设置；服务器只能公网访问时，给面板设一个 XPANEL_SETUP_TOKEN，"+
			"并在请求头带上 X-Setup-Token"))
		return
	}
	in.User = strings.TrimSpace(in.User)
	if in.User == "" {
		in.User = "admin"
	}
	if err := checkPassStrength(in.Password); err != nil {
		fail(w, err)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(in.Password), bcrypt.DefaultCost)
	if err != nil {
		fail(w, err)
		return
	}
	authMu.Lock()
	authData = authFile{User: in.User, Hash: string(hash), CreatedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix()}
	err = saveAuthLocked()
	authMu.Unlock()
	if err != nil {
		fail(w, err)
		return
	}
	tok, ttl, err := sessionCreate(in.User, false)
	if err != nil {
		fail(w, err)
		return
	}
	setSessionCookie(w, r, tok, ttl)
	ok(w, map[string]any{"user": in.User})
}

func apiAuthLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		User     string `json:"user"`
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	ip := clientIPForLimit(r)
	if locked, left := failLocked(ip); locked {
		writeJSON(w, 200, map[string]any{
			"ok": false, "left": 0, "locked": true,
			"locked_sec": int(left.Seconds()), "retry_after": int(left.Seconds()),
			"error": "试错次数太多，" + humanDur(left) + "后再试",
		})
		return
	}
	authMu.Lock()
	user, hash := authData.User, authData.Hash
	authMu.Unlock()
	if hash == "" {
		fail(w, errors.New("还没设置管理员密码"))
		return
	}
	// 用户名字错也走一遍 bcrypt，避免「响应快 = 用户不存在」这种可枚举信号
	nameOK := strings.EqualFold(strings.TrimSpace(in.User), user)
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil || !nameOK {
		left := failAdd(ip)
		msg := "账号或密码不对"
		if left == 0 {
			msg = "试错次数太多，15 分钟后再试（也可能是别人在猜你的密码，可以顺手看一眼登录来源）"
		}
		writeJSON(w, 200, map[string]any{"ok": false, "error": msg, "left": left, "locked": left == 0})
		return
	}
	failClear(ip)
	tok, ttl, err := sessionCreate(user, in.Remember)
	if err != nil {
		fail(w, err)
		return
	}
	setSessionCookie(w, r, tok, ttl)
	ok(w, map[string]any{"user": user, "expires_in": int(ttl.Seconds())})
}

func apiAuthLogout(w http.ResponseWriter, r *http.Request) {
	sessionDrop(r)
	clearSessionCookie(w)
	ok(w, map[string]any{"bye": true})
}

func apiAuthMe(w http.ResponseWriter, r *http.Request) {
	user, authed := sessionUser(r)
	if !authed {
		fail(w, errors.New("未登录"))
		return
	}
	ok(w, map[string]any{"user": user})
}

func apiAuthPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, err)
		return
	}
	authMu.Lock()
	hash, user := authData.Hash, authData.User
	authMu.Unlock()
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Old)) != nil {
		failAdd(clientIPForLimit(r))
		fail(w, errors.New("原密码不对"))
		return
	}
	if err := checkPassStrength(in.New); err != nil {
		fail(w, err)
		return
	}
	newHash, err := bcrypt.GenerateFromPassword([]byte(in.New), bcrypt.DefaultCost)
	if err != nil {
		fail(w, err)
		return
	}
	authMu.Lock()
	authData.Hash = string(newHash)
	authData.UpdatedAt = time.Now().Unix()
	err = saveAuthLocked()
	authMu.Unlock()
	if err != nil {
		fail(w, err)
		return
	}
	// 改完密码踢掉所有会话（包括自己），下次请求会跳登录页
	sessionDropAll()
	clearSessionCookie(w)
	ok(w, map[string]any{"user": user, "relogin": true})
}

func checkPassStrength(p string) error {
	if len([]rune(p)) < minPassLen {
		return errors.New("密码至少 " + strconv.Itoa(minPassLen) + " 位")
	}
	if strings.TrimSpace(p) == "" {
		return errors.New("密码不能是空白")
	}
	return nil
}

func humanDur(d time.Duration) string {
	if d < time.Minute {
		return strconv.Itoa(int(d.Seconds())) + " 秒"
	}
	return strconv.Itoa(int(d.Minutes())) + " 分钟"
}

// authGate 包住整个站点：静态资源、接口都要登录，只放行登录页与鉴权接口本身。
// 未初始化（还没设密码）时，除登录页以外的所有请求都导向 /login.html。
func authGate(next http.Handler) http.Handler {
	if authNoAuth() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		switch {
		case p == "/login.html", p == "/login.js", p == "/auth.css",
			p == "/api/auth/status", p == "/api/auth/login",
			p == "/api/auth/setup", p == "/api/auth/logout", p == "/api/ping",
			p == "/favicon.ico", p == "/favicon.svg", p == "/apple-touch-icon.png",
			p == "/assets/logo.svg":
			next.ServeHTTP(w, r)
			return
		}
		if _, authed := sessionUser(r); authed {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(p, "/api/") {
			writeJSON(w, 401, map[string]any{"ok": false, "error": "未登录", "login": true})
			return
		}
		next2 := "/"
		if r.URL.RawQuery != "" {
			next2 = "/?" + r.URL.RawQuery
		}
		// 挂在反代子路径下时，登录页也在那个前缀里
		loginURL := "/login.html"
		if pre := env("XPANEL_PREFIX", ""); pre != "" && strings.HasPrefix(r.URL.Path, pre) {
			loginURL = pre + loginURL
		}
		http.Redirect(w, r, loginURL+"?next="+urlQueryEscape(next2), http.StatusFound)
	})
}

func urlQueryEscape(s string) string {
	// 只处理 next 里会出现的字符，避免为了一个跳转引 net/url 的整套逻辑
	repl := strings.NewReplacer("%", "%25", " ", "%20", "#", "%23", "&", "%26", "?", "%3F", "=", "%3D")
	return repl.Replace(s)
}
