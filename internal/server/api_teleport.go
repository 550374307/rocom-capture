package server

import (
	"net/http"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

// 传送网络（二开）。
//
// 玩家打开地图时，服务器下发 0x01df 世界地图入口（含已解锁的传送点坐标）。
// 抓下来存内存，用于「先传送到采集点附近，再走过去」的路线规划。

// SetTeleports 更新某账号的已解锁传送点。
func (s *Server) SetTeleports(account string, tps []scene.TeleportEntry) {
	if account == "" || len(tps) == 0 {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastTeleports == nil {
		s.lastTeleports = map[string][]scene.TeleportEntry{}
	}
	s.lastTeleports[account] = tps
	// 落库:内存只用于快速查询,重启后从表里恢复
	rows := make([]store.TeleportRow, 0, len(tps))
	for _, t := range tps {
		rows = append(rows, store.TeleportRow{CfgID: t.CfgID, NpcID: t.NpcID, X: t.X, Y: t.Y, Z: t.Z})
	}
	_ = s.store.SaveTeleports(account, rows)
}

// scriptTeleport 是给脚本的传送点视图。
type scriptTeleport struct {
	CfgID int32   `json:"cfgId"`
	NpcID int32   `json:"npcId,omitempty"`
	X     int32   `json:"x"`
	Y     int32   `json:"y"`
	Z     int32   `json:"z,omitempty"`
	U     float64 `json:"u,omitempty"`
	V     float64 `json:"v,omitempty"`
	DistM float64 `json:"distMeters,omitempty"`
}

// handleScriptTeleports 返回已解锁的传送点。
//
//	GET /api/script/teleports?account=UID:xxx
//
// 带 ?near=1 时按距玩家距离升序排，并带 distMeters。
func (s *Server) handleScriptTeleports(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	s.posMu.Lock()
	tps := s.lastTeleports[acc]
	pos := s.lastPos[acc]
	s.posMu.Unlock()

	if tps == nil {
		// 内存没有(服务刚重启):从库里恢复,避免每次重启都要玩家重新传送
		if rows, err := s.store.LoadTeleports(acc); err == nil && len(rows) > 0 {
			tps = make([]scene.TeleportEntry, 0, len(rows))
			for _, r := range rows {
				tps = append(tps, scene.TeleportEntry{CfgID: r.CfgID, NpcID: r.NpcID, X: r.X, Y: r.Y, Z: r.Z})
			}
			s.posMu.Lock()
			if s.lastTeleports == nil {
				s.lastTeleports = map[string][]scene.TeleportEntry{}
			}
			s.lastTeleports[acc] = tps
			s.posMu.Unlock()
		}
	}
	if tps == nil {
		writeJSON(w, []any{})
		return
	}

	near := r.URL.Query().Get("near") != ""
	px, py := int32(0), int32(0)
	if pos != nil {
		px = toI32(pos["x"])
		py = toI32(pos["y"])
	}

	out := make([]scriptTeleport, 0, len(tps))
	for _, t := range tps {
		st := scriptTeleport{CfgID: t.CfgID, NpcID: t.NpcID, X: t.X, Y: t.Y, Z: t.Z}
		if u, v, ok := s.db.Project(10003, t.X, t.Y); ok {
			st.U, st.V = u, v
		}
		if pos != nil {
			dx, dy := int64(t.X-px), int64(t.Y-py)
			st.DistM = float64(isqrt(dx*dx+dy*dy)) / 100.0
		}
		out = append(out, st)
	}
	if near {
		for i := 1; i < len(out); i++ {
			for j := i; j > 0 && out[j].DistM < out[j-1].DistM; j-- {
				out[j], out[j-1] = out[j-1], out[j]
			}
		}
	}
	writeJSON(w, out)
}
