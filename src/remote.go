package main

import (
	"net/http"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type CertInfo struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Subject string `json:"subject"`
	Issuer  string `json:"issuer"`
	NotAfter int64 `json:"not_after"`
	Days    int    `json:"days"`
	Level   string `json:"level"`
}

func scanCerts() []CertInfo {
	dirs := []string{"/usr/trim/etc/ssl", "/usr/trim/etc/cert", "/etc/ssl/fnos", "/vol1/@appdata/cert"}
	var out []CertInfo
	for _, d := range dirs {
		ms, _ := filepath.Glob(filepath.Join(d, "**", "*.pem"))
		ms2, _ := filepath.Glob(filepath.Join(d, "*.pem"))
		ms3, _ := filepath.Glob(filepath.Join(d, "*.crt"))
		for _, p := range append(append(ms, ms2...), ms3...) {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			block, _ := pem.Decode(b)
			if block == nil {
				continue
			}
			crt, err := x509.ParseCertificate(block.Bytes)
			if err != nil {
				continue
			}
			days := int(time.Until(crt.NotAfter).Hours() / 24)
			lv := "ok"
			if days < 0 {
				lv = "danger"
			} else if days < 14 {
				lv = "warn"
			}
			out = append(out, CertInfo{
				Name: filepath.Base(p), Path: p,
				Subject:  crt.Subject.CommonName,
				Issuer:   crt.Issuer.CommonName,
				NotAfter: crt.NotAfter.Unix(),
				Days:     days, Level: lv,
			})
			if len(out) >= 20 {
				return out
			}
		}
	}
	return out
}

type ToolState struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	Detail  string `json:"detail"`
	Kind    string `json:"kind"`
}

func procExists(names ...string) (bool, string) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(b))
		for _, n := range names {
			if strings.Contains(comm, n) {
				return true, comm
			}
		}
	}
	return false, ""
}

func portOpen(port string) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func apiRemote(w http.ResponseWriter, r *http.Request) {
	ifs := interfaces()
	var ipv6 string
	for _, i := range ifs {
		if i.IP6 != "" {
			ipv6 = i.IP6
			break
		}
	}
	cdRunning, cdName := procExists("cloudflared")
	frRunning, frName := procExists("frpc", "frps")
	ddnsRunning, ddnsName := procExists("ddns-go", "ddns")
	proxyRunning, proxyName := procExists("nginx", "caddy", "traefik")

	tools := []ToolState{
		{Name: "Cloudflared 隧道", Running: cdRunning, Detail: orDash(cdName), Kind: "tunnel"},
		{Name: "FRP 客户端", Running: frRunning, Detail: orDash(frName), Kind: "tunnel"},
		{Name: "DDNS 客户端", Running: ddnsRunning, Detail: orDash(ddnsName), Kind: "ddns"},
		{Name: "反向代理", Running: proxyRunning, Detail: orDash(proxyName), Kind: "proxy"},
	}
	certs := scanCerts()
	ok(w, map[string]any{
		"public_ip":  pubIPCached(),
		"ipv6":       ipv6,
		"hostname":   hostname(),
		"gateway":    defaultGateway(),
		"dns":        dnsServers(),
		"port80":     portOpen("80"),
		"port443":    portOpen("443"),
		"tools":      tools,
		"certs":      certs,
		"ifaces":     ifs,
		"ddns_domains": ddnsDomains(),
		"self_urls":  accessURLs(),
	})
}

func ddnsDomains() []string {
	var out []string
	// ddns-go 配置
	ms, _ := filepath.Glob("/vol1/@appdata/ddns-go/*.yaml")
	ms2, _ := filepath.Glob("/root/.ddns_go_config.yaml")
	for _, p := range append(ms, ms2...) {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			l := strings.TrimSpace(line)
			if strings.HasPrefix(l, "- ipv4:") || strings.HasPrefix(l, "domains:") {
				continue
			}
			if strings.Contains(l, ".") && !strings.HasPrefix(l, "#") && strings.Contains(l, "domains") {
				out = append(out, l)
			}
		}
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

func accessURLs() []map[string]string {
	ip := localIP()
	return []map[string]string{
		{"label": "飞牛桌面", "url": "http://" + ip + ":5666"},
		{"label": "SSH", "url": "ssh://" + ip + ":22"},
	}
}
