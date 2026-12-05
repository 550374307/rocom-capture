package server

// api_script_teleport.go 暴露最近一次世界地图传送请求的结果(二开新增)。
//
// 设计动机(YG 2026-12-05): 传送失败时区分不了两种情况--
//   (a) 服务端拒绝(ret_code != 0, 例如战斗中/条件不满足)
//   (b) 客户端点歪了(根本没发出 0x01d7 请求, 或点的是空地)
//
// 只读、无副作用。

import (
	"net/http"
	"time"

	"github.com/whoisnian/rocom-capture/internal/scene"
)

type scriptTeleportResult struct {
	Account string `json:"account"`
	Seen    bool   `json:"seen"`
	Reason  string `json:"reason,omitempty"`

	Opcode   uint32 `json:"opcode,omitempty"`
	RetCode  int64  `json:"retCode"`
	OK       bool   `json:"ok"`
	BodyLen  int    `json:"bodyLen,omitempty"`
	AgeMs    int64  `json:"ageMs,omitempty"`
	SeenAtMs int64  `json:"seenAtMs,omitempty"`
}

func (s *Server) handleScriptTeleportResult(w http.ResponseWriter, r *http.Request) {
	acc := r.URL.Query().Get("account")
	if acc == "" {
		writeJSON(w, map[string]any{"error": "account required"})
		return
	}
	s.posMu.Lock()
	rec := s.lastTeleportRsp[acc]
	s.posMu.Unlock()
	if rec == nil {
		writeJSON(w, scriptTeleportResult{
			Account: acc, Seen: false,
			Reason: "尚未收到 0x01d8 WORLD_MAP_TELEPORT_RSP",
		})
		return
	}
	writeJSON(w, scriptTeleportResult{
		Account: acc, Seen: true, Opcode: scene.OpWorldMapTeleportRsp,
		RetCode: rec.RetCode, OK: rec.OK, BodyLen: rec.BodyLen,
		SeenAtMs: rec.At.UnixMilli(),
		AgeMs:    time.Since(rec.At).Milliseconds(),
	})
}
