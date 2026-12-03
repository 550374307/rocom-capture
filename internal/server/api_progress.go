package server

import "net/http"

// 账号进度接口（二开）。
//
//	GET /api/script/progress?account=UID:xxx
//
// 返回该账号在地图上能用来判断「做过没有」的全部集合：
//   items    背包物品名（采集物）
//   pets     已捕捉物种（精灵生态）
//   stars    已收集的眠枭之星 refresh_id
//   seeds    已使用的稀兽花种 cfg_id
//   explore  区域探索进度 npc_id -> [got, total]
//   battles  战斗次数
func (s *Server) handleProgress(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	if acc == "" {
		http.Error(w, "缺少 account", http.StatusBadRequest)
		return
	}
	d, err := s.store.LoadProgress(acc)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{
		"account": acc,
		"items":   d.Items,
		"pets":    d.Pets,
		"stars":   d.Stars,
		"seeds":   d.Seeds,
		"explore": d.Explore,
		"battles": d.Battles,
		"counts": map[string]int{
			"items": len(d.Items), "pets": len(d.Pets),
			"stars": len(d.Stars), "seeds": len(d.Seeds),
		},
	})
}

// handleProgressCheck 单点判定（前端按需查询，避免一次拉全部）。
//
//	GET /api/script/progress/check?account=&kind=gather&name=黑晶琉璃
func (s *Server) handleProgressCheck(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	q := r.URL.Query()
	kind, name := q.Get("kind"), q.Get("name")
	if acc == "" || name == "" {
		http.Error(w, "缺少参数", http.StatusBadRequest)
		return
	}
	var done bool
	switch kind {
	case "gather":
		done = s.store.HasBagItem(acc, name)
	case "pet":
		done = s.store.HasPet(acc, name)
	default:
		http.Error(w, "未知 kind", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"kind": kind, "name": name, "done": done})
}
