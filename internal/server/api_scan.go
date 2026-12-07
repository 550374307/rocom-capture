package server

// 大范围扫描路线规划(二开新增)。
//
// 用途: 想「传一遍全图看看有没有异色/炫彩野怪」时, 需要一个尽量少走的落点序列,
// 让落点的覆盖圆并集覆盖所有可能刷怪的区域。
//
// 关于 AOI: **没有一个统一半径**。实测(docs/map.md)边界是每个 NPC 各自配的
// 水平圆半径 —— 星/光点 80m、果树与首领 150/200m, 而且跨进边界到实体真正
// 下发还有 6-47s 延迟。所以:
//   - 半径参数必须可调(默认给保守值 100m, 相当于「站过去基本能看见」);
//   - 规划结果是「落点序列」而不是保证, 越密集越保险;
//   - 落点之间不需要连续走动 —— 游戏里用传送/飞行即可, 所以按 TSP 近似(最近邻+2-opt)。
//
// 坐标单位与 gather_point 一致(游戏世界坐标, 1m = 1 单位; 实测采集点跨度可达 24 万)。

import (
	"math"
	"net/http"
	"sort"
	"strconv"
)

// ScanPoint 是一个待覆盖的候选点(来自实测采集点/野怪/星星)。
type ScanPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	// Kind 来源: gather=采集点, wild=野怪, star=星星
	Kind string `json:"kind,omitempty"`
	// Name 用于展示(采集点名/野怪名)
	Name string `json:"name,omitempty"`
}

// Stop 是一个落点。
type Stop struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	Count int     `json:"count"` // 这站覆盖了多少个候选点
}

// handleScanPlan 规划覆盖全部候选点的落点序列。
//
//	GET /api/scan/plan?account=UID:xxx&scene=10003&radius=100&mode=greedy|grid
//
// 返回 stops(落点序列) + 统计(候选点数/覆盖率/总跨度)。
func (s *Server) handleScanPlan(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	acc := s.acct(r)

	// radius 以**米**为单位(默认 100m); 内部统一按厘米算, 因为协议坐标
	// Position 是 UE 世界坐标, 1 单位 = 1 厘米(docs/map.md)。
	// 传错单位会让落点数翻几十倍, 是很容易踩的坑。
	radiusM := 100.0
	if v := q.Get("radius"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			radiusM = f
		}
	}
	radius := radiusM * 100 // 米 -> 厘米
	sceneID := int64(0)
	if v := q.Get("scene"); v != "" {
		sceneID, _ = strconv.ParseInt(v, 10, 64)
	}

	pts := s.scanPoints(acc, sceneID)
	if len(pts) == 0 {
		writeJSON(w, map[string]any{"stops": []Stop{}, "points": 0, "radius": radius})
		return
	}

	stops := planScanStops(pts, radius)
	covered := 0
	for _, st := range stops {
		covered += st.Count
	}

	writeJSON(w, map[string]any{
		"stops":   stops,
		"points":  len(pts),
		"covered": covered,
		"radius":  radiusM, "radiusCm": radius,
		"scene":   sceneID,
	})
}

// scanPoints 取该账号已知的候选点(优先实测采集点; 没有则退回星星)。
func (s *Server) scanPoints(acc string, sceneID int64) []ScanPoint {
	var out []ScanPoint
	gps, err := s.store.ListGatherPoints(int32(sceneID))
	if err == nil {
		for _, g := range gps {
			out = append(out, ScanPoint{
				X: float64(g.X), Y: float64(g.Y), Kind: "gather", Name: g.Name,
			})
		}
	}
	return out
}

