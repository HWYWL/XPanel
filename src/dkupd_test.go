package main

import "testing"

func TestDkSplitRepo(t *testing.T) {
	cases := []struct{ in, host, path string }{
		{"nginx", "registry-1.docker.io", "library/nginx"},
		{"library/nginx", "registry-1.docker.io", "library/nginx"},
		{"docker.io/library/nginx", "registry-1.docker.io", "library/nginx"},
		{"index.docker.io/bitnami/redis", "registry-1.docker.io", "bitnami/redis"},
		{"ghcr.io/immich-app/immich-server", "ghcr.io", "immich-app/immich-server"},
		{"localhost:5000/foo/bar", "localhost:5000", "foo/bar"},
		{"docker.m.daocloud.io/pingcap/tikv", "docker.m.daocloud.io", "pingcap/tikv"},
	}
	for _, c := range cases {
		h, p := dkSplitRepo(c.in)
		if h != c.host || p != c.path {
			t.Errorf("dkSplitRepo(%q) = %q/%q, 想要 %q/%q", c.in, h, p, c.host, c.path)
		}
	}
}

func TestDkPickDigest(t *testing.T) {
	digests := []string{
		"docker.m.daocloud.io/oceanbase/oceanbase-ce@sha256:aaa",
		"oceanbase/oceanbase-ce@sha256:bbb",
	}
	name, dig := dkPickDigest(digests, "oceanbase/oceanbase-ce")
	if name != "oceanbase/oceanbase-ce" || dig != "sha256:bbb" {
		t.Fatalf("挑错了：%q %q", name, dig)
	}
	name, dig = dkPickDigest(digests, "其他名字")
	if name != "docker.m.daocloud.io/oceanbase/oceanbase-ce" || dig != "sha256:aaa" {
		t.Fatalf("兜底应当取第一条：%q %q", name, dig)
	}
}

func TestDkIndexChild(t *testing.T) {
	body := []byte(`{"manifests":[
		{"digest":"sha256:amd","platform":{"architecture":"amd64","os":"linux"}},
		{"digest":"sha256:arm","platform":{"architecture":"arm64","os":"linux"}}]}`)
	if got := dkIndexChild(body, "application/vnd.oci.image.index.v1+json", "linux", "arm64"); got != "sha256:arm" {
		t.Fatalf("arm64 子清单 = %q", got)
	}
	// 有些镜像站把 Content-Type 写成 application/json，但 body 还是索引：也要认
	if got := dkIndexChild(body, "application/json", "linux", "amd64"); got != "sha256:amd" {
		t.Fatalf("按 body 认索引失败：%q", got)
	}
	// 单架构清单（没有 manifests 数组）不该返回任何子 digest
	single := []byte(`{"schemaVersion":2,"config":{"digest":"sha256:cfg"},"layers":[]}`)
	if got := dkIndexChild(single, "application/vnd.oci.image.manifest.v1+json", "linux", "arm64"); got != "" {
		t.Fatalf("单架构清单不该返回子 digest，实得 %q", got)
	}
}

func TestDkParseChallenge(t *testing.T) {
	h := `Bearer realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:library/nginx:pull"`
	realm, service, scope := dkParseChallenge(h)
	if realm != "https://auth.docker.io/token" || service != "registry.docker.io" ||
		scope != "repository:library/nginx:pull" {
		t.Fatalf("解析失败：%q %q %q", realm, service, scope)
	}
	if r, _, _ := dkParseChallenge(""); r != "" {
		t.Fatalf("空挑战应当返回空 realm")
	}
}
