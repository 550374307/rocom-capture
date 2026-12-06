package server

import (
	"net/http"
)

// 阻挡点查询(2026-12-06 接入)。
//
// 屏障(墙/围栏/崖壁)无法离线预计算 —— UE 的碰撞是运行时 LineTrace, 只存在于
// 客户端进程内。可行的办法是**撞上去**: 客户端被挡住时, 摇杆还在推但位置不变,
// 服务端据此判定「此路不通」并记录坐标(见 internal/pipeline/block.go)。
//
//	GET /api/terrain/blocked?account=UID:xxx
//	  → {account, points:[{x,y,z,atMs}]}

// handleTerrainBlocked 返回该账号已知的阻挡点。
func (s *Server) handleTerrainBlocked(w http.ResponseWriter, r *http.Request) {
	acc := r.URL.Query().Get("account")
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "account 必填")
		return
	}
	pts := s.BlockedPoints(acc)
	if pts == nil {
		pts = []blockedPointRec{}
	}
	writeJSON(w, map[string]any{"account": acc, "points": pts})
}