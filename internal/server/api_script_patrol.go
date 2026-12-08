package server

// 全图巡检(二开新增)。
//
// 用户原话:「全图巡检不需要捕捉,只需要发现就行」「Web 加个全图巡检的专用 Tab,
// 里面可以放巡检相关的数据并将其可视化」。
//
// 所以这里的模型是「站点」而不是「路线上的每个刷新点」:走到站点,让 AOI 把附近 150m 内
// 的野生宠下发(见 docs/map.md 的 AOI 半径实测),看一眼有没有异色/炫彩即可。不投球、
// 不进战斗,站点只需要保证覆盖,不需要精确到刷新点。
//
// 站点从 wild_area(客户端配置里的刷新区域,启动时从 CSV 导入)聚类出来:
//   1. 按 radius*100 厘米的网格分桶(游戏世界坐标 1 单位 = 1 厘米);
//   2. 每桶取 x/y 均值当站点中心,统计覆盖的 area 数与精灵种类数;
//   3. 按「种类数优先、面积其次」排序(nPet*1000+nArea)取 limit*1.5 个候选;
//   4. 从玩家当前位置(没有就取最左下)做最近邻排序,取前 limit 个。
// 排序在前、最近邻在后:先保证「值钱的站」进候选池,再让走法尽量短。
//
// 接口一览(全部挂在 /api/script/patrol/ 下,与其它 script 接口同一风格):
//   GET  /plan?radius=150&limit=50&scene=10003   聚类出站点序列(不落库,可反复调)
//   GET  /runs?limit=20                          历史批次
//   GET  /run?id=N                               单批次详情(站点 + 异色)
//   GET  /stats                                  汇总(批次数 / 异色数 / 炫彩数 / 按种族)
//   POST /begin  {radiusM, sceneResId, stations} 建批次,拿 runId
//   POST /station{runId, idx, status, hitsJson}  报一站结果(顺带把异色挑出来入库)
//   POST /end    {runId, status}                 收尾

import (
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// patrolSpeedMps 是估算「跑完这批站点要多久」用的移动速度(米/秒)。
// 取 6 m/s ≈ 21.6 km/h:骑乘/飞行巡航的保守值。它只是给个量级,不参与任何判定。
const patrolSpeedMps = 6.0

// patrolStationView 是 /plan 返回的一个站点。
type patrolStationView struct {
	Idx   int      `json:"idx"`
	X     int32    `json:"x"`
	Y     int32    `json:"y"`
	U     float64  `json:"u,omitempty"`
	V     float64  `json:"v,omitempty"`
	NArea int      `json:"nArea"`
	NPet  int      `json:"nPet"`
	Pets  []string `json:"pets,omitempty"`
	LegM  float64  `json:"legM"`
}

// patrolMapView 是底图投影参数,前端据此把站点/hit 的世界坐标画到底图上。
// 与 /api/pois 同一套(db.Project),没有底图的场景整段省略。
type patrolMapView struct {
	Img  string `json:"img"`
	OX   int32  `json:"ox"`
	OY   int32  `json:"oy"`
	Side int32  `json:"side"`
}

// handlePatrolPlan 聚类出巡检站点序列。
//
//	GET /api/script/patrol/plan?radius=150&limit=50&scene=10003
//
// 参数:
//
//	radius  覆盖半径(米),缺省 150;内部按 radius*100 厘米分桶
//	limit   最多几个站点,缺省 50(上限 500)
//	scene   scene_res_cfg_id,缺省 10003(卡洛西亚大陆)
//
// 返回里带 scenes:全部有刷新区域的场景,前端据此做场景下拉,不必另开接口。
func (s *Server) handlePatrolPlan(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	radiusM := 150.0
	if v := q.Get("radius"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			radiusM = f
		}
	}
	radiusM = math.Min(math.Max(radiusM, 1), 2000)
	limit := 50
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, 500)
		}
	}
	scene := int32(10003)
	if v := q.Get("scene"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			scene = int32(n)
		}
	}

	areas, err := s.store.ListWildAreas(scene)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "查询刷新区域失败: "+err.Error())
		return
	}
	scenes, _ := s.store.ListWildAreaScenes()

	// 起点:玩家当前位置;没有位置包就交给聚类自己挑(最左下)。
	var startX, startY int32
	hasStart := false
	s.posMu.Lock()
	if pos := s.lastPos[s.acct(r)]; pos != nil {
		startX, startY, hasStart = toI32(pos["x"]), toI32(pos["y"]), true
	}
	s.posMu.Unlock()

	stations := planPatrolStations(areas, radiusM*100, limit, startX, startY, hasStart)

	mapInfo := patrolMapView{}
	if m, ok := s.db.MapInfo(uint32(scene)); ok && m.Side != 0 {
		mapInfo = patrolMapView{Img: s.db.MapImage(uint32(scene), 0), OX: m.OX, OY: m.OY, Side: m.Side}
	}
	for i := range stations {
		if u, v, ok := s.db.Project(uint32(scene), stations[i].X, stations[i].Y); ok {
			stations[i].U, stations[i].V = u, v
		}
	}

	var totalM float64
	for _, st := range stations {
		totalM += st.LegM
	}

	writeJSON(w, map[string]any{
		"ok":         true,
		"sceneResId": scene,
		"sceneName":  s.db.SceneResName(scene),
		"radiusM":    radiusM,
		"nAreas":     len(areas),
		"nStations":  len(stations),
		"totalKm":    math.Round(totalM/1000*100) / 100,
		"estMinutes": math.Round(totalM / patrolSpeedMps / 60),
		"hasPos":     hasStart,
		"map":        mapInfo,
		"scenes":     scenes,
		"stations":   stations,
	})
}

