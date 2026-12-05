package server

import (
	"net/http"
	"strconv"
)

// 采集点查询(二开新增)——给自动采矿脚本用。
//
// 数据来自抓包累积:采集物是场景实体,坐标只在进场景快照(0x014a)与 AOI 进入
// 通知(0x0414/0x0413)里下发,配置表(MEGAMAP_GATHERING_CONF)只有分类没有坐标。
// 因此这张表是「跑过的地方才知道」——跑得越多越全。

// handleScriptGathers 返回采集点,可按场景过滤并按距离排序。
//
//	GET /api/script/gathers?account=UID:xxx&scene=10003&limit=30&near=1
//
// scene 省略时用玩家当前场景;near=1 时按与玩家距离升序并返回 dist 字段。
func (s *Server) handleScriptGathers(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)

	scene := int32(0)
	if v := r.URL.Query().Get("scene"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			scene = int32(n)
		}
	}

	// 没指定场景则用玩家当前场景
	s.posMu.Lock()
	pos := s.lastPos[acc]
	s.posMu.Unlock()
	near := r.URL.Query().Get("near") == "1"
	if scene == 0 && pos != nil {
		scene = toI32(pos["sceneResId"])
	}

	list, err := s.store.ListGatherPoints(scene)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if list == nil {
		list = nil
	}

	// 按 cfg + 邻近坐标归并(同一采集点重进场景会换 actorId)
	type agg struct {
		SceneResID int32   `json:"sceneResId"`
		CfgID      int32   `json:"cfgId"`
		Name       string  `json:"name"`
		Item       string  `json:"item"`
		Quality    int32   `json:"quality"`
		Kind       string  `json:"kind,omitempty"`
		X          int32   `json:"x"`
		Y          int32   `json:"y"`
		Z          int32   `json:"z,omitempty"`
		U          float64 `json:"u"`
		V          float64 `json:"v"`
		Dist       int64   `json:"dist,omitempty"`
	}
	kindFilter := r.URL.Query().Get("kind")
	const mergeRadius int64 = 300 // 世界单位;同 cfg 且距离小于此视为同一点
	merged := make([]agg, 0, len(list))
	for _, p := range list {
		if kindFilter != "" && p.Kind != kindFilter {
			continue
		}
		dup := false
		for i := range merged {
			m := &merged[i]
			if m.CfgID != p.CfgID || m.SceneResID != p.SceneResID {
				continue
			}
			dx, dy := int64(m.X-p.X), int64(m.Y-p.Y)
			if isqrt(dx*dx+dy*dy) <= mergeRadius {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		pt := agg{
			SceneResID: p.SceneResID, CfgID: p.CfgID, Name: p.Name,
			Item: p.Item, Quality: p.Quality, Kind: p.Kind, X: p.X, Y: p.Y, Z: p.Z,
		}
		// 补底图归一化坐标: 前端画点直接用, 不必自己知道 ox/oy/side
		if u, v, ok := s.db.Project(uint32(p.SceneResID), p.X, p.Y); ok {
			pt.U, pt.V = u, v
		}
		merged = append(merged, pt)
	}

	if near && pos != nil {
		px, py := toI32(pos["x"]), toI32(pos["y"])
		for i := range merged {
			dx, dy := int64(merged[i].X-px), int64(merged[i].Y-py)
			merged[i].Dist = isqrt(dx*dx + dy*dy)
		}
		// 按距离升序
		for i := 1; i < len(merged); i++ {
			for j := i; j > 0 && merged[j].Dist < merged[j-1].Dist; j-- {
				merged[j], merged[j-1] = merged[j-1], merged[j]
			}
		}
	}

	if limit := toI32(mustQuery(r, "limit")); limit > 0 && int(limit) < len(merged) {
		merged = merged[:limit]
	}
	writeJSON(w, merged)
}

// handleGatherStats 返回采集点库的覆盖情况(哪些场景已有数据)。
//
//	GET /api/gather/stats
func (s *Server) handleGatherStats(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.CountGatherPoints()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	all, _ := s.store.ListGatherPoints(0)
	byScene := map[int32]int{}
	for _, p := range all {
		byScene[p.SceneResID]++
	}
	writeJSON(w, map[string]any{
		"total":   n,
		"byScene": byScene,
	})
}
