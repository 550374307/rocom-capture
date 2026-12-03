package server

import (
	_ "embed"
	"encoding/json"
	"net/http"
)

// 区域探索进度（二开）。
//
// 数据来源：
//   1) /api/worldmap 的 43 个区域进度（咸水湾/沉船漩涡/圣所前哨…，含三类 got/total）
//      —— 来自传送通知 0x015c
//   2) wiki 7394 个点位按 region 聚合出的 112 个区域中心点
//
// 两者用**区域名**关联（wiki 的 region 字段与 worldmap 的 name 同名）。
// 合并后可直接在地图上画「区域 + 完成度」。

//go:embed data/region_centers.json
var regionCentersRaw []byte

type regionCenter struct {
	CX int32 `json:"cx"` // 世界坐标厘米
	CY int32 `json:"cy"`
	R  int32 `json:"r"`  // 半径（厘米）
	N  int32 `json:"n"`  // 该区域的 wiki 点位数
}

// handleRegionProgress 返回「区域名 -> 坐标 + 进度」的合并视图。
//
//	GET /api/regions/progress?account=UID:xxx
//
// 每条返回：{name, cx, cy, u, v, r, items:[{type,got,total}], pct}
func (s *Server) handleRegionProgress(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)

	// 1) 区域中心点
	centers := map[string]regionCenter{}
	_ = json.Unmarshal(regionCentersRaw, &centers)

	// 2) 探索进度（按区域名）
	type item struct {
		Type  string `json:"type"`
		Got   int32  `json:"got"`
		Total int32  `json:"total"`
	}
	type regionOut struct {
		Camp  int32   `json:"camp,omitempty"`
		Name  string  `json:"name"`
		CX    int32   `json:"cx,omitempty"`
		CY    int32   `json:"cy,omitempty"`
		U     float64 `json:"u,omitempty"`
		V     float64 `json:"v,omitempty"`
		R     int32   `json:"r,omitempty"`
		Items []item  `json:"items"`
		Pct   float64 `json:"pct"` // 总完成率 0~1
	}

	rows, _ := s.store.WorldMapExplore(acc)
	// 按 camp 聚合（WorldMapExplore 是逐条的 npc 记录）
	byCamp := map[int32]*regionOut{}
	for _, wm := range rows {
		e := byCamp[int32(wm.Camp)]
		if e == nil {
			e = &regionOut{Camp: int32(wm.Camp)}
			byCamp[int32(wm.Camp)] = e
		}
		e.Items = append(e.Items, item{Type: "探索点", Got: wm.Got, Total: wm.Total})
	}

	out := make([]regionOut, 0, len(centers))
	// 3) 用 centers 做骨架（有坐标的区域），合并进度
	for name, c := range centers {
		ro := regionOut{Name: name, CX: c.CX, CY: c.CY, R: c.R}
		u, v, ok := s.db.Project(10003, c.CX, c.CY)
		if ok {
			ro.U, ro.V = u, v
		}
		out = append(out, ro)
	}

	// 4) 把 worldmap 的进度按名字合并进去
	//    （worldmap 的 name 与 wiki region 同名）
	createRoom := func(name string) *regionOut {
		for i := range out {
			if out[i].Name == name {
				return &out[i]
			}
		}
		return nil
	}
	for _, e := range byCamp {
		// 这里需要 name：WorldMapExplore 只给 camp/npc，名字要从 CampNames 映射
		nm := s.db.CampName(uint32(e.Camp))
		if nm == "" {
			continue
		}
		if tgt := createRoom(nm); tgt != nil {
			tgt.Camp = e.Camp
			tgt.Items = e.Items
		} else {
			// 有进度但 wiki 没这个区域名：也返回（无坐标）
			e.Name = nm
			out = append(out, *e)
		}
	}

	// 5) 算完成率
	for i := range out {
		var got, tot int32
		for _, it := range out[i].Items {
			got += it.Got
			tot += it.Total
		}
		if tot > 0 {
			out[i].Pct = float64(got) / float64(tot)
		}
	}

	writeJSON(w, out)
}
