package server

import (
	"maps"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// posFresh 是缓存位置仍可用于外推的时限(客户端移动中最长 3s 一个心跳包,留些余量)。
const posFresh = 4 * time.Second

// SetLastPosition 缓存某账号最近一次实时位置(由抓包消费循环在广播 position 时调用),
// 供实时地图页加载时经 GET /api/position 即时回显,不必等玩家下一次移动。
func (s *Server) SetLastPosition(account string, pos map[string]any) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	s.lastPos[account] = pos
	s.posMu.Unlock()
}

// handlePosition 返回当前账号最近一次位置(实时地图页初始定位);无记录返回 null。
// 缓存位置可能已是很久以前的(玩家早已停下/离线),前端据 vu/vv 外推会一路飘走,
// 故过期(超过 posFresh)就抹掉速度:页面加载先静态回显,下一个移动包到达后自然接管。
func (s *Server) handlePosition(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	s.posMu.Lock()
	pos := s.lastPos[acc]
	s.posMu.Unlock()
	if ts, ok := pos["tsMs"].(int64); ok && time.Since(time.UnixMilli(ts)) > posFresh {
		stale := make(map[string]any, len(pos))
		maps.Copy(stale, pos)
		delete(stale, "vu")
		delete(stale, "vv")
		delete(stale, "path") // 陈旧轨迹不该再回放一遍
		pos = stale
	}
	writeJSON(w, pos) // pos 为 nil 时输出 null
}

// SetLastWildPets 缓存某账号最近一次野生宠物标记(由消费管线在广播 wildpets 时调用),
// 供实时地图页加载时经 GET /api/wildpets 即时回显。
func (s *Server) SetLastWildPets(account string, payload any) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	s.lastWild[account] = payload
	s.posMu.Unlock()
}

// handleWildPets 返回当前账号最近一次野生宠物标记(异色/炫彩、污染、满声音);无记录返回 null。
// 与位置不同,这里不做过期抹除:标记本身已带 stale 标志(实体离开 AOI 后由管线置位并限时保留)。
func (s *Server) handleWildPets(w http.ResponseWriter, r *http.Request) {
	s.posMu.Lock()
	v := s.lastWild[s.acct(r)]
	s.posMu.Unlock()
	writeJSON(w, v)
}

// SetLastHome 缓存某账号最近一次家园小窝图层(由消费管线在广播 home 时调用),
// 供实时地图页加载时经 GET /api/home 即时回显。玩家不在家园时缓存的是空列表。
func (s *Server) SetLastHome(account string, payload any) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	s.lastHome[account] = payload
	s.posMu.Unlock()
}

// handleHome 返回当前账号最近一次家园小窝图层(空窝也在内);无记录返回 null。
func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	s.posMu.Lock()
	v := s.lastHome[s.acct(r)]
	s.posMu.Unlock()
	writeJSON(w, v)
}

// poiKind 是一个 POI 图层(前端的一个开关):图层键、中文名、图标路径、是否默认开启。
type poiKind struct {
	K       string `json:"k"`
	N       string `json:"n"`
	Icon    string `json:"icon"`    // /img/<此路径>
	On      bool   `json:"on"`      // 默认开启(魔力之源、炼金釜)
	Num     int    `json:"num"`     // 本场景该图层的点数(前端显示,0 则该层置灰)
	Collect bool   `json:"collect"` // 可收集图层(眠枭之星/不咕钟零件):前端「收集模式」覆盖这些层
}

// poiPoint 是一个 POI 标记:底图归一化坐标(与玩家位置同一投影)+ 名称。
// 眠枭之星另带刷新点 id、候选区域与收集状态(见 docs/map.md 4)。
type poiPoint struct {
	K    string  `json:"k"`
	U    float64 `json:"u"`
	V    float64 `json:"v"`
	N    string  `json:"n"`
	R    int32   `json:"r,omitempty"`    // 刷新点 id(星星:前端据此接收状态增量)
	Zone []int32 `json:"zone,omitempty"` // 候选区域营地 id 列表;全部收满才可隐藏(重叠带语义见 docs/map.md 4)
	St   int     `json:"st,omitempty"`   // 收集状态:0 未确认 / 1 未收集 / 2 已收集
	// X/Y/Z 是原始世界坐标（厘米）。前端详情卡要显示坐标，
	// 早前只在 Go 侧投影成 u/v 就丢掉了，导致前端 Math.round(undefined) 显示 NaN。
	X int32 `json:"x"`
	Y int32 `json:"y"`
	Z int32 `json:"z,omitempty"`
}

