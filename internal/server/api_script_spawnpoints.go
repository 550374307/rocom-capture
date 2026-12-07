package server

// api_script_spawnpoints.go 返回「野怪刷新点库」(二开新增)。
//
//   GET /api/script/spawnpoints?scene=10003&cfg_id=&min_count=&limit=
//
// 数据由 pipeline 从抓包持续累积(见 pipeline/spawnpoints.go),这里只读。
//
// 为什么不需要 account:刷新点是**世界数据**——同一场景的刷新点对任何角色都一样,配置表里
// 也没有(AREA_SCENOBJ_CONF 为空,服务器动态生成,见 docs/map.md 6.2),只能靠实测累积。
// 故与 /api/script/* 里其它「数据必须归属某账号」的接口不同,本接口**不要求 account**,
// 也不做兜底账号猜测:传了也不影响结果。
//
// 给自动寻路用的两个字段:
//   - count:该点被实测观测到的次数。越多越可信(单次观测可能只是它溜达到的边缘)。
//   - distMeters:距玩家当前位置的直线距离(有位置包时才给),脚本据此挑最近的点。
//
// u/v 已按底图投影(与玩家位置/POI 同一套),脚本可直接当像素比例用;该场景无底图时无 u/v。

import (
	"math"
	"net/http"
	"sort"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// spawnPointView 是给脚本/前端看的一个刷新点。
type spawnPointView struct {
	X          int32   `json:"x"`
	Y          int32   `json:"y"`
	Z          int32   `json:"z,omitempty"`
	U          float64 `json:"u,omitempty"`
	V          float64 `json:"v,omitempty"`
	CfgID      int32   `json:"cfgId"`
	Name       string  `json:"name,omitempty"`
	RefreshID  int32   `json:"refreshId,omitempty"`
	Lv         int32   `json:"lv,omitempty"`
	Count      int32   `json:"count"`
	FirstSeen  int64   `json:"firstSeen,omitempty"`
	LastSeen   int64   `json:"lastSeen,omitempty"`
	Source     string  `json:"source,omitempty"`
	DistMeters float64 `json:"distMeters,omitempty"`
}

// spawnGroup 是按种类汇总的一个分组(前端按种类生成分层开关)。
type spawnGroup struct {
	CfgID int32  `json:"cfgId"`
	Name  string `json:"name,omitempty"`
	// Points 是普遍点数,Observations 是该种类的累计观测次数合计
	Points       int   `json:"points"`
	Observations int64 `json:"observations"`
}

// handleScriptSpawnPoints 返回刷新点列表。
//
//	GET /api/script/spawnpoints?scene=10003&cfg_id=3072001&min_count=2&limit=200&near=1
//
// 参数:
//
//	scene      场景 scene_res_id;缺省 10003(卡洛西亚大陆,与其它 script 接口一致)
//	cfg_id     只要某种野怪(npc_cfg_id);缺省不限
//	min_count  最小观测次数;缺省 1(全部),传 2 以上滤掉只见过一次的边缘点
//	limit      最多返回多少个点;缺省不限
//	near=1     按距玩家当前位置由近到远排序(需要位置包,没位置时按 count 排)
func (s *Server) handleScriptSpawnPoints(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	resStr := q.Get("scene")
	if resStr == "" {
		resStr = "10003"
	}
	res64, err := strconv.ParseInt(resStr, 10, 32)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "bad scene, 例如 ?scene=10003")
		return
	}
	res := int32(res64)
	cfgID := int32(toI32(q.Get("cfg_id")))
	minCount := 1
	if v := q.Get("min_count"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "bad min_count, 例如 ?min_count=2")
			return
		}
		minCount = n
	}

	pts, err := s.store.QuerySpawnPoints(res, cfgID, minCount)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "查询刷新点失败: "+err.Error())
		return
	}

	// 玩家当前位置:有位置包才算距离(near=1 的排序依据,也是自动寻路的输入)。
	s.posMu.Lock()
	pos := s.lastPos[s.acct(r)]
	s.posMu.Unlock()
	px, py, havePos := int32(0), int32(0), false
	if pos != nil {
		px, py, havePos = toI32(pos["x"]), toI32(pos["y"]), true
	}

	groups := map[int32]*spawnGroup{}
	out := make([]spawnPointView, 0, len(pts))
	for _, p := range pts {
		g := groups[p.CfgID]
		if g == nil {
			g = &spawnGroup{CfgID: p.CfgID, Name: p.Name}
			groups[p.CfgID] = g
		}
		g.Points++
		g.Observations += int64(p.Count)

		it := spawnPointView{
			X: p.X, Y: p.Y, Z: p.Z, CfgID: p.CfgID, Name: p.Name,
			RefreshID: p.RefreshID, Lv: p.Lv, Count: p.Count,
			FirstSeen: p.FirstSeen, LastSeen: p.LastSeen, Source: p.Source,
		}
		// 底图投影:与玩家位置/POI 同一套,无底图的场景(副本/洞穴)没有 u/v。
		if u, v, ok := s.db.Project(uint32(res), p.X, p.Y); ok {
			it.U, it.V = u, v
		}
		if havePos {
			d := math.Hypot(float64(px-p.X), float64(py-p.Y)) / 100.0 // 厘米 -> 米
			it.DistMeters = math.Round(d*10) / 10
		}
		out = append(out, it)
	}

	// near=1:由近到远。没有位置包时保留 SQL 的 count 降序(最可信的排前面)。
	if q.Get("near") == "1" && havePos {
		sort.Slice(out, func(i, j int) bool { return out[i].DistMeters < out[j].DistMeters })
	}
	// limit 在排序之后截断,否则「最近的 N 个」拿到的是任意的 N 个。
	if limit := int(toI32(q.Get("limit"))); limit > 0 && limit < len(out) {
		out = out[:limit]
	}

	grpList := make([]spawnGroup, 0, len(groups))
	for _, g := range groups {
		grpList = append(grpList, *g)
	}
	sort.Slice(grpList, func(i, j int) bool {
		if grpList[i].Observations != grpList[j].Observations {
			return grpList[i].Observations > grpList[j].Observations
		}
		return grpList[i].CfgID < grpList[j].CfgID
	})

	writeJSON(w, map[string]any{
		"scene":      res,
		"sceneName":  s.db.SceneResName(res),
		"cfgId":      cfgID,
		"minCount":   minCount,
		"total":      len(pts),
		"returned":   len(out),
		"hasPos":     havePos,
		"groups":     grpList,
		"points":     out,
		"radiusCm":   store.SpawnMergeRadius,
		"radiusNote": "同 cfg_id 在 " + strconv.Itoa(store.SpawnMergeRadius/100) + "m 内的观测并为同一刷新点",
	})
}
