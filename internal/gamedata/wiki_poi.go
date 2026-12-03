package gamedata

import (
	_ "embed"
	"encoding/json"
	"sort"
)

// wiki POI 图层（二开）。
//
// 数据来源：wiki.biligame.com/nrc 的 WorldMap 数据（7404 个点位），
// 已按 8+1 大类归类并转成 POI 格式（wiki_poi.json）。
//
// 为什么走现有 POI 通道而不是自己一套：
//   现有 handlePois 已经把「图层清单 + 世界坐标 -> 底图 u/v 投影 + 收集状态」
//   全做好了，前端 usePois 也有一套成熟的开关/收集逻辑。
//   追加到 db.pois / db.poiKinds 即可复用全部 UI，风格自然统一。
//
// 与原生 POI 的区别：
//   原生 POI 来自 WORLD_MAP_CONF（游戏配置表，约 673 个，偏功能点）；
//   wiki POI 是玩家实测标点（采集物/宝箱/精灵等 7404 个，更全）。
//   两者共存：原生图层键是小写英文（mana/alchemy…），
//   wiki 图层键统一加 wt_ 前缀，互不冲突。

//go:embed data/wiki_poi.json
var wikiPOIRaw []byte

type wikiPOIFile struct {
	Kinds []struct {
		K  string `json:"k"`
		N  string `json:"n"`
		On bool   `json:"on"`
	} `json:"kinds"`
	Points []struct {
		K string `json:"k"`
		X int32  `json:"x"`
		Y int32  `json:"y"`
		N string `json:"n"`
	} `json:"points"`
}

// loadWikiPOI 把 wiki 点位追加进 db.pois / db.poiKinds（指定场景）。
// 目前 wiki 只有卡洛西亚大陆（10003）的数据。
func (db *DB) loadWikiPOI(sceneRes uint32) {
	if len(wikiPOIRaw) == 0 {
		return
	}
	var f wikiPOIFile
	if err := json.Unmarshal(wikiPOIRaw, &f); err != nil {
		return
	}
	if db.pois == nil {
		db.pois = map[uint32][]POI{}
	}
	list := db.pois[sceneRes]

	for _, p := range f.Points {
		list = append(list, POI{K: p.K, X: p.X, Y: p.Y, N: p.N})
	}
	db.pois[sceneRes] = list

	// 图层：追加到 poiKinds，并按点数从少到多排序（点少的先显示，不糊地图）
	for _, k := range f.Kinds {
		db.poiKinds = append(db.poiKinds, POIKind{K: k.K, N: k.N, On: k.On})
	}
	sort.SliceStable(db.poiKinds, func(i, j int) bool {
		a, b := db.poiKinds[i], db.poiKinds[j]
		// 原生图层（无 wt_ 前缀）在前，wiki 图层按开启状态 + 名字排
		aw := len(a.K) > 3 && a.K[:3] == "wt_"
		bw := len(b.K) > 3 && b.K[:3] == "wt_"
		if aw != bw {
			return !aw
		}
		if aw && a.On != b.On {
			return a.On
		}
		return a.N < b.N
	})
}
