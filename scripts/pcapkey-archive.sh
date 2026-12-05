#!/bin/bash
# pcap 密钥归档(二开):定期扫描 pcap 目录,为每份抓包生成同名 .keys.json,
# 并产出全局密钥索引与时间线索引。与 rocom-capture 完全无关 —— 密钥直接从 pcap 提取。
#
# 为什么必须独立:rocom-capture 的 KeyStore 把密钥存进自己的 rocom.db 且受 24h TTL
# 限制,而全量 pcap 是 tcpdump 独立抓的,两者没有关联键。等要回放几天前的抓包时,
# 密钥早已被删 —— 那份 pcap 永远解不出来。本脚本让密钥与 pcap 永久配对。
#
# 回放时这样用:
#   rocom-capture -keys /opt/rocom/keys/global.json -pcap <第一份> <其余...>
# 或直接给单个 sidecar:
#   rocom-capture -keys a.pcap00.keys.json -pcap a.pcap00
#
# 用法(需 root):
#   sudo install -m755 scripts/pcapkey-archive.sh /opt/rocom/pcapkey-archive.sh
#   sudo systemctl enable --now rocom-keyarchive.timer
set -eu

DIR="${DIR:-/opt/rocom/pcap}"
OUTDIR="${OUTDIR:-/opt/rocom/keys}"
PORT="${PORT:-8195}"
BIN="${BIN:-/opt/rocom/pcapkey}"

mkdir -p "$OUTDIR"
chmod 700 "$OUTDIR" 2>/dev/null || true
[ -x "$BIN" ] || { echo "找不到 $BIN(先 go build ./cmd/pcapkey,见 rocom-parse)" >&2; exit 1; }

# 只处理还没有 sidecar 的 pcap(增量),避免每次全量重扫。
# sidecar 里 hasHandshake=false 且 activeAtStart 非空的,已经是完整信息,不必重扫。
while IFS= read -r -d '' f; do
  [ -e "$f.keys.json" ] && continue
  "$BIN" -pcap "$f" -port "$PORT" -q || echo "扫描失败: $f" >&2
done < <(find "$DIR" -maxdepth 1 -name '*.pcap00' -print0)

# 汇总:全局密钥索引 + 时间线(哪份 pcap 覆盖哪些连接)
"$BIN" -merge -pcap "$DIR" -out "$OUTDIR/global.json"
"$BIN" -pcap "$DIR" -timeline "$OUTDIR/timeline.json" >/dev/null

chmod 600 "$OUTDIR"/*.json 2>/dev/null || true
