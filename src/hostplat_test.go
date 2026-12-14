package main

import "testing"

// /proc/net/tcp 里的地址是小端十六进制，最容易写错的就是字节序
func TestProcNetAddr(t *testing.T) {
	cases := []struct {
		in   string
		v6   bool
		want string
	}{
		{"0100007F:0016", false, "127.0.0.1:22"},
		{"00000000:0050", false, "0.0.0.0:80"},
		{"0101A8C0:1F90", false, "192.168.1.1:8080"},
		// ::1 在 /proc/net/tcp6 里是 32 个十六进制字符 + :端口，四个 32 位字各按小端排
		{"00000000000000000000000001000000:0050", true, "[::1]:80"},
		{"", false, ""},
	}
	for _, c := range cases {
		if got := procNetAddr(c.in, c.v6); got != c.want {
			t.Errorf("procNetAddr(%q) = %q，期望 %q", c.in, got, c.want)
		}
	}
}

func TestProcNetState(t *testing.T) {
	pairs := map[string]string{
		"01": "ESTAB", "0A": "LISTEN", "06": "TIME-WAIT", "07": "UNCONN", "08": "CLOSE-WAIT", "0a": "LISTEN",
	}
	for in, want := range pairs {
		if got := procNetState(in); got != want {
			t.Errorf("procNetState(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// macOS 的 netstat 用「点分端口」：192.168.1.5.22
func TestNetstatAddr(t *testing.T) {
	cases := map[string]string{
		"192.168.1.5.22": "192.168.1.5:22",
		"*.22":           "*:22",
		"fe80::1.546":    "[fe80::1]:546",
		"127.0.0.1.631":  "127.0.0.1:631",
		"not-an-address": "not-an-address",
	}
	for in, want := range cases {
		if got := netstatAddr(in); got != want {
			t.Errorf("netstatAddr(%q) = %q，期望 %q", in, got, want)
		}
	}
}

// "-tnpH state established" 里的 state 带 a，混在一起判 -a 会把监听也当成连接
func TestSSSplitArgs(t *testing.T) {
	flags, filter := ssSplitArgs("-tnpH state established")
	if flags != "tnpH" {
		t.Errorf("flags = %q，期望 tnpH", flags)
	}
	if filter != "state established" {
		t.Errorf("filter = %q，期望 state established", filter)
	}
	flags, filter = ssSplitArgs("-tulnpH")
	if flags != "tulnpH" || filter != "" {
		t.Errorf("无过滤词时 = %q / %q", flags, filter)
	}
}

func TestParseOSRelease(t *testing.T) {
	s := "PRETTY_NAME=\"OpenWrt 24.10.0\"\nID=openwrt\nID_LIKE=\"lede\"\n# 注释\n"
	kv := parseOSRelease(s)
	if kv["ID"] != "openwrt" {
		t.Errorf("ID = %q", kv["ID"])
	}
	if kv["PRETTY_NAME"] != "OpenWrt 24.10.0" {
		t.Errorf("PRETTY_NAME 引号没去掉：%q", kv["PRETTY_NAME"])
	}
	if kv["ID_LIKE"] != "lede" {
		t.Errorf("ID_LIKE = %q", kv["ID_LIKE"])
	}
}

func TestBSDSwapBytes(t *testing.T) {
	s := "total = 2048.00M  used = 512.50M  free = 1535.50M"
	if got := bsdSwapBytes(s, "total"); got != 2048*1024*1024 {
		t.Errorf("total = %d", got)
	}
	if got := bsdSwapBytes(s, "used"); got != uint64(512.5*1024*1024) {
		t.Errorf("used = %d", got)
	}
	if got := bsdSwapBytes("", "total"); got != 0 {
		t.Errorf("空串应返回 0，实得 %d", got)
	}
}