// patrolBucket 是聚类过程中的一个网格桶。
type patrolBucket struct {
	sumX, sumY float64
	nArea      int
	pets       map[int32]string // petbase_id -> pet_name(去重用)
}

// planPatrolStations 是 /plan 的核心:网格聚类 + 产出排序 + 最近邻走序。
//
// radiusCm 是覆盖半径(厘米)。桶边长用半径而不是直径:相邻两桶的中心相距约等于半径,
// 站点间距 <= 半径时两站的覆盖圆(半径 radiusCm)必然相交,不会漏区域。
func planPatrolStations(areas []store.WildArea, radiusCm float64, limit int,
	startX, startY int32, hasStart bool) []patrolStationView {
	if len(areas) == 0 {
		return []patrolStationView{}
	}
	cell := math.Max(radiusCm, 100) // 兜底:半径再小也别退化成逐点
	buckets := make(map[[2]int64]*patrolBucket, len(areas)/4+1)
	for _, a := range areas {
		k := [2]int64{
			int64(math.Floor(float64(a.X) / cell)),
			int64(math.Floor(float64(a.Y) / cell)),
		}
		b := buckets[k]
		if b == nil {
			b = &patrolBucket{pets: map[int32]string{}}
			buckets[k] = b
		}
		b.sumX += float64(a.X)
		b.sumY += float64(a.Y)
		b.nArea++
		if a.PetbaseID != 0 {
			b.pets[a.PetbaseID] = a.PetName
		}
	}

	// 候选:每桶一个站点,带它在桶里的均值中心与产出统计。
	cand := make([]patrolStationView, 0, len(buckets))
	for _, b := range buckets {
		names := make([]string, 0, len(b.pets))
		for _, n := range b.pets {
			if n != "" {
				names = append(names, n)
			}
		}
		sort.Strings(names)
		if len(names) > 8 { // 悬停说明里塞不下几十个名字,取前 8 个即可
			names = names[:8]
		}
		cand = append(cand, patrolStationView{
			X:     int32(math.Round(b.sumX / float64(b.nArea))),
			Y:     int32(math.Round(b.sumY / float64(b.nArea))),
			NArea: b.nArea,
			NPet:  len(b.pets),
			Pets:  names,
		})
	}

	// 产出排序:精灵种类数优先,覆盖面积其次。种类多的站「更可能撞上稀有个体」。
	sort.Slice(cand, func(i, j int) bool {
		si, sj := cand[i].NPet*1000+cand[i].NArea, cand[j].NPet*1000+cand[j].NArea
		if si != sj {
			return si > sj
		}
		if cand[i].Y != cand[j].Y {
			return cand[i].Y < cand[j].Y
		}
		return cand[i].X < cand[j].X
	})
	// 候选池留 1.5 倍余量:最近邻只在池子里挑,池子太小会为了走近路而丢掉高产的站。
	poolN := len(cand)
	if want := limit + limit/2; want < poolN {
		poolN = want
	}
	pool := cand[:poolN]

	// 最近邻走序:从当前位置(没有就最左下)出发,每步挑池子里最近的一站。
	used := make([]bool, len(pool))
	start := 0
	if hasStart {
		best := math.Inf(1)
		for i, c := range pool {
			d := math.Hypot(float64(c.X-startX), float64(c.Y-startY))
			if d < best {
				best, start = d, i
			}
		}
	} else {
		for i := 1; i < len(pool); i++ {
			if pool[i].X < pool[start].X ||
				(pool[i].X == pool[start].X && pool[i].Y < pool[start].Y) {
				start = i
			}
		}
	}

	curX, curY := float64(startX), float64(startY)
	if !hasStart {
		curX, curY = float64(pool[start].X), float64(pool[start].Y)
	}
	out := make([]patrolStationView, 0, limit)
	idx := start
	for len(out) < limit {
		// 找池子里还没用、且离当前位置最近的一站。
		best, bestD := -1, math.Inf(1)
		for i := range pool {
			if used[i] {
				continue
			}
			d := math.Hypot(float64(pool[i].X)-curX, float64(pool[i].Y)-curY)
			if d < bestD {
				best, bestD = i, d
			}
		}
		if best < 0 {
			break
		}
		used[best] = true
		idx = len(out)
		st := pool[best]
		st.Idx = idx
		// legM:从上一站到这一站的直线距离(米)。第一站是「从起点到第一站」的距离,
		// 没有起点信息时记 0(那一段本来就无从估)。
		if idx == 0 && !hasStart {
			st.LegM = 0
		} else {
			// 世界坐标单位是厘米:先取整到厘米,再折成米并保留两位小数。
			d := math.Hypot(float64(st.X)-curX, float64(st.Y)-curY)
			st.LegM = math.Round(d) / 100
		}
		curX, curY = float64(st.X), float64(st.Y)
		out = append(out, st)
	}
	return out
}