// zoneProgress 是某区域的眠枭之星收集进度(服务器口径,合并同区域的独立星/光点/石像)。
type zoneProgress struct {
	Camp int32  `json:"camp"` // 区域键(营地 id),与 poiPoint.Zone 的元素对应
	Name string `json:"name"` // 区域名(商店街周边…)
	Got  int32  `json:"got"`
	Tot  int32  `json:"tot"`
}

// handlePois 返回某场景(?res=scene_res_cfg_id)的大地图 POI:图层清单 + 已投影到底图归一化坐标
// 的标记点。投影复用 db.Project(与玩家位置同一套),故前端不需要知道 ox/oy/side。
// 无底图的场景没有 POI(投影无从谈起),返回空列表。数据来源见 docs/map.md 3。
func (s *Server) handlePois(w http.ResponseWriter, r *http.Request) {
	res64, err := strconv.ParseUint(r.URL.Query().Get("res"), 10, 32)
	if err != nil {
		http.Error(w, "bad res", http.StatusBadRequest)
		return
	}
	res := uint32(res64)
	acc := s.acct(r)
	states := s.store.StarStates(acc)     // 刷新点 -> 收集状态(逐点确认的结果)
	progCache := s.loadWikiProgCache(acc) // wiki 点位进度判定用的集合(只读一次)
	pts := []poiPoint{}
	num := map[string]int{}
	for _, p := range s.db.POIs(res) {
		u, v, ok := s.db.Project(res, p.X, p.Y)
		if !ok {
			continue
		}
		pt := poiPoint{K: p.K, U: u, V: v, N: p.N, X: p.X, Y: p.Y, Z: p.Z}
		if s.db.CollectibleKind(p.K) {
			pt.R, pt.Zone, pt.St = p.R, p.Zone, states[p.R]
		} else if pt.St = s.wikiPOIProgress(acc, p.K, p.N, progCache); pt.St == 2 {
			// wiki 类点位：没有刷新点 id，用账号进度表判定
			// St=2 表示「已完成」（已采集/已捕捉/已战斗），前端渲染成半透明
		}
		pts = append(pts, pt)
		num[p.K]++
	}
	kinds := []poiKind{}
	for _, k := range s.db.POIKinds() {
		kinds = append(kinds, poiKind{K: k.K, N: k.N, Icon: s.db.POIIcon(k), On: k.On, Num: num[k.K], Collect: k.Collect})
	}
	// 按区域的收集进度(服务器口径):点的候选区域全部收满 ⇒ 可隐藏(见 poiPoint.Z)。
	// 传送包(0x015c)里的探索进度与进场景包同源但更全。两张表都按 (camp, npc)
	// 逐条给 got/total,直接按该键合并、取较大值,既不重复加、也不丢哪一份。
	wmRows, _ := s.store.WorldMapExplore(acc)
	type pairKey struct {
		camp, npc int32
	}
	best := map[pairKey][2]int32{}
	for _, z := range s.store.StarZones(acc) {
		k := pairKey{z.Camp, z.NpcID}
		v := best[k]
		if z.Got > v[0] {
			v[0] = z.Got
		}
		if z.Total > v[1] {
			v[1] = z.Total
		}
		best[k] = v
	}
	for _, wm := range wmRows {
		if !starExploreNpc(wm.NPCID) {
			continue
		}
		k := pairKey{int32(wm.Camp), int32(wm.NPCID)}
		v := best[k]
		if wm.Got > v[0] {
			v[0] = wm.Got
		}
		if wm.Total > v[1] {
			v[1] = wm.Total
		}
		best[k] = v
	}
	// 再按 camp 聚合回 zones。
	agg := map[int32]*zoneProgress{}
	for k, v := range best {
		e := agg[k.camp]
		if e == nil {
			e = &zoneProgress{Camp: k.camp, Name: s.db.ZoneName(k.camp)}
			agg[k.camp] = e
		}
		e.Got += v[0]
		e.Tot += v[1]
	}
	zones := []zoneProgress{}
	for _, z := range agg {
		zones = append(zones, *z)
	}
	sort.Slice(zones, func(i, j int) bool { return zones[i].Camp < zones[j].Camp })
	writeJSON(w, map[string]any{"kinds": kinds, "pois": pts, "zones": zones})
}

// starExploreNpc 报告 npc 是否属于眠枭之星系(合并两表时过滤其它探索类型)。
func starExploreNpc(npc uint32) bool {
	switch npc {
	case 55162, 55163, 55601, 55500, 55510, 55602, 58308, 58318, 55632:
		return true
	}
	return false
}
