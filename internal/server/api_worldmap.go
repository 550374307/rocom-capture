package server

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"sort"
)

// 地名详情(精灵踪迹/露天对战/眠枭之星)聚合 —— 二开新增。
//
// 原始数据(pipeline/worldmap.go 从传送通知 0x015c 解析落库)是 {npc_id, belong_camp, got, total},
// 这里按客户端同款口径聚合:
//   - belong_camp → 地名(CAMP_CONF.camp_name)
//   - npc_id → 统计类型(WORLD_EXPLORING_STATISTIC_CONF.display_name)
// 返回按地名分组的 [{camp, name, items:[{type, got, total}]}]。
//
// 精灵踪迹(WEST_ELF_TRACE)客户端是本地算的(GetPetGatherRate),服务器不下发;这里只聚合
// 服务器下发的三类(眠枭之星/露天对战/智慧树苗),精灵踪迹后续接图鉴数据再补。

// (映射表在 gamedata 包内 embed,见 gamedata/worldmap.go)
// var campNamesJSON []byte

// go:embed(在 gamedata 包内)
// var exploreTypesJSON []byte

func loadStrMap(raw []byte) map[string]string {
	var m map[string]string
	_ = json.Unmarshal(raw, &m)
	if m == nil {
		m = map[string]string{}
	}
	return m
}

type campDetail struct {
	Camp  uint32           `json:"camp"`
	Name  string           `json:"name"`
	Items []exploreItem    `json:"items"`
}

type exploreItem struct {
	Type  string `json:"type"`
	Got   int32  `json:"got"`
	Total int32  `json:"total"`
}

// handleWorldMapExplore 返回本账号按地名聚合的探索进度。
func (s *Server) handleWorldMapExplore(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.WorldMapExplore(s.acct(r))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	campNames := s.db.CampName
	typeNames := s.db.ExploreTypeName
	// camp -> type -> {got, total}
	agg := map[uint32]map[string]*exploreItem{}
	for _, r := range rows {
		tname := typeNames(r.NPCID)
		if tname == "" {
			tname = "未知"
		}
		c := agg[r.Camp]
		if c == nil {
			c = map[string]*exploreItem{}
			agg[r.Camp] = c
		}
		it := c[tname]
		if it == nil {
			it = &exploreItem{Type: tname}
			c[tname] = it
		}
		it.Got += r.Got
		it.Total += r.Total
	}
	out := make([]campDetail, 0, len(agg))
	for camp, types := range agg {
		items := make([]exploreItem, 0, len(types))
		for _, it := range types {
			items = append(items, *it)
		}
		sort.Slice(items, func(i, j int) bool { return items[i].Type < items[j].Type })
		out = append(out, campDetail{
			Camp:  camp,
			Name:  campNames(camp),
			Items: items,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Camp < out[j].Camp })
	writeJSON(w, out)
}

func strconvU32(v uint32) string {
	if v == 0 {
		return "0"
	}
	var buf [10]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