// handlePatrolRuns 返回历史批次列表。
//
//	GET /api/script/patrol/runs?limit=20
func (s *Server) handlePatrolRuns(w http.ResponseWriter, r *http.Request) {
	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, 200)
		}
	}
	runs, err := s.store.ListPatrolRuns(limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "查询巡检批次失败: "+err.Error())
		return
	}
	if runs == nil {
		runs = []store.PatrolRun{}
	}
	writeJSON(w, map[string]any{"ok": true, "runs": runs})
}

// handlePatrolRun 返回单批次详情:批次本身 + 站点(带 hits)+ 该批次的异色记录。
//
//	GET /api/script/patrol/run?id=3
func (s *Server) handlePatrolRun(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSONError(w, http.StatusBadRequest, "bad id, 例如 ?id=3")
		return
	}
	run, stations, found, err := s.store.GetPatrolRun(id)
	if err != nil {
		writeJSONError(w, http.StatusNotFound, "巡检批次不存在: "+err.Error())
		return
	}

	// 站点按底图投影,前端直接照 u/v 画点;hits 由 hits_json 原样透出(结构由写入方定义)。
	type stationOut struct {
		Idx       int             `json:"idx"`
		X         int32           `json:"x"`
		Y         int32           `json:"y"`
		U         float64         `json:"u,omitempty"`
		V         float64         `json:"v,omitempty"`
		NArea     int             `json:"nArea"`
		NPet      int             `json:"nPet"`
		Status    string          `json:"status"`
		LegM      float64         `json:"legM"`
		VisitedAt int64           `json:"visitedAt,omitempty"`
		Hits      json.RawMessage `json:"hits,omitempty"`
	}
	out := make([]stationOut, 0, len(stations))
	for _, st := range stations {
		it := stationOut{
			Idx: st.Idx, X: st.X, Y: st.Y, NArea: st.NArea, NPet: st.NPet,
			Status: st.Status, LegM: st.LegM, VisitedAt: st.VisitedAt,
		}
		if u, v, ok := s.db.Project(uint32(run.SceneResID), st.X, st.Y); ok {
			it.U, it.V = u, v
		}
		if json.Valid([]byte(st.HitsJSON)) && st.HitsJSON != "" {
			it.Hits = json.RawMessage(st.HitsJSON)
		}
		out = append(out, it)
	}

	mapInfo := patrolMapView{}
	if m, ok := s.db.MapInfo(uint32(run.SceneResID)); ok && m.Side != 0 {
		mapInfo = patrolMapView{Img: s.db.MapImage(uint32(run.SceneResID), 0),
			OX: m.OX, OY: m.OY, Side: m.Side}
	}
	if found == nil {
		found = []store.ShinyFound{}
	}
	writeJSON(w, map[string]any{
		"ok":        true,
		"run":       run,
		"sceneName": s.db.SceneResName(run.SceneResID),
		"map":       mapInfo,
		"stations":  out,
		"found":     found,
	})
}

