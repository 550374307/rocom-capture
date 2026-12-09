package server

// 通用 opcode 载荷转储接口。
//
// 2026-12-09。为了解决「协议里只有 gid，怎么知道当前出战精灵是第几只」。
//
//	GET /api/debug/packet?op=0x18ba&n=5
//	  op: opcode（十六进制，可带 0x）
//	  n:  最近 N 条（默认 5，最大 50）
//	  dir: c2s | s2c | both（默认 both）
//
// 返回最近命中的原始 AppBody（已解密），hex 编码。
//
// 与 pipeline/dump.go 的区别：
//   · dump.go 写文件（ROCOM_DUMP_OPS 环境变量，需重启）
//   · 本接口走内存环形缓冲（最近 512 条），随时可查，不需重启

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/whoisnian/rocom-parse/capture"
)

const pktRingSize = 512

type pktRec struct {
	Opcode  uint16
	Dir     string // c2s | s2c
	Body    []byte
	AtMs    int64
}

var (
	pktMu   sync.Mutex
	pktRing [pktRingSize]pktRec
	pktPos  int
	pktCnt  int
	pktSeen map[uint16]bool
)

// NotePacket 由 pipeline 在每个包到达时调用（只记录登记过的 opcode）。
//
// 默认不记录任何包（避免内存和 CPU 浪费）。要记录某 opcode，
// 调用 WatchOpcode 登记。
func NotePacket(m capture.Message) {
	pktMu.Lock()
	defer pktMu.Unlock()
	if pktSeen == nil {
		return
	}
	if !pktSeen[uint16(m.Opcode)] {
		return
	}
	dir := "c2s"
	if m.Direction == 1 {
		dir = "s2c"
	}
	body := make([]byte, len(m.AppBody))
	copy(body, m.AppBody)
	pktRing[pktPos] = pktRec{
		Opcode: uint16(m.Opcode),
		Dir:    dir,
		Body:   body,
		AtMs:   m.Time.UnixMilli(),
	}
	pktPos = (pktPos + 1) % pktRingSize
	if pktCnt < pktRingSize {
		pktCnt++
	}
}

// WatchOpcode 登记要记录的 opcode。
func WatchOpcode(op uint16) {
	pktMu.Lock()
	defer pktMu.Unlock()
	if pktSeen == nil {
		pktSeen = map[uint16]bool{}
	}
	pktSeen[op] = true
}

func (s *Server) handleDebugPacket(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opStr := strings.TrimSpace(q.Get("op"))
	opStr = strings.TrimPrefix(strings.TrimPrefix(opStr, "0x"), "0X")
	op64, err := strconv.ParseUint(opStr, 16, 16)
	if err != nil {
		w.WriteHeader(400)
		writeJSON(w, map[string]any{"err": "bad op: " + q.Get("op")})
		return
	}
	op := uint16(op64)
	WatchOpcode(op)

	n := 5
	if v := q.Get("n"); v != "" {
		if x, e := strconv.Atoi(v); e == nil {
			n = x
		}
	}
	if n < 1 {
		n = 1
	}
	if n > 50 {
		n = 50
	}
	dirWant := q.Get("dir")
	if dirWant == "" {
		dirWant = "both"
	}

	pktMu.Lock()
	out := make([]map[string]any, 0, n)
	// 从最新往回扫
	for i := 1; i <= pktCnt && len(out) < n; i++ {
		idx := (pktPos - i + pktRingSize) % pktRingSize
		rec := pktRing[idx]
		if rec.Opcode != op {
			continue
		}
		if dirWant != "both" && rec.Dir != dirWant {
			continue
		}
		out = append(out, map[string]any{
			"op":   fmt.Sprintf("0x%04x", rec.Opcode),
			"dir":  rec.Dir,
			"len":  len(rec.Body),
			"hex":  hex.EncodeToString(rec.Body),
			"atMs": rec.AtMs,
		})
	}
	total := pktCnt
	pktMu.Unlock()

	writeJSON(w, map[string]any{
		"op":    fmt.Sprintf("0x%04x", op),
		"count": len(out),
		"buf":   total,
		"items": out,
	})
}
