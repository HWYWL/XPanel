#!/usr/bin/env bash
# XPanel 安装：装二进制、unit、数据目录并启动。
# 用法：sudo ./scripts/install.sh [--listen 0.0.0.0:8686] [--bin dist/xpanel-linux-arm64]
set -euo pipefail

BIN=""
LISTEN="0.0.0.0:8686"
DATA="/var/lib/xpanel"
PREFIX="/usr/local"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bin) BIN="$2"; shift 2 ;;
    --listen) LISTEN="$2"; shift 2 ;;
    --data) DATA="$2"; shift 2 ;;
    --prefix) PREFIX="$2"; shift 2 ;;
    -h|--help) sed -n '2,4p' "$0"; exit 0 ;;
    *) echo "未知参数：$1" >&2; exit 2 ;;
  esac
done

[[ $EUID -eq 0 ]] || { echo "请用 sudo 运行（面板必须以 root 读写系统信息）" >&2; exit 1; }

if [[ -z "$BIN" ]]; then
  case "$(uname -m)" in
    x86_64|amd64) BIN="dist/xpanel-linux-amd64" ;;
    aarch64|arm64) BIN="dist/xpanel-linux-arm64" ;;
    *) echo "不认识的架构：$(uname -m)，用 --bin 指定" >&2; exit 1 ;;
  esac
fi
[[ -f "$BIN" ]] || { echo "找不到二进制 $BIN，先跑 make linux" >&2; exit 1; }

echo "==> 安装到 $PREFIX/bin/xpanel"
install -Dm755 "$BIN" "$PREFIX/bin/xpanel"

echo "==> 数据目录 $DATA（0700）"
install -d -m700 "$DATA"

UNIT_SRC="$(cd "$(dirname "$0")/.." && pwd)/systemd/xpanel.service"
UNIT_DST="/etc/systemd/system/xpanel.service"
if [[ -f "$UNIT_SRC" ]]; then
  echo "==> 写入 unit：$UNIT_DST"
  sed -e "s#/usr/local/bin/xpanel#$PREFIX/bin/xpanel#" \
      -e "s#0.0.0.0:8686#$LISTEN#" \
      -e "s#/var/lib/xpanel#$DATA#" \
      "$UNIT_SRC" > "$UNIT_DST"
  systemctl daemon-reload
  systemctl enable --now xpanel
  sleep 1
  systemctl --no-pager --lines=5 status xpanel || true
else
  echo "!! 没找到 unit 模板，跳过服务安装；可以直接跑 $PREFIX/bin/xpanel -listen $LISTEN -data $DATA"
fi

IP=$(hostname -I 2>/dev/null | awk '{print $1}')
PORT="${LISTEN##*:}"
echo
case "$LISTEN" in
  127.0.0.1:*|localhost:*)
    echo "完成。面板只监听本机（$LISTEN），按你的反代配置从 https://<你的域名> 访问。"
    echo "想先直接看看界面，可以临时用 ssh -L ${PORT}:127.0.0.1:${PORT} 隧道转发到本机浏览器。"
    ;;
  *)
    echo "完成。浏览器打开： http://${IP:-<服务器IP>}:${PORT}"
    ;;
esac
echo "首次访问会要求设置管理员账号密码（数据只存本机）。"
