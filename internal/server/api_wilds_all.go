package server

// api_wilds_all.go 返回「AOI 内全部可捕捉野生精灵」(二开新增)。
//
// 与 /api/wildpets 的区别:
//   /api/wildpets      只返回 wildMatch 通过的稀有怪(异色/闪光/污染/嗓音极值),
//                      给实时地图标点用, 普通野怪看不到。
//   /api/script/wilds  返回全部 a.IsWildPet() 的实体, 带 cfgID/lv/坐标/精灵名,
//                      给自动捕捉选目标用。
//
// 数据由 pipeline.PushWildsAll 推送, 过期 90 秒自动清。

import (
	"net/http"
)

// SetWildsAll 缓存某账号最近的「全部野怪」列表(由消费管线在 observeWilds 后调用)。
func (s *Server) SetWildsAll(account string, list []map[string]any) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	s.lastWildsAll[account] = list
	s.posMu.Unlock()
}

// handleScriptWildsAll 处理 GET /api/script/wilds。
//
// 返回结构:
//
//	{"account":"...","pets":[{"id","cfgId","lv","x","y","z","species","ageMs"}]}
//
// ageMs 是「距最后一次见到它多少毫秒」—— 越大说明数据越旧, 可能已经走了。
func (s *Server) handleScriptWildsAll(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	s.posMu.Lock()
	v := s.lastWildsAll[acc]
	s.posMu.Unlock()
	if v == nil {
		v = []map[string]any{}
	}
	writeJSON(w, map[string]any{"account": acc, "pets": v, "count": len(v)})
}
