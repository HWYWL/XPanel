#!/usr/bin/env bash
# 把 dist/xpanel-linux-<arch> 打成两个主流发行版包：deb（Debian/Ubuntu）与 rpm（RHEL/Fedora/openSUSE）。
#
#   ./scripts/package-linux.sh amd64            # 版本号取自 src/main.go
#   ./scripts/package-linux.sh arm64 1.1.0 2324c5a
#   ./scripts/package-linux.sh amd64 1.1.0 2324c5a rpm   # 只打 rpm（deb/rpm/both）
#
# 依赖：dpkg-deb（Debian 系自带）、rpmbuild（apt install rpm / dnf install rpm-build）
set -euo pipefail

ARCH="${1:?用法: package-linux.sh <amd64|arm64> [版本] [构建号] [deb|rpm|both]}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

VER="${2:-$(grep -oP '^\s*version\s*=\s*"\K[^"]+' "$ROOT/src/main.go" | head -1)}"
BUILD="${3:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo local)}"
MODE="${4:-both}"

case "$ARCH" in
  amd64) DEB_ARCH=amd64; RPM_ARCH=x86_64 ;;
  arm64) DEB_ARCH=arm64; RPM_ARCH=aarch64 ;;
  *) echo "不支持的架构：${ARCH}（只做 amd64 / arm64）" >&2; exit 2 ;;
esac

BIN="$ROOT/dist/xpanel-linux-$ARCH"
[[ -f "$BIN" ]] || { echo "找不到 $BIN，先跑 make dist-linux-$ARCH" >&2; exit 1; }

OUT="$ROOT/dist"
STAGE="$(mktemp -d)"
trap 'rm -rf "$STAGE"' EXIT

# 包里的 unit 用 /usr/bin/xpanel，跟 install.sh 的 /usr/local/bin 区分开：
# 走包管理器的由包自己维护 unit，手工部署的继续用脚本那套，互不打架。
install -Dm755 "$BIN" "$STAGE/usr/bin/xpanel"
mkdir -p "$STAGE/usr/lib/systemd/system" "$STAGE/usr/share/doc/xpanel"
sed -e 's#/usr/local/bin/xpanel#/usr/bin/xpanel#' \
    "$ROOT/systemd/xpanel.service" > "$STAGE/usr/lib/systemd/system/xpanel.service"
chmod 644 "$STAGE/usr/lib/systemd/system/xpanel.service"
install -m644 "$ROOT/README.md" "$STAGE/usr/share/doc/xpanel/README.md"
install -m644 "$ROOT/LICENSE"   "$STAGE/usr/share/doc/xpanel/LICENSE"

SIZE_KB=$(( $(stat -c %s "$BIN") / 1024 + 1 ))

# ---------------- deb ----------------
build_deb() {
  local d="$STAGE/deb"
  rm -rf "$d"; mkdir -p "$d/DEBIAN"
  cp -a "$STAGE/usr" "$d/"

  cat > "$d/DEBIAN/control" <<EOF
Package: xpanel
Version: $VER
Architecture: $DEB_ARCH
Maintainer: HWYWL <HWYWL@users.noreply.github.com>
Installed-Size: $SIZE_KB
Section: admin
Priority: optional
Homepage: https://github.com/HWYWL/XPanel
Recommends: smartmontools
Description: Single-binary Linux server panel
 System overview, checkup, hardware, disks, Docker, network, services,
 security, cleanup, disk usage and a web SSH terminal in one binary.
 The frontend is embedded (go:embed), so it runs offline with no runtime
 and no extra files. Needs root to read SMART, systemd, docker and /proc.
EOF

  cat > "$d/DEBIAN/postinst" <<'EOF'
#!/bin/sh
set -e
mkdir -p /var/lib/xpanel
chmod 700 /var/lib/xpanel
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
  systemctl enable xpanel.service >/dev/null 2>&1 || true
  systemctl restart xpanel.service >/dev/null 2>&1 || true
fi
echo "XPanel 已安装：http://<本机IP>:8686（首次访问设置管理员账号）"
exit 0
EOF

  cat > "$d/DEBIAN/prerm" <<'EOF'
#!/bin/sh
set -e
if [ "$1" = "remove" ] || [ "$1" = "purge" ] || [ "$1" = "deconfigure" ]; then
  if command -v systemctl >/dev/null 2>&1; then
    systemctl stop xpanel.service >/dev/null 2>&1 || true
    systemctl disable xpanel.service >/dev/null 2>&1 || true
  fi
fi
exit 0
EOF

  cat > "$d/DEBIAN/postrm" <<'EOF'
#!/bin/sh
set -e
if command -v systemctl >/dev/null 2>&1; then
  systemctl daemon-reload >/dev/null 2>&1 || true
fi
exit 0
EOF

  chmod 755 "$d/DEBIAN/postinst" "$d/DEBIAN/prerm" "$d/DEBIAN/postrm"
  chmod 644 "$d/DEBIAN/control"

  local out="$OUT/xpanel_${VER}_${DEB_ARCH}.deb"
  dpkg-deb --root-owner-group -Zxz --build "$d" "$out" >/dev/null
  echo "$out"
}

