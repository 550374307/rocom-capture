package server

import (
	"net/http"
	"sort"
)

// 采集实体查询（二开）——ROI 预检的数据源。
//
// gather_point 表存的是**抓包得到的真实场景实体**（无花果树/可可果树/矿脉…），
// 带世界坐标与 actor_id。跑图时「走到点位前先查这里有没有实体」，
// 没有就说明已被采走或本就不刷新，直接跳过，省时间。
//
// 注意与 /api/script/gathers 的区别：
//   /api/script/gathers  返回的是**守护地入口**等传送类标记（配置数据）
//   /api/script/entities 返回的是**场景内真实采集实体**（抓包数据）
//
//	GET /api/script/entities?account=&radius=50&x=&y=
//	  radius 单位米；x/y 省略时以玩家当前位置为中心。

type gatherEntity struct {
	SceneResID int32   `json:"sceneResId"`
	ActorID    uint64  `json:"actorId"`
	CfgID      int32   `json:"cfgId"`
	Name       string  `json:"name"`
	Item       string  `json:"item,omitempty"`
	Kind       string  `json:"kind,omitempty"`
	X          int32   `json:"x"`
	Y          int32   `json:"y"`
	Z          int32   `json:"z,omitempty"`
	DistM      float64 `json:"distMeters,omitempty"`
}

func (s *Server) handleScriptEntities(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	q := r.URL.Query()

	// 中心点：显式给 x/y，否则用玩家位置
	var cx, cy int32
	if q.Get("x") != "" && q.Get("y") != "" {
		cx = toI32(q.Get("x"))
		cy = toI32(q.Get("y"))
	} else {
		s.posMu.Lock()
		pos := s.lastPos[acc]
		s.posMu.Unlock()
		if pos == nil {
			writeJSON(w, []any{})
			return
		}
		cx, cy = toI32(pos["x"]), toI32(pos["y"])
	}

	radiusM := 60.0
	if v := q.Get("radius"); v != "" {
		radiusM = float64(toI32(v))
	}
	limit := radiusM * 100

	sceneRes := int32(10003)
	if v := q.Get("scene"); v != "" {
		sceneRes = int32(toI32(v))
	}
	rows, err := s.store.ListGatherPoints(sceneRes)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	out := make([]gatherEntity, 0, len(rows))
	for _, g := range rows {
		dx, dy := int64(g.X-cx), int64(g.Y-cy)
		d2 := dx*dx + dy*dy
		if d2 > int64(limit)*int64(limit) {
			continue
		}
		out = append(out, gatherEntity{
			SceneResID: g.SceneResID, ActorID: g.ActorID, CfgID: g.CfgID,
			Name: g.Name, Item: g.Item, Kind: g.Kind,
			X: g.X, Y: g.Y, Z: g.Z,
			DistM: float64(isqrt(d2)) / 100.0,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DistM < out[j].DistM })
	writeJSON(w, out)
}