// handlePatrolStats 返回巡检汇总,并顺带把最近的发现记录一起给出(异色画廊的数据源)。
//
//	GET /api/script/patrol/stats?limit=200
//
// found 与 run 详情里的同名字段结构一致;limit 控制最近多少条,缺省 200。
// 放在这里而不是单开一个接口:画廊要的永远是「全部批次的最新若干条」,
// 前端进页面本来就要拉一次统计,合成一次请求即可。
func (s *Server) handlePatrolStats(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = min(n, 2000)
		}
	}
	st, err := s.store.QueryPatrolStats()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "统计失败: "+err.Error())
		return
	}
	if st.BySpecies == nil {
		st.BySpecies = []store.PatrolSpeciesCount{}
	}
	found, err := s.store.ListShinyFound(0, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "查询发现记录失败: "+err.Error())
		return
	}
	if found == nil {
		found = []store.ShinyFound{}
	}
	writeJSON(w, map[string]any{
		"ok":         true,
		"totalRuns":  st.TotalRuns,
		"totalShiny": st.TotalShiny,
		"totalGlass": st.TotalGlass,
		"bySpecies":  st.BySpecies,
		"found":      found,
	})
}

// handlePatrolBegin 建一个巡检批次。
//
//	POST /api/script/patrol/begin
//	{"radiusM":150,"sceneResId":10003,"stations":[{"x":..,"y":..,"nArea":..,"nPet":..}]}
//
// stations 一般是把 /plan 的返回原样贴回来(顺序即巡检顺序,idx 由后端按下标重排)。
func (s *Server) handlePatrolBegin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RadiusM    float64 `json:"radiusM"`
		SceneResID int32   `json:"sceneResId"`
		Stations   []struct {
			X     int32   `json:"x"`
			Y     int32   `json:"y"`
			NArea int     `json:"nArea"`
			NPet  int     `json:"nPet"`
			LegM  float64 `json:"legM"`
		} `json:"stations"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	if len(in.Stations) == 0 {
		writeJSONError(w, http.StatusBadRequest, "stations 不能为空")
		return
	}
	if in.SceneResID == 0 {
		in.SceneResID = 10003
	}
	stations := make([]store.PatrolStation, 0, len(in.Stations))
	for i, st := range in.Stations {
		stations = append(stations, store.PatrolStation{
			Idx: i, X: st.X, Y: st.Y, NArea: st.NArea, NPet: st.NPet, LegM: st.LegM,
		})
	}
	runID, err := s.store.BeginPatrolRun(in.RadiusM, in.SceneResID, stations)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "建批次失败: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true, "runId": runID})
}

// handlePatrolStation 报一站的结果,并把 hits 里的异色/炫彩挑出来入 shiny_found。
//
//	POST /api/script/patrol/station
//	{"runId":3,"idx":5,"status":"found","hitsJson":"{\"pets\":[{...}]}"}
//
// hitsJson 的结构由写入方定义(前端/脚本),后端只认一个形状:
//
//	{"pets":[{species,lv,x,y,z,shiny,glassType,glassValue,mutation}]}
//
// 或直接一个这样的数组。其中 shiny=1 或 glassType>0 的会被记进异色画廊。
// 认不出就当纯文本存着,不影响站点进度。
func (s *Server) handlePatrolStation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RunID    int64  `json:"runId"`
		Idx      int    `json:"idx"`
		Status   string `json:"status"`
		HitsJSON string `json:"hitsJson"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	if in.RunID <= 0 || in.Idx < 0 {
		writeJSONError(w, http.StatusBadRequest, "runId/idx 不合法")
		return
	}
	switch in.Status {
	case "done", "skipped", "found":
	default:
		in.Status = "done"
	}
	if err := s.store.UpdatePatrolStation(in.RunID, in.Idx, in.Status, in.HitsJSON); err != nil {
		writeJSONError(w, http.StatusNotFound, "更新站点失败: "+err.Error())
		return
	}
	n := s.recordPatrolHits(in.RunID, in.Idx, in.HitsJSON)
	writeJSON(w, map[string]any{"ok": true, "recorded": n})
}