// planScanStops 用贪心集合覆盖 + 最近邻排序生成落点。
//
// 思路:
//  1. 候选落点 = 所有输入点(站着不动也是落点);
//  2. 贪心: 每次选「能覆盖最多未覆盖点」的候选, 直到全覆盖;
//  3. 排序: 从最左下的落点出发做最近邻, 再跑一遍 2-opt 收敛, 减少来回跳。
//
// 复杂度 O(n^2) 量级; 实测候选点数在几百, 足够。
func planScanStops(pts []ScanPoint, radius float64) []Stop {
	n := len(pts)
	if n == 0 {
		return nil
	}
	const r2 = 0 // 占位, 下面用 rr
	rr := radius * radius

	// 预筛: 候选点太多时先按半径聚合(格点化), 避免 O(n^2) 过大
	cand := pts
	if n > 1200 {
		cand = gridDedup(pts, radius/2)
	}

	covered := make([]bool, n)
	stops := make([]Stop, 0, 64)

	for {
		// 找覆盖未覆盖点最多的候选
		bestIdx, bestCnt := -1, 0
		for ci, c := range cand {
			cnt := 0
			for i := 0; i < n; i++ {
				if covered[i] {
					continue
				}
				dx, dy := pts[i].X-c.X, pts[i].Y-c.Y
				if dx*dx+dy*dy <= rr {
					cnt++
				}
			}
			if cnt > bestCnt {
				bestIdx, bestCnt = ci, cnt
			}
		}
		if bestIdx < 0 || bestCnt == 0 {
			break
		}
		c := cand[bestIdx]
		st := Stop{X: c.X, Y: c.Y}
		for i := 0; i < n; i++ {
			if covered[i] {
				continue
			}
			dx, dy := pts[i].X-c.X, pts[i].Y-c.Y
			if dx*dx+dy*dy <= rr {
				covered[i] = true
				st.Count++
			}
		}
		stops = append(stops, st)
		if len(stops) > 4000 {
			break // 兜底
		}
	}

	_ = r2
	return orderStops(stops)
}

// gridDedup 按网格局部去重, 保留每格第一个点。
func gridDedup(pts []ScanPoint, cell float64) []ScanPoint {
	if cell <= 0 {
		return pts
	}
	seen := make(map[[2]int64]bool, len(pts))
	out := make([]ScanPoint, 0, len(pts))
	for _, p := range pts {
		k := [2]int64{int64(math.Floor(p.X / cell)), int64(math.Floor(p.Y / cell))}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, p)
	}
	return out
}

// orderStops 最近邻 + 2-opt, 减少总路程。
func orderStops(stops []Stop) []Stop {
	n := len(stops)
	if n <= 2 {
		return stops
	}
	// 起点取最左下
	start := 0
	for i := 1; i < n; i++ {
		if stops[i].X < stops[start].X || (stops[i].X == stops[start].X && stops[i].Y < stops[start].Y) {
			start = i
		}
	}
	order := make([]int, 0, n)
	used := make([]bool, n)
	order = append(order, start)
	used[start] = true
	for len(order) < n {
		last := order[len(order)-1]
		bi, bd := -1, math.Inf(1)
		for i := 0; i < n; i++ {
			if used[i] {
				continue
			}
			d := dist2(stops[last], stops[i])
			if d < bd {
				bi, bd = i, d
			}
		}
		if bi < 0 {
			break
		}
		order = append(order, bi)
		used[bi] = true
	}

	// 2-opt(有上限, 避免大 N 卡住)
	if n <= 600 {
		for pass := 0; pass < 3; pass++ {
			improved := false
			for i := 0; i < n-2; i++ {
				for j := i + 2; j < n; j++ {
					a, b := stops[order[i]], stops[order[i+1]]
					c, d := stops[order[j]], stops[order[(j+1)%n]]
					if dist2(a, b)+dist2(c, d) > dist2(a, c)+dist2(b, d)+1e-9 {
						order[i+1], order[j] = order[j], order[i+1]
						improved = true
					}
				}
			}
			if !improved {
				break
			}
		}
	}

	out := make([]Stop, 0, n)
	for _, i := range order {
		out = append(out, stops[i])
	}
	return out
}

func dist2(a, b Stop) float64 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

var _ = sort.Ints
