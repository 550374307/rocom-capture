package server

// api_script_gather_events.go 暴露最近的采集动作记录(二开新增)。
//
// 抓包实证(2026-12-05 实测一次黄石榴石采集):
//   0x15b7 c2s len=24   (采集请求)
//   0x15b8 s2c len=22   (采集响应)
// 一次采集 = 1 对 0x15b7/0x15b8; 采集后 0x0414 出现大量实体变更。
//
// 只读、无副作用。

import (
	"net/http"
	"time"
)

// GatherEventView 是给脚本看的采集事件。
type GatherEventView struct {
	Opcode  uint32 `json:"opcode"`
	Dir     string `json:"dir"`
	BodyLen int    `json:"bodyLen"`
	Hex     string `json:"hex,omitempty"`
	AtMs    int64  `json:"atMs"`
	AgeMs   int64  `json:"ageMs,omitempty"`
}

func (s *Server) handleScriptGatherEvents(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	s.posMu.Lock()
	src := append([]GatherEventView(nil), s.lastGatherEvents[acc]...)
	s.posMu.Unlock()
	now := time.Now().UnixMilli()
	for i := range src {
		src[i].AgeMs = now - src[i].AtMs
	}
	writeJSON(w, map[string]any{
		"account": acc,
		"count":   len(src),
		"events":  src,
	})
}
