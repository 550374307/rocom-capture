#!/bin/bash
# 全量抓包保存(二开):旁路抓 8195 游戏流量存 pcap,供离线回放分析。
#
# 与 rocom-capture 服务并行(两者都是 AF_PACKET 旁路,互不影响)。
# 轮转:每 300s 或 200MB 切一份,命名 rocom-YYYYMMDD-HHMMSS.pcap00
#       (与历史惯例一致,rocom-capture -pcap 'rocom-*.pcap00' 通配连读回放)。
# 清理:由 pcap-cleanup.sh 定时删最旧文件,保证不塞满磁盘。
#
# 用法(需 root):
#   sudo install -m755 scripts/capture.sh /usr/local/bin/rocom-capture-pcap
#   sudo systemctl enable --now rocom-pcap
#
# 环境变量:
#   IFACE  抓包网卡(默认 eth0)
#   PORT   游戏服务器端口(默认 8195)
#   OUT    输出目录(默认 /opt/rocom/pcap)
#   ROTATE_SEC / ROTATE_MB  轮转间隔(默认 300s / 200MB)

set -eu

IFACE="${IFACE:-eth0}"
PORT="${PORT:-8195}"
OUT="${OUT:-/opt/rocom/pcap}"
ROTATE_SEC="${ROTATE_SEC:-300}"
ROTATE_MB="${ROTATE_MB:-200}"

mkdir -p "$OUT"

# -Z root:不让 tcpdump 降权到 tcpdump 用户(否则写不进 root 拥有的 OUT)。
exec tcpdump -Z root -i "$IFACE" -n -s 0 \
  -w "$OUT/rocom-%Y%m%d-%H%M%S.pcap00" \
  -G "$ROTATE_SEC" -C "$ROTATE_MB" \
  "tcp port $PORT"
