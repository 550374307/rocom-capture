package server

import (
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 统一路径预判(2026-12-06 合并三种判定)。
//
// 把三份数据合成一次调用, 回答「这段路能不能走、哪里要绕」:
//
//  1. 悬崖/陡坡 —— 高度图(离线, 精度 1.56cm, 全覆盖)
//  2. 水域       —— 水域掩码(离线, 2m 格, 覆盖全图)
//  3. 屏障       —— 运行时撞墙记录(撞过才知道, 只覆盖走过的地方)
//
// **判定用瞬时坡度, 不用相对起点的累计落差** —— 这是实测校准出来的:
// 玩家站在斜坡上时, 30m 内爬升 11m(38% 坡, 约 21°) 完全正常可走;
// 若按「相对起点高 8m 就 blocked」判, 站在坡上时**四面八方全报走不通**
// (实测四个方向全 blocked, 明显不合理)。
//
// 真正的悬崖是相邻两点间骤然下坠: 正北 100m 处 5m 内掉 24m(480% 坡)。
// 所以判据是**每段自身的坡度**, 阈值按「角色能不能过」定:
//   坡度 > 100% (45°)  → 悬崖/爬不上去, blocked
//   坡度 > 57.7% (30°) → 陡坡, caution
//
// 累计落差只作为**参考信息**返回(maxDrop/maxClimb), 不参与 verdict。
//
//	GET /api/terrain/probe?x=&y=&tx=&ty=&step=200&account=UID:xxx
//	  → {verdict, totalDist, maxDrop, maxClimb, reasons, samples, hasWaterData}

const (
	// probeSlopeBlock 是「过不去」的坡度阈值(米/米, 即 tan)。1.0 = 45°。
	probeSlopeBlock = 1.0
	// probeSlopeWarn 是「陡坡」告警阈值。0.577 = 30°。
	probeSlopeWarn = 0.577
	// probeWaterRatioWarn 是「这片是水」的水格占比阈值。
	probeWaterRatioWarn = 0.5
	// probeMinSegCm 是算坡度用的最小段长(厘米)。太短的段坡度噪声大。
	probeMinSegCm = 200
)

// ProbeReason 是一条预判原因。
type ProbeReason struct {
	Kind   string   `json:"kind"`   // cliff | slope | water | blocked
	At     [2]int32 `json:"at"`     // 世界坐标(厘米)
	Dist   float64  `json:"dist"`   // 距起点多少米
	Slope  float64  `json:"slope"`  // 该段坡度(米/米), 水域/屏障为 0
	Detail string   `json:"detail"`
}

// ProbeSample 是路径上一个采样点。
type ProbeSample struct {
	D       float64 `json:"d"`       // 距起点(米)
	Z       int32   `json:"z"`       // 地形高度(厘米)
	Drop    int32   `json:"drop"`    // 相对起点(厘米, 正=往下)
	Slope   float64 `json:"slope"`   // 与上一点之间的坡度(米/米)
	Water   bool    `json:"water"`
	Blocked bool    `json:"blocked"`
}

// handleTerrainProbe 沿直线预判路径风险。
func (s *Server) handleTerrainProbe(w http.ResponseWriter, r *http.Request) {
	hf := gamedata.LoadHeightField()
	if hf == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "地形高度数据未安装(heightfield.raw)")
		return
	}
	wf := gamedata.LoadWaterField() // 可能为 nil —— 那就是「不知道有没有水」
	q := r.URL.Query()
	parse := func(k string) (int32, error) {
		v, err := strconv.ParseInt(q.Get(k), 10, 32)
		return int32(v), err
	}
	x, e1 := parse("x")
	y, e2 := parse("y")
	tx, e3 := parse("tx")
	ty, e4 := parse("ty")
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		writeJSONError(w, http.StatusBadRequest, "x/y/tx/ty 必填(世界坐标厘米)")
		return
	}
	step := int32(200)
	if v := q.Get("step"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 100 && n <= 1000 {
			step = int32(n)
		}
	}

	dx := float64(tx - x)
	dy := float64(ty - y)
	total := math.Sqrt(dx*dx + dy*dy)
	if total <= 0 {
		writeJSONError(w, http.StatusBadRequest, "起点与终点相同")
		return
	}

	baseZ, hasBase := hf.ZAtCm(x, y)
	if !hasBase {
		writeJSONError(w, http.StatusNotFound, "起点不在高度图范围内")
		return
	}

	blockedIdx := s.blockedIndex(q.Get("account"))

	var samples []ProbeSample
	var reasons []ProbeReason
	maxDrop := 0.0
	maxClimb := 0.0
	verdict := "ok"
	// worstSlope 记录沿途最陡的一段, 供调用方判断难度。
	worstSlope := 0.0

	bump := func(v string) {
		if v == "blocked" || (v == "caution" && verdict == "ok") {
			verdict = v
		}
	}

	var prevZ int32
	var prevD float64
	prevOK := false

	for d := float64(0); d <= total; d += float64(step) {
		t := d / total
		px := int32(math.Round(float64(x) + dx*t))
		py := int32(math.Round(float64(y) + dy*t))
		zs, ok := hf.ZAtCm(px, py)
		if !ok {
			continue
		}
		dropCm := baseZ - zs
		dropM := float64(dropCm) / 100.0
		if dropM > maxDrop {
			maxDrop = dropM
		}
		if -dropM > maxClimb {
			maxClimb = -dropM
		}

		// 与上一点之间的坡度 —— 这才是判定依据。
		slope := 0.0
		hasSlope := false
		if prevOK && d > 0 {
			segCm := d - (prevD)
			if segCm >= float64(probeMinSegCm) {
				slope = math.Abs(float64(prevZ-zs)) / segCm
				hasSlope = true
				if slope > worstSlope {
					worstSlope = slope
				}
			}
		}

		isWater := false
		if wf != nil {
			isWater = wf.IsWaterCm(px, py)
		}
		isBlocked := false
		if _, hit := blockedIdx[[2]int32{px, py}]; hit {
			isBlocked = true
		}

		samples = append(samples, ProbeSample{
			D: d / 100, Z: zs, Drop: dropCm,
			Slope: round3(slope), Water: isWater, Blocked: isBlocked,
		})

		if isBlocked {
			bump("blocked")
			reasons = append(reasons, ProbeReason{Kind: "blocked", At: [2]int32{px, py}, Dist: d / 100,
				Detail: "这里撞过墙(运行时探测记录)"})
		}

		if hasSlope {
			if slope >= probeSlopeBlock {
				bump("blocked")
				kind := "slope"
				detail := fmt.Sprintf("陡坡 %.0f%%(约 %.0f°), 可能过不去", slope*100, math.Atan(slope)*180/math.Pi)
				if dropM > 0 && slope*float64(step)/100 >= 3 {
					kind = "cliff"
					detail = fmt.Sprintf("悬崖: %.0fm 内掉 %.1fm (坡度 %.0f%%)",
						float64(step)/100, slope*float64(step)/100, slope*100)
				}
				reasons = append(reasons, ProbeReason{Kind: kind, At: [2]int32{px, py}, Dist: d / 100,
					Slope: round3(slope), Detail: detail})
			} else if slope >= probeSlopeWarn {
				bump("caution")
				reasons = append(reasons, ProbeReason{Kind: "slope", At: [2]int32{px, py}, Dist: d / 100,
					Slope: round3(slope),
					Detail: fmt.Sprintf("陡坡 %.0f%%(约 %.0f°)", slope*100, math.Atan(slope)*180/math.Pi)})
			}
		}

		if isWater {
			ratio := 0.0
			if wf != nil {
				ratio = wf.WaterCellsInRadiusCm(px, py, 1000)
			}
			if ratio >= probeWaterRatioWarn {
				bump("caution")
				reasons = append(reasons, ProbeReason{Kind: "water", At: [2]int32{px, py}, Dist: d / 100,
					Detail: fmt.Sprintf("水域: 周围 %.0f%% 是水", ratio*100)})
			}
		}

		prevZ = zs
		prevD = d
		prevOK = true
	}

	writeJSON(w, map[string]any{
		"verdict":      verdict,
		"totalDist":    round2(total / 100),
		"maxDrop":      round2(maxDrop),
		"maxClimb":     round2(maxClimb),
		// worstSlopePct 是沿途最陡一段的坡度百分比(100 = 45°)。
		"worstSlopePct": round2(worstSlope * 100),
		"reasons":      reasons,
		"samples":      samples,
		"hasWaterData": wf != nil,
	})
}

// blockedIndex 把该账号的阻挡点转成 map, 供快速查。
func (s *Server) blockedIndex(account string) map[[2]int32]blockedPointRec {
	pts := s.BlockedPoints(account)
	if len(pts) == 0 {
		return nil
	}
	out := make(map[[2]int32]blockedPointRec, len(pts))
	for _, p := range pts {
		out[[2]int32{p.X, p.Y}] = p
	}
	return out
}

// round2 保留两位小数。
func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

// round3 保留三位小数。
func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
}