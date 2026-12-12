#!/usr/bin/env bash
# 卸载 XPanel。默认保留数据目录（账号、设置、SSH 主机簿），加 --purge 一并删除。
set -euo pipefail
PURGE=0
[[ "${1:-}" == "--purge" ]] && PURGE=1
[[ $EUID -eq 0 ]] || { echo "请用 sudo 运行" >&2; exit 1; }

systemctl disable --now xpanel 2>/dev/null || true
rm -f /etc/systemd/system/xpanel.service
systemctl daemon-reload 2>/dev/null || true
rm -f /usr/local/bin/xpanel

if [[ $PURGE -eq 1 ]]; then
  echo "==> 删除数据目录 /var/lib/xpanel（含账号与 SSH 主机簿）"
  rm -rf /var/lib/xpanel
else
  echo "数据保留在 /var/lib/xpanel；要一起删就加 --purge"
fi
echo "已卸载。"
