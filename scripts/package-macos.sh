#!/usr/bin/env bash
# 把 dist/xpanel-darwin-<arch> 装进 XPanel.app，再打成 zip 与 dmg。
# 裸二进制在 macOS 上双击会开一个没有 Dock 图标、也没有菜单栏的「后台窗口」，
# 套上 .app 才像正常应用；dmg 是给用户拖进 Applications 用的。
#
#   ./scripts/package-macos.sh arm64            # 版本号取自 src/main.go
#   ./scripts/package-macos.sh amd64 1.1.0 2324c5a
#
# 必须在 macOS 上跑（zip / hdiutil 都是系统自带，不需要额外依赖）。
set -euo pipefail

ARCH="${1:?用法: package-macos.sh <arm64|amd64> [版本] [构建号]}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# 不用 grep -P：macOS 自带的是 BSD grep，没有 PCRE 支持
VER="${2:-$(sed -n 's/^[[:space:]]*version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/src/main.go" | head -1)}"
BUILD="${3:-$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo local)}"

case "$ARCH" in
  arm64|amd64) ;;
  *) echo "不支持的架构：${ARCH}（只做 arm64 / amd64）" >&2; exit 2 ;;
esac

BIN="$ROOT/dist/xpanel-darwin-$ARCH"
[[ -f "$BIN" ]] || { echo "找不到 $BIN，先跑 make dist-darwin-$ARCH" >&2; exit 1; }

OUT="$ROOT/dist"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

APP="$WORK/XPanel.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
install -m755 "$BIN" "$APP/Contents/MacOS/XPanel"

cat > "$APP/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>XPanel</string>
	<key>CFBundleDisplayName</key>
	<string>XPanel</string>
	<key>CFBundleIdentifier</key>
	<string>com.hwywl.xpanel</string>
	<key>CFBundleExecutable</key>
	<string>XPanel</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>${VER}</string>
	<key>CFBundleVersion</key>
	<string>${VER}</string>
	<key>CFBundleInfoDictionaryVersion</key>
	<string>6.0</string>
	<key>LSMinimumSystemVersion</key>
	<string>10.15</string>
	<key>NSHighResolutionCapable</key>
	<true/>
	<key>NSPrincipalClass</key>
	<string>NSApplication</string>
</dict>
</plist>
EOF
chmod 644 "$APP/Contents/Info.plist"

ZIP="$OUT/xpanel-${VER}-macos-${ARCH}.app.zip"
DMG="$OUT/xpanel-${VER}-macos-${ARCH}.dmg"

(cd "$WORK" && zip -qry "$ZIP" XPanel.app)
rm -f "$DMG"
hdiutil create -quiet -volname "XPanel" -srcfolder "$APP" -ov -format UDZO "$DMG"

echo
echo "==> 产物（${VER} / ${BUILD} / darwin-${ARCH}）"
ls -lh "$ZIP" "$DMG"
exit 0
