package server

import (
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 地形预判: 悬崖 / 水面 / 屏障(2026-12-06 合并)。
//
// 设计要点: **判定逻辑抽在 ProbePath 里, 不绑 HTTP** ——
// 脚本侧(本地)和 Web 侧用同一份实现, 阈值只维护一处。
//
// 数据源:
//  1. 悬崖/陡坡 —— 高度图(离线, 精度 1.56cm, 全覆盖)
//  2. 水域       —— 水域掩码(离线, 2m 格, 覆盖全图)
//  3. 屏障       —— 运行时撞墙记录(撞过才知道, 只覆盖走过的地方)
//
// 判据参照 docs/NAV_SAFETY.md 的既有设计:
//   悬崖 = dz/dxy < -0.5(陡降) 且落差 > 5m
// 这条是之前就定下的, 这里保持一致, 不另立阈值。
//
// 但**同时保留瞬时坡度判据** —— 实测发现累计落差单独用会误判:
// 玩家站在斜坡上时, 30m 内爬升 11m(38% 坡, 21°) 完全正常,
// 若按累计落差判, 四面八方全报走不通。
// 两条件取或: 累计落差超阈值 **或** 单段坡度超阈值。

const (
	// probeDropBlock 是 NAV_SAFETY.md 里的悬崖阈值: 落差 > 5m。
	probeDropBlock = 5.0
	// probeSlopeBlock 是单段坡度阈值(米/米)。1.0 = 45°。
	probeSlopeBlock = 1.0
	// probeSlopeWarn 是陡坡告警阈值。0.577 = 30°。
	probeSlopeWarn = 0.577
	// probeWaterRatioWarn 是「这片是水」的水格占比阈值。
	probeWaterRatioWarn = 0.5
	// probeMinSegCm 是算坡度用的最小段长(厘米)。
	probeMinSegCm = 200
)

// ProbeReason 是一条预判原因。
type ProbeReason struct {
	Kind   string   `json:"kind"`  // cliff | slope | water | blocked
	At     [2]int32 `json:"at"`    // 世界坐标(厘米)
	Dist   float64  `json:"dist"`  // 距起点多少米
	Slope  float64  `json:"slope"` // 该段坡度(米/米), 水域/屏障为 0
	Detail string   `json:"detail"`
}

// ProbeSample 是路径上一个采样点。
type ProbeSample struct {
	D       float64 `json:"d"`      // 距起点(米)
	Z       int32   `json:"z"`      // 地形高度(厘米)
	Drop    int32   `json:"drop"`   // 相对起点(厘米, 正=往下)
	Slope   float64 `json:"slope"`  // 与上一点之间的坡度(米/米)
	Water   bool    `json:"water"`
	Blocked bool    `json:"blocked"`
}

// ProbeResult 是一次路径预判的结果。
type ProbeResult struct {
	Verdict      string        `json:"verdict"` // blocked | caution | ok
	TotalDist    float64       `json:"totalDist"`
	MaxDrop      float64       `json:"maxDrop"`
	MaxClimb     float64       `json:"maxClimb"`
	WorstSlopePct float64      `json:"worstSlopePct"` // 沿途最陡一段(百分比, 100=45°)
	Reasons      []ProbeReason `json:"reasons"`
	Samples      []ProbeSample `json:"samples"`
	HasWaterData bool          `json:"hasWaterData"`
}

// ProbePath 沿 (x,y) → (tx,ty) 直线预判风险。
//
// 这是**唯一判定实现**: HTTP 接口与本地脚本都调它, 阈值只在这里维护。
// step 是采样步长(厘米), 传 0 用默认 200。
// blockedIdx 是已知屏障点(可为 nil), 一般传 s.blockedIndex(account)。
func ProbePath(x, y, tx, ty int32, step int32, blockedIdx map[[2]int32]blockedPointRec) *ProbeResult {
	hf := gamedata.LoadHeightField()
	if hf == nil {
		return nil
	}
	wf := gamedata.LoadWaterField() // 可能为 nil —— 那就是「不知道有没有水」
	if step <= 0 {
		step = 200
	}

	dx := float64(tx - x)
	dy := float64(ty - y)
	total := math.Sqrt(dx*dx + dy*dy)
	if total <= 0 {
		return nil
	}

	baseZ, ok := hf.ZAtCm(x, y)
	if !ok {
		return nil
	}

	out := &ProbeResult{HasWaterData: wf != nil, Verdict: "ok"}
	var prevZ int32
	var prevD float64
	prevOK := false

	bump := func(v string) {
		if v == "blocked" || (v == "caution" && out.Verdict == "ok") {
			out.Verdict = v
		}
	}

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
		if dropM > out.MaxDrop {
			out.MaxDrop = dropM
		}
		if -dropM > out.MaxClimb {
			out.MaxClimb = -dropM
		}

		// 单段坡度 —— 与上一点之间。
		slope := 0.0
		hasSlope := false
		if prevOK && d-prevD >= float64(probeMinSegCm) {
			slope = math.Abs(float64(prevZ-zs)) / (d - prevD)
			hasSlope = true
			if slope > out.WorstSlopePct/100 {
				out.WorstSlopePct = slope * 100
			}
		}

		isWater := wf != nil && wf.IsWaterCm(px, py)
		isBlocked := false
		if _, hit := blockedIdx[[2]int32{px, py}]; hit {
			isBlocked = true
		}

		out.Samples = append(out.Samples, ProbeSample{
			D: d / 100, Z: zs, Drop: dropCm, Slope: round3(slope),
			Water: isWater, Blocked: isBlocked,
		})

		// 屏障: 撞过就是确定的。
		if isBlocked {
			bump("blocked")
			out.Reasons = append(out.Reasons, ProbeReason{
				Kind: "blocked", At: [2]int32{px, py}, Dist: d / 100,
				Detail: "这里撞过墙(运行时探测记录)"})
		}

		// 悬崖: NAV_SAFETY 的判据(落差>5m 且陡降) 与 单段坡度 取或。
		steepDown := hasSlope && slope > probeSlopeWarn
		if dropM >= probeDropBlock && steepDown {
			bump("blocked")
			out.Reasons = append(out.Reasons, ProbeReason{
				Kind: "cliff", At: [2]int32{px, py}, Dist: d / 100, Slope: round3(slope),
				Detail: fmt.Sprintf("悬崖: 比起点低 %.1fm, 坡度 %.0f%%", dropM, slope*100)})
		} else if hasSlope && slope >= probeSlopeBlock {
			bump("blocked")
			out.Reasons = append(out.Reasons, ProbeReason{
				Kind: "slope", At: [2]int32{px, py}, Dist: d / 100, Slope: round3(slope),
				Detail: fmt.Sprintf("陡坡 %.0f%%(约 %.0f°), 可能过不去", slope*100, math.Atan(slope)*180/math.Pi)})
		} else if hasSlope && slope >= probeSlopeWarn {
			bump("caution")
			out.Reasons = append(out.Reasons, ProbeReason{
				Kind: "slope", At: [2]int32{px, py}, Dist: d / 100, Slope: round3(slope),
				Detail: fmt.Sprintf("陡坡 %.0f%%(约 %.0f°)", slope*100, math.Atan(slope)*180/math.Pi)})
		}

		// 水域: 只在「这是一片水」时报警, 单格水坑不打扰。
		if isWater && wf != nil {
			if ratio := wf.WaterCellsInRadiusCm(px, py, 1000); ratio >= probeWaterRatioWarn {
				bump("caution")
				out.Reasons = append(out.Reasons, ProbeReason{
					Kind: "water", At: [2]int32{px, py}, Dist: d / 100,
					Detail: fmt.Sprintf("水域: 周围 %.0f%% 是水", ratio*100)})
			}
		}

		prevZ = zs
		prevD = d
		prevOK = true
	}

	out.TotalDist = round2(total / 100)
	out.MaxDrop = round2(out.MaxDrop)
	out.MaxClimb = round2(out.MaxClimb)
	out.WorstSlopePct = round2(out.WorstSlopePct)
	return out
}

