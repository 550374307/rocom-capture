package server

import (
	"math"
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 水域查询(2026-12-06 接入)。
//
// 数据是 UE 大世界瓦片关卡里的水面 Actor 导出的掩码, 与高度图同坐标系。
// 用途: 跑图前判断路径上有没有水要绕开。
//
//	GET /api/terrain/water?x=&y=&r=2000
//	  → {water: bool, ratio: 0.42}
//
//	GET /api/terrain/water/path?x=&y=&brg=0&dist=3000
//	  → {hit: bool, at: {x,y}, atDist: 1200}

// handleTerrainWater 查询某点是否在水域, 以及周围水域占比。
func (s *Server) handleTerrainWater(w http.ResponseWriter, r *http.Request) {
	wf := gamedata.LoadWaterField()
	if wf == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "水域数据未安装(waterfield.raw)")
		return
	}
	q := r.URL.Query()
	x, err1 := strconv.ParseInt(q.Get("x"), 10, 32)
	y, err2 := strconv.ParseInt(q.Get("y"), 10, 32)
	if err1 != nil || err2 != nil {
		writeJSONError(w, http.StatusBadRequest, "x 与 y 必填(世界坐标厘米)")
		return
	}
	rad := int32(2000)
	if v := q.Get("r"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 20000 {
			rad = int32(n)
		}
	}
	writeJSON(w, map[string]any{
		"x": x, "y": y,
		"water": wf.IsWaterCm(int32(x), int32(y)),
		"ratio": math.Round(wf.WaterCellsInRadiusCm(int32(x), int32(y), rad)*1000) / 1000,
	})
}

// handleTerrainWaterPath 判断某方向的路段上有没有水。
func (s *Server) handleTerrainWaterPath(w http.ResponseWriter, r *http.Request) {
	wf := gamedata.LoadWaterField()
	if wf == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "水域数据未安装(waterfield.raw)")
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
	hit, hx, hy := wf.WaterAlongCm(int32(x), int32(y), brg, dist, 200)
	out := map[string]any{"x": x, "y": y, "brg": brg, "dist": dist, "hit": hit}
	if hit {
		out["at"] = map[string]any{"x": hx, "y": hy}
		ddx := float64(hx - int32(x))
		ddy := float64(hy - int32(y))
		out["atDist"] = int(math.Sqrt(ddx*ddx + ddy*ddy))
	}
	writeJSON(w, out)
}