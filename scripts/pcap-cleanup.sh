#!/bin/bash
# pcap 磁盘清理(二开):占用超限时删最旧文件,保证不会把盘塞满。
#
# 用法:
#   sudo install -m755 scripts/pcap-cleanup.sh /usr/local/bin/rocom-pcap-cleanup
#   sudo systemctl enable --now rocom-pcap-cleanup.timer
#
# 环境变量:
#   OUT       输出目录(默认 /opt/rocom/pcap)
#   LIMIT_MB  磁盘占用上限(默认 20480 = 20GB)

set -u

OUT="${OUT:-/opt/rocom/pcap}"
LIMIT_MB="${LIMIT_MB:-20480}"

used=$(du -sm "$OUT" 2>/dev/null | cut -f1)
if [ -z "$used" ] || [ "$used" -le "$LIMIT_MB" ]; then
  exit 0
fi

# 按修改时间从旧到新删,直到低于上限。
find "$OUT" -name '*.pcap00' -printf '%T@ %p\n' | sort -n | while read -r t f; do
  cur=$(du -sm "$OUT" 2>/dev/null | cut -f1)
  if [ -z "$cur" ] || [ "$cur" -le "$LIMIT_MB" ]; then
    break
  fi
  rm -f "$f"
done