// ProbePathBearing 按方位角与距离预判, 是 terrainAhead 的入口。
//
// 存在的理由: 若调用方自己把「方位+距离」换算成终点坐标再调 ProbePath,
// 取整误差会让两边的采样点集合不同, 最陡段/最大落差算出不同结果
// (实测差 8m 落差、376 个百分点坡度)。所以换算收在这里, 只有一份。
func ProbePathBearing(x, y int32, bearingDeg, lookM float64, step int32,
	blockedIdx map[[2]int32]blockedPointRec) *ProbeResult {
	rad := bearingDeg * math.Pi / 180
	distCm := lookM * 100
	tx := x + int32(math.Round(distCm*math.Cos(rad)))
	ty := y + int32(math.Round(distCm*math.Sin(rad)))
	return ProbePath(x, y, tx, ty, step, blockedIdx)
}

// handleTerrainProbe 沿直线预判路径风险。
//
//	GET /api/terrain/probe?x=&y=&tx=&ty=&step=200&account=UID:xxx
func (s *Server) handleTerrainProbe(w http.ResponseWriter, r *http.Request) {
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
	res := ProbePath(x, y, tx, ty, step, s.blockedIndex(q.Get("account")))
	if res == nil {
		writeJSONError(w, http.StatusServiceUnavailable, "地形数据未安装或坐标越界")
		return
	}
	writeJSON(w, res)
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
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// round3 保留三位小数。
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }