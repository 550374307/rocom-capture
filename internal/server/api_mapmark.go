package server

import (
	"net/http"
	"strconv"
)

// 地图自定义标记查询(二开)。
//
//	GET /api/marks?account=UID:xxx&scene=10003
//
// 返回玩家在地图上标的点(含世界坐标)。自动跑图可直接用最近的那个当目标。

func (s *Server) handleMapMarks(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	if acc == "" {
		http.Error(w, "缺少 account", http.StatusBadRequest)
		return
	}
	scene := int32(0)
	if v := r.URL.Query().Get("scene"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			scene = int32(n)
		}
	}
	list, err := s.store.ListMapMarks(acc, scene)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if list == nil {
		writeJSON(w, []any{}) // 保证返回 [] 而不是 null
		return
	}
	writeJSON(w, list)
}

// handleScriptMarks 是脚本侧:返回标记并算出与玩家的距离(米)。
//
//	GET /api/script/marks?account=UID:xxx&near=1
func (s *Server) handleScriptMarks(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	list, err := s.store.ListMapMarks(acc, 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	s.posMu.Lock()
	pos := s.lastPos[acc]
	s.posMu.Unlock()

	type out struct {
		MarkID  int64   `json:"markId"`
		Name    string  `json:"name,omitempty"`
		X       int32   `json:"x"`
		Y       int32   `json:"y"`
		Z       int32   `json:"z,omitempty"`
		IsTrack bool    `json:"isTrack"`
		Scene   int32   `json:"sceneResId"`
		DistM   float64 `json:"distMeters,omitempty"`
	}
	res := make([]out, 0, len(list))
	px, py := toI32(pos["x"]), toI32(pos["y"])
	for _, m := range list {
		o := out{MarkID: m.MarkID, Name: m.Name, X: m.X, Y: m.Y, Z: m.Z,
			IsTrack: m.IsTrack, Scene: m.SceneResID}
		if pos != nil {
			dx, dy := int64(m.X-px), int64(m.Y-py)
			o.DistM = float64(isqrt(dx*dx+dy*dy)) / 100.0 // 厘米 -> 米
		}
		res = append(res, o)
	}
	writeJSON(w, res)
}
