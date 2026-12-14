package main

import (
	"os"
	"path/filepath"
	"testing"
)

// 删主机时如果删的正好是当前数据源，必须把数据源切回本机：
// 否则 srcState.id 指向一条已经不存在的配置，之后每个接口都会去连一个死 id。
func TestSshHostDeleteResetsCurrentSource(t *testing.T) {
	oldDir, oldHosts := dataDir, sshHosts
	dataDir = t.TempDir()
	sshHosts = []SshHost{{ID: "abc", Name: "测试机", Host: "10.0.0.9", User: "root", Port: 22}}

	srcState.mu.Lock()
	oldID := srcState.id
	srcState.id = "abc"
	srcState.mu.Unlock()

	defer func() {
		dataDir, sshHosts = oldDir, oldHosts
		srcState.mu.Lock()
		srcState.id = oldID
		srcState.mu.Unlock()
	}()

	if err := sshHostDelete("abc"); err != nil {
		t.Fatalf("删主机失败：%v", err)
	}
	if got := srcID(); got != "" {
		t.Fatalf("删掉当前数据源后应切回本机，实际还指着 %q", got)
	}
	if len(sshHosts) != 0 {
		t.Fatalf("列表里还剩 %d 台", len(sshHosts))
	}
	b, err := os.ReadFile(filepath.Join(dataDir, "ssh_hosts.json"))
	if err != nil {
		t.Fatalf("配置没写盘：%v", err)
	}
	if len(b) == 0 || string(b) == "null" {
		t.Fatalf("写出来的配置不对：%q", string(b))
	}
}

// 删的不是当前那台，就不该动数据源；内置「本机」一律不给删
func TestSshHostDeleteKeepsSourceAndRefusesLocal(t *testing.T) {
	oldDir, oldHosts := dataDir, sshHosts
	dataDir = t.TempDir()
	sshHosts = []SshHost{
		{ID: "abc", Name: "测试机", Host: "10.0.0.9", User: "root", Port: 22},
		{ID: "def", Name: "另一台", Host: "10.0.0.10", User: "root", Port: 22},
	}

	srcState.mu.Lock()
	oldID := srcState.id
	srcState.id = "abc"
	srcState.mu.Unlock()

	defer func() {
		dataDir, sshHosts = oldDir, oldHosts
		srcState.mu.Lock()
		srcState.id = oldID
		srcState.mu.Unlock()
	}()

	if err := sshHostDelete("def"); err != nil {
		t.Fatalf("删主机失败：%v", err)
	}
	if got := srcID(); got != "abc" {
		t.Fatalf("删别的机器不该动数据源，现在变成 %q", got)
	}
	if err := sshHostDelete(localHost.ID); err == nil {
		t.Fatal("内置「本机」不该允许删除")
	}
	if err := sshHostDelete("nope"); err == nil {
		t.Fatal("不存在的 id 应该报错")
	}
}

// 卡片缓存里留着上一轮的采集值，但名字/地址/账号是配置：改完要立刻生效
func TestCardApplyIdentityOverridesCachedFields(t *testing.T) {
	c := hostCard{ID: "abc", Name: "旧名字", Addr: "10.0.0.9", User: "root", Online: true, CPU: 12}
	cardApplyIdentity(&c, SshHost{ID: "abc", Name: "新名字", Host: "10.0.0.9", User: "admin", Port: 2222})
	if c.Name != "新名字" || c.User != "admin" {
		t.Fatalf("身份字段没被覆盖：name=%q user=%q", c.Name, c.User)
	}
	if c.Addr != "10.0.0.9:2222" {
		t.Fatalf("非 22 端口要带在地址后面，实际 %q", c.Addr)
	}
	if c.CPU != 12 {
		t.Fatalf("采集值不该被抹掉，CPU 变成 %v", c.CPU)
	}
}
