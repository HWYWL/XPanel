package main

import "testing"

func TestDiskParent(t *testing.T) {
	cases := map[string]string{
		"/dev/sda1":                   "/dev/sda",
		"/dev/sda":                    "/dev/sda",
		"/dev/vda2":                   "/dev/vda",
		"/dev/xvda3":                  "/dev/xvda",
		"/dev/sdp1":                   "/dev/sdp",
		"/dev/nvme0n1p2":              "/dev/nvme0n1",
		"/dev/nvme0n1":                "/dev/nvme0n1",
		"/dev/mmcblk0p1":              "/dev/mmcblk0",
		"/dev/mmcblk0":                "/dev/mmcblk0",
		"/dev/md0p1":                  "/dev/md0",
		"/dev/mapper/vg-lv":           "/dev/mapper/vg-lv",
		"/dev/disk/by-uuid/1234-5678": "/dev/disk/by-uuid/1234-5678",
		"overlay":                     "overlay",
	}
	for in, want := range cases {
		if got := diskParent(in); got != want {
			t.Errorf("diskParent(%q) = %q, 想要 %q", in, got, want)
		}
	}
}

func TestParseDFOneDiskManyPartitions(t *testing.T) {
	// 一块 500G 的盘分了 / 与 /home；/var/lib/docker 是 / 的 bind mount（同设备同容量），
	// /tmp 是 tmpfs。卡片上应当只有「一块盘」，容量是两区之和，不能把 bind mount 再算一遍。
	df := `Filesystem     1024-blocks      Used Available Capacity Mounted on
/dev/sda1        104857600  52428800  52428800      50% /
/dev/sda2        314572800 104857600 209715200      33% /home
/dev/sda1        104857600  52428800  52428800      50% /var/lib/docker
tmpfs              3789824         0   3789824       0% /tmp
/dev/zram1           47960       552     43824       2% /var/log
`
	disks, n := parseDF(df)
	if n != 1 {
		t.Fatalf("盘数 = %d，想要 1（分区要折回整盘，bind mount 只算一次）", n)
	}
	d := disks[0]
	if d.Mount != "/" || d.Parts != 2 {
		t.Fatalf("显示名/分区数 = %q/%d，想要 //2", d.Mount, d.Parts)
	}
	wantTotal := int64(104857600+314572800) * 1024
	if d.Total != wantTotal {
		t.Fatalf("总容量 = %d，想要 %d", d.Total, wantTotal)
	}
	wantUsed := int64(52428800+104857600) * 1024
	if d.Used != wantUsed {
		t.Fatalf("已用 = %d，想要 %d", d.Used, wantUsed)
	}
}

func TestParseDFTwoDisks(t *testing.T) {
	df := `Filesystem     1024-blocks      Used Available Capacity Mounted on
/dev/mmcblk0p2   29360128   8388608  20971520      29% /
/dev/sda1      1953512444  10485760 1943026684       1% /vol1
`
	disks, n := parseDF(df)
	if n != 2 {
		t.Fatalf("盘数 = %d，想要 2", n)
	}
	if disks[0].Mount != "/" {
		t.Fatalf("首块应当是根分区，实得 %q", disks[0].Mount)
	}
}

func TestCardOSVer(t *testing.T) {
	cases := map[string]string{
		"Armbian 26.11.3 trixie":         "Armbian 26.11",
		"Debian GNU/Linux 12 (bookworm)": "Debian 12",
		"Ubuntu 24.04.1 LTS":             "Ubuntu 24.04",
		"CentOS Linux 7 (Core)":          "CentOS 7",
		"Alpine Linux v3.20":             "Alpine 3.20",
		"openSUSE Leap 15.6":             "openSUSE 15.6",
		"Red Hat Enterprise Linux 9":     "Red Hat 9",
		"Amazon Linux 2023":              "Amazon 2023",
		"iStoreOS 22.03.7":               "iStoreOS 22.03",
		"Arch Linux":                     "Arch",
		"":                               "",
	}
	for in, want := range cases {
		if got := cardOSVer(in); got != want {
			t.Errorf("cardOSVer(%q) = %q, 想要 %q", in, got, want)
		}
	}
}

func TestCardOSBrandFallsBackToLinux(t *testing.T) {
	cases := []struct{ kernel, id, like, name, want string }{
		{"Linux", "debian", "", "Debian GNU/Linux 12", "debian"},
		{"Linux", "debian", "", "Armbian 26.11.3 trixie", "armbian"},
		{"Linux", "", "", "iStoreOS 22.03.7", "openwrt"},
		{"Linux", "weirdos", "", "WeirdOS 1.0", "linux"},
		{"Linux", "", "", "", "linux"},
		{"Darwin", "", "", "", "macos"},
		{"Darwin", "macos", "", "macOS 15.1", "macos"},
	}
	for _, c := range cases {
		if got := cardOSBrand(c.kernel, c.id, c.like, c.name); got != c.want {
			t.Errorf("cardOSBrand(%q,%q,%q,%q) = %q, 想要 %q", c.kernel, c.id, c.like, c.name, got, c.want)
		}
	}
}
