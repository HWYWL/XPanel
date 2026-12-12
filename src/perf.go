package main

// 静态资源直出：gzip（一次压缩、按 ETag 缓存）+ ETag 304。
// 之前前端 966KB 的 JS/CSS 是明文传的，走内网穿透时尤其慢。

import (
	"bytes"
	"compress/gzip"
	"crypto/sha1"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

var timingEnabled = os.Getenv("XFN_TIMING") == "1"

func timingLog(name string, t0 time.Time) {
	if !timingEnabled {
		return
	}
	log.Printf("timing %-12s %6.1fms", name, float64(time.Since(t0).Microseconds())/1000)
}

var assetTypes = map[string]string{
	".js":   "text/javascript; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".html": "text/html; charset=utf-8",
	".svg":  "image/svg+xml",
	".json": "application/json; charset=utf-8",
}

type gzItem struct {
	etag string
	body []byte
}

var (
	gzMu    sync.Mutex
	gzCache = map[string]gzItem{}
)

func gzipAsset(key, etag string, raw []byte) []byte {
	gzMu.Lock()
	if it, ok := gzCache[key]; ok && it.etag == etag {
		gzMu.Unlock()
		return it.body
	}
	gzMu.Unlock()

	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return raw
	}
	_, _ = zw.Write(raw)
	_ = zw.Close()

	gzMu.Lock()
	gzCache[key] = gzItem{etag: etag, body: buf.Bytes()}
	gzMu.Unlock()
	return buf.Bytes()
}

func acceptsGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

// spaHandler 让前端静态资源直出，其余路径回 index.html（单页应用）
func spaHandler(static fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		f, err := static.Open(p)
		if err != nil {
			// 未知路径交给前端路由
			p = "index.html"
			if f, err = static.Open(p); err != nil {
				http.NotFound(w, r)
				return
			}
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}

		ctype := assetTypes[strings.ToLower(path.Ext(p))]
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		raw, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "read failed", 500)
			return
		}
		// ETag 必须跟着内容走：资源是 go:embed 打进来的，嵌入文件的修改时间恒为零，
		// 原来拿「时间+大小」做指纹，改了几行字但大小没变时浏览器会一直用旧缓存
		// （踩过一次：大屏样式改了，页面上还是旧的）。
		sum := sha1.Sum(raw)
		etag := fmt.Sprintf(`"%x"`, sum[:8])
		h := w.Header()
		h.Set("Content-Type", ctype)
		h.Set("ETag", etag)
		h.Set("Vary", "Accept-Encoding")
		// 每次都回来问一句，没变就 304；压缩体与内容都在内存里，代价很小
		h.Set("Cache-Control", "no-cache")
		if inm := r.Header.Get("If-None-Match"); inm != "" && inm == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}

		if ctype != "application/octet-stream" && len(raw) > 1024 && acceptsGzip(r) {
			body := gzipAsset(p, etag, raw)
			h.Set("Content-Encoding", "gzip")
			h.Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		}
		h.Set("Content-Length", strconv.Itoa(len(raw)))
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(raw)
		}
	})
}

// ttlSlice 是个很薄的 TTL 缓存：用来把 ss / /proc 这种几百毫秒的采集
// 摊到多个请求上。取出来时复制一份切片，调用方排序也不会污染缓存。
type ttlSlice[T any] struct {
	mu  sync.Mutex
	ttl time.Duration
	at  time.Time
	val []T
	has bool
	fn  func() []T
}

// reset 切数据源时用：上一台机器的列表不能拿来当缓存
func (c *ttlSlice[T]) reset() {
	c.mu.Lock()
	c.val, c.at, c.has = nil, time.Time{}, false
	c.mu.Unlock()
}

func (c *ttlSlice[T]) get() []T {
	c.mu.Lock()
	if c.has && time.Since(c.at) < c.ttl {
		v := c.val
		c.mu.Unlock()
		return append([]T(nil), v...)
	}
	c.mu.Unlock()

	v := c.fn()
	c.mu.Lock()
	c.val, c.at, c.has = v, time.Now(), true
	c.mu.Unlock()
	return append([]T(nil), v...)
}
