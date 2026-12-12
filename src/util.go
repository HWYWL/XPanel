package main

import (
	"context"
	"fmt"
	"math"
	"net"
	"os/exec"
	"strings"
	"time"
)

func contextWithTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), d)
}

func fmtBytes(v uint64) string {
	if v == 0 {
		return "0 B"
	}
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := int(math.Floor(math.Log(float64(v)) / math.Log(1024)))
	if i >= len(units) {
		i = len(units) - 1
	}
	f := float64(v) / math.Pow(1024, float64(i))
	if i == 0 {
		return fmt.Sprintf("%d %s", uint64(f), units[i])
	}
	if f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	if f >= 10 {
		return fmt.Sprintf("%.1f %s", f, units[i])
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}

func fmtRate(bps float64) string {
	return fmtBytes(uint64(bps)) + "/s"
}

func runCmd(name string, args ...string) (string, error) {
	ctx, cancel := contextWithTimeout(8 * time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// isPrivateIP 判断是否内网 / 本机地址：登录限流与首次设置放行都以它为准。
func isPrivateIP(ip string) bool {
	p := net.ParseIP(ip)
	if p == nil {
		return false
	}
	return p.IsPrivate() || p.IsLoopback() || p.IsLinkLocalUnicast()
}