// patrolHit 是 hitsJson 里能被识别的单条观测。
type patrolHit struct {
	Species    string `json:"species"`
	Lv         int    `json:"lv"`
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z"`
	Shiny      int    `json:"shiny"`
	GlassType  int    `json:"glassType"`
	GlassValue int    `json:"glassValue"`
	Mutation   int    `json:"mutation"`
}

// recordPatrolHits 把 hits 里的异色/炫彩写进 shiny_found,返回写入条数。
// 同一站重复上报会重复入库(巡检是人工/脚本驱动的,幂等由调用方保证:一站只报一次)。
func (s *Server) recordPatrolHits(runID int64, idx int, hitsJSON string) int {
	if hitsJSON == "" {
		return 0
	}
	var hits []patrolHit
	var wrap struct {
		Pets []patrolHit `json:"pets"`
	}
	if err := json.Unmarshal([]byte(hitsJSON), &hits); err != nil {
		if err2 := json.Unmarshal([]byte(hitsJSON), &wrap); err2 != nil {
			return 0 // 认不出结构:当纯文本存着即可
		}
		hits = wrap.Pets
	}
	n := 0
	for _, h := range hits {
		if h.Shiny == 0 && h.GlassType == 0 {
			continue
		}
		if h.Shiny == 0 && h.Mutation&1 != 0 {
			h.Shiny = 1
		}
		if err := s.store.AddShinyFound(store.ShinyFound{
			RunID: runID, StationIdx: idx, Species: h.Species, Lv: h.Lv,
			X: h.X, Y: h.Y, Z: h.Z, Shiny: h.Shiny, GlassType: h.GlassType,
			GlassValue: h.GlassValue, Mutation: h.Mutation,
		}); err != nil {
			continue
		}
		n++
	}
	if n > 0 {
		_ = s.store.RefreshPatrolCounters(runID)
	}
	return n
}

// handlePatrolEnd 收尾一个批次。
//
//	POST /api/script/patrol/end
//	{"runId":3,"status":"done"}
func (s *Server) handlePatrolEnd(w http.ResponseWriter, r *http.Request) {
	var in struct {
		RunID  int64  `json:"runId"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSONError(w, http.StatusBadRequest, "请求体不是合法 JSON: "+err.Error())
		return
	}
	if in.RunID <= 0 {
		writeJSONError(w, http.StatusBadRequest, "runId 不合法")
		return
	}
	if err := s.store.EndPatrolRun(in.RunID, in.Status); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "收尾失败: "+err.Error())
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}