# ---------------- rpm ----------------
build_rpm() {
  if ! command -v rpmbuild >/dev/null 2>&1; then
    echo "!! 没有 rpmbuild，跳过 rpm（Debian/Ubuntu: apt install rpm）" >&2
    return 0
  fi
  local top="$STAGE/rpm"
  mkdir -p "$top"/{BUILD,RPMS,SOURCES,SPECS,BUILDROOT}

  cat > "$top/SPECS/xpanel.spec" <<EOF
# 二进制是 Go 静态编译产物（已 -s -w）：不让 brp 再插 build-id 软链，
# 也跳过 brp 的 strip —— 交叉打包 arm64 时宿主机的 strip 认不出 ARM 二进制，只会刷警告。
%define _build_id_links none
%define __spec_install_post %{nil}
%define __os_install_post %{nil}

Name:           xpanel
Version:        $VER
Release:        1
Summary:        Single-binary Linux server panel
License:        MIT
URL:            https://github.com/HWYWL/XPanel
AutoReqProv:    no

%description
System overview, checkup, hardware, disks, Docker, network, services,
security, cleanup, disk usage and a web SSH terminal in one binary.
The frontend is embedded (go:embed), so it runs offline with no runtime
and no extra files. Needs root to read SMART, systemd, docker and /proc.

%install
mkdir -p %{buildroot}/usr/bin
mkdir -p %{buildroot}/usr/lib/systemd/system
mkdir -p %{buildroot}/usr/share/doc/xpanel
install -m755 "$BIN" %{buildroot}/usr/bin/xpanel
install -m644 "$STAGE/usr/lib/systemd/system/xpanel.service" %{buildroot}/usr/lib/systemd/system/xpanel.service
install -m644 "$ROOT/README.md" %{buildroot}/usr/share/doc/xpanel/README.md
install -m644 "$ROOT/LICENSE" %{buildroot}/usr/share/doc/xpanel/LICENSE

%post
mkdir -p /var/lib/xpanel && chmod 700 /var/lib/xpanel
systemctl daemon-reload >/dev/null 2>&1 || :
systemctl enable xpanel.service >/dev/null 2>&1 || :
systemctl restart xpanel.service >/dev/null 2>&1 || :

%preun
if [ "\$1" = 0 ]; then
  systemctl stop xpanel.service >/dev/null 2>&1 || :
  systemctl disable xpanel.service >/dev/null 2>&1 || :
fi

%postun
systemctl daemon-reload >/dev/null 2>&1 || :

%files
/usr/bin/xpanel
/usr/lib/systemd/system/xpanel.service
/usr/share/doc/xpanel/README.md
/usr/share/doc/xpanel/LICENSE
EOF

  rpmbuild -bb --quiet \
    --target "$RPM_ARCH" \
    --define "_topdir $top" \
    "$top/SPECS/xpanel.spec" >/dev/null

  local built out
  built=$(find "$top/RPMS" -name '*.rpm' | head -1)
  [[ -n "$built" ]] || { echo "!! rpmbuild 没产出 rpm" >&2; return 1; }
  out="$OUT/xpanel-${VER}-1.${RPM_ARCH}.rpm"
  cp "$built" "$out"
  echo "$out"
}

case "${MODE}" in
  deb|rpm|both) ;;
  *) echo "第三个参数只能是 deb / rpm / both，收到：${MODE}" >&2; exit 2 ;;
esac

deb_path=""
rpm_path=""
[[ "$MODE" = "deb" || "$MODE" = "both" ]] && deb_path=$(build_deb)
[[ "$MODE" = "rpm" || "$MODE" = "both" ]] && rpm_path=$(build_rpm || true)

echo
echo "==> 产物（${VER} / ${BUILD} / ${DEB_ARCH}）"
[[ -n "$deb_path" ]] && ls -lh "$deb_path"
[[ -n "$rpm_path" ]] && ls -lh "$rpm_path"
exit 0
