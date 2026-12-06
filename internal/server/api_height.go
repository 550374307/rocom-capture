package server

import (
	"math"
	"net/http"
	"strconv"

"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 真实地形高度查询(2026-12-06 接入)。
//
// 数据是 UE Landscape 高度图解出来的 2521×2395 网格(间距 2m, 精度 1.5625cm),
// 详见 docs/TERRAIN_BREAKTHROUGH.md。用途: 跑图前判断前方有没有悬崖/陡坡。
//
//	GET /api/terrain/height?x=435893&y=701639
//	  → {z, slope, dzdx, dzdy, minz, maxz}
//
//	GET /api/terrain/profile?x=&y=&brg=0&dist=3000
//	  → {samples:[{d,z,drop}], maxDrop, maxDropDist}
//
// 坐标是世界坐标厘米。

// handleTerrainHeight 查询某点的地形高度与坡度。
func (s *Server) handleTerrainHeight(w http.ResponseWriter, r *http.Request) {
	hf := gamedata.LoadHeightField()
	if hf == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "地形高度数据未安装(heightfield.raw)")
		return
	}
	q := r.URL.Query()
	x, err1 := strconv.ParseInt(q.Get("x"), 10, 32)
	y, err2 := strconv.ParseInt(q.Get("y"), 10, 32)
	if err1 != nil || err2 != nil {
		writeJSONError(w, http.StatusBadRequest, "x 与 y 必填(世界坐标厘米)")
		return
	}
	z, ok := hf.ZAtCm(int32(x), int32(y))
	if !ok {
		writeJSONError(w, http.StatusNotFound, "该点不在高度图范围内")
		return
	}
	slope, hasSlope := hf.SlopeAtCm(int32(x), int32(y))
	out := map[string]any{
		"x": x, "y": y, "z": z,
		"minz": hf.MinZ(), "maxz": hf.MaxZ(),
	}
	if hasSlope {
		out["slope"] = math.Round(slope*1000) / 1000
	}
	writeJSON(w, out)
}

// handleTerrainProfile 沿某方位采样高度, 用于看前方有没有悬崖。
//
//	GET /api/terrain/profile?x=&y=&brg=0&dist=3000
//
// brg 是方位角(度), 0=世界+X 方向(与角色朝向 heading 同坐标系)。
func (s *Server) handleTerrainProfile(w http.ResponseWriter, r *http.Request) {
	hf := gamedata.LoadHeightField()
	if hf == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "地形高度数据未安装(heightfield.raw)")
		return
	}
	q := r.URL.Query()
	x, err1 := strconv.ParseInt(q.Get("x"), 10, 32)
	y, err2 := strconv.ParseInt(q.Get("y"), 10, 32)
	if err1 != nil || err2 != nil {
		writeJSONError(w, http.StatusBadRequest, "x 与 y 必填(世界坐标厘米)")
		return
	}
	brg := 0.0
	if v := q.Get("brg"); v != "" {
		brg, _ = strconv.ParseFloat(v, 64)
	}
	dist := int32(3000)
	if v := q.Get("dist"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 20000 {
			dist = int32(n)
		}
	}
	prof := hf.ProfileCm(int32(x), int32(y), brg, dist)
	if len(prof) == 0 {
		writeJSONError(w, http.StatusNotFound, "该方向无高度数据")
		return
	}
	base := prof[0]
	type pt struct {
		D    int32 `json:"d"`
		Z    int32 `json:"z"`
		Drop int32 `json:"drop"`
	}
	samples := make([]pt, 0, len(prof))
	step := int32(200) // 网格间距
	for i, z := range prof {
		samples = append(samples, pt{D: int32(i) * step, Z: z, Drop: base - z})
	}
	maxDrop, maxDist, _ := hf.MaxDropCm(int32(x), int32(y), brg, dist)
	writeJSON(w, map[string]any{
		"x": x, "y": y, "brg": brg, "dist": dist,
		"samples":   samples,
		"maxDrop":   math.Round(maxDrop*100) / 100,
		"maxDropDist": maxDist,
	})
}