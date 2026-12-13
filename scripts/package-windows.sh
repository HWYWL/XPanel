#!/usr/bin/env bash
# 把 dist/xpanel-windows-<arch>.exe 打成 per-user 安装包（NSIS）。
# 只打包不编译：先 make dist-windows-<arch>，再跑这个。
#
#   scripts/package-windows.sh <amd64|arm64> [ver] [build]
#
# 产物：dist/xpanel-<ver>-windows-<arch>-setup.exe
# 装到 %LOCALAPPDATA%\Programs\XPanel，不需要管理员权限（没有 UAC 弹窗）。
# makensis 位置：$NSIS_DIR 优先，其次 PATH，再试 "C:\Program Files (x86)\NSIS"。

set -euo pipefail

ARCH="${1:?用法: package-windows.sh <amd64|arm64> [ver] [build]}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

case "${ARCH}" in
  amd64 | arm64) ;;
  *)
    echo "不支持的架构：${ARCH}（只做 amd64 / arm64）" >&2
    exit 1
    ;;
esac

# 版本号：显式传参优先，否则从 src/main.go 的 version 常量里抠
VER="${2:-}"
if [ -z "${VER}" ]; then
  VER="$(sed -n 's/^[[:space:]]*version[[:space:]]*=[[:space:]]*"\([^"]*\)".*/\1/p' "${ROOT}/src/main.go" | head -1)"
fi
BUILD="${3:-local}"

# VIProductVersion 必须是四段纯数字
case "${VER}" in
  *.*.*.*) VER4="${VER}" ;;
  *.*.*) VER4="${VER}.0" ;;
  *.*) VER4="${VER}.0.0" ;;
  *) VER4="${VER}.0.0.0" ;;
esac

SRC="${ROOT}/dist/xpanel-windows-${ARCH}.exe"
if [ ! -f "${SRC}" ]; then
  echo "缺少 ${SRC}，先跑 make dist-windows-${ARCH}" >&2
  exit 1
fi

OUT="${ROOT}/dist/xpanel-${VER}-windows-${ARCH}-setup.exe"
NSI="${ROOT}/packaging/windows/xpanel.nsi"
ICON="${ROOT}/packaging/windows/xpanel.ico"

MAKENSIS=""
if [ -n "${NSIS_DIR:-}" ] && [ -x "${NSIS_DIR}/makensis.exe" ]; then
  MAKENSIS="${NSIS_DIR}/makensis.exe"
elif command -v makensis >/dev/null 2>&1; then
  MAKENSIS="$(command -v makensis)"
elif [ -x "/c/Program Files (x86)/NSIS/makensis.exe" ]; then
  MAKENSIS="/c/Program Files (x86)/NSIS/makensis.exe"
elif [ -x "/c/Program Files/NSIS/makensis.exe" ]; then
  MAKENSIS="/c/Program Files/NSIS/makensis.exe"
else
  echo "找不到 makensis：装 NSIS（choco install nsis），或设 NSIS_DIR 指向解压目录" >&2
  exit 1
fi

# makensis 只认 Windows 路径
winpath() {
  if command -v cygpath >/dev/null 2>&1; then
    cygpath -w "$1"
  else
    printf '%s' "$1"
  fi
}

echo "==> 打包 windows-${ARCH} 安装包（${VER} / ${BUILD}）"
echo "    makensis: ${MAKENSIS}"

# 参数里全是 /D... 这种形式的话，MSYS 会当成路径去转换，一律关掉
export MSYS2_ARG_CONV_EXCL="*"
rm -f "${OUT}"
# -INPUTCHARSET UTF8：.nsi 是 UTF-8 且没有 BOM，不声明的话 makensis 3.10 直接报
# "Bad text encoding"（它默认按 ANSI 读脚本）
"${MAKENSIS}" -V2 -INPUTCHARSET UTF8 \
  -DVER="${VER}" \
  -DVER4="${VER4}" \
  -DARCH="${ARCH}" \
  -DSRC="$(winpath "${SRC}")" \
  -DOUT="$(winpath "${OUT}")" \
  -DICON="$(winpath "${ICON}")" \
  "$(winpath "${NSI}")"

[ -f "${OUT}" ] || {
  echo "makensis 没报错但没产出 ${OUT}" >&2
  exit 1
}

echo "==> 产物（${VER} / ${BUILD} / windows-${ARCH}）"
ls -lh "${OUT}"
