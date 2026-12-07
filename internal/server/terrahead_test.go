package server

import "testing"

// terrainAhead 的单测(2026-12-07)。
//
// 不依赖运行中的客户端 —— 直接给坐标和方位, 验证合并进玩家状态的
// 地形风险摘要。
func TestTerrainAhead(t *testing.T) {
	s := newTestServer(t)

	// 已知: 从这里向北 30m 是上坡(实测爬升 7.39m, 最陡 70%)。
	ta := s.terrainAhead("UID:TEST", 602861, 557643, 0, 30)
	if ta == nil {
		t.Skip("地形数据未安装, 跳过")
	}
	t.Logf("北向 30m: verdict=%s drop=%.2f climb=%.2f slope=%.0f%% risks=%d",
		ta.Verdict, ta.DropM, ta.ClimbM, ta.WorstSlopePct, ta.RiskCount)
	if ta.LookM != 30 {
		t.Errorf("LookM 应为 30, 实际 %.1f", ta.LookM)
	}
	if ta.Verdict == "" {
		t.Error("verdict 不应为空")
	}
	if ta.ClimbM <= 0 {
		t.Errorf("北向 30m 应有爬升, 实际 %.2f", ta.ClimbM)
	}

	// 东向: 实测最陡 62%
	ta2 := s.terrainAhead("UID:TEST", 602861, 557643, 90, 30)
	if ta2 != nil {
		t.Logf("东向 30m: verdict=%s slope=%.0f%%", ta2.Verdict, ta2.WorstSlopePct)
	}
}

// 验证 terrainAhead 与 ProbePath 用的是同一套判据(同距离下必须一致)。
//
// 注意: 探测距离不同 -> 覆盖的路段不同 -> 最陡段自然可能不同。
// 所以必须用**相同距离**比较。
func TestTerrainAheadMatchesProbe(t *testing.T) {
	s := newTestServer(t)
	const lookM = 100.0
	// 用同一个入口 ProbePathBearing —— 它才是 terrainAhead 实际走的路径。
	res := ProbePathBearing(602861, 557643, 0, lookM, 200, nil)
	if res == nil {
		t.Skip("地形数据未安装, 跳过")
	}
	ta := s.terrainAhead("UID:TEST", 602861, 557643, 0, lookM)
	if ta == nil {
		t.Fatal("terrainAhead 返回 nil")
	}
	if ta.Verdict != res.Verdict {
		t.Errorf("verdict 不一致: terrainAhead=%s ProbePath=%s", ta.Verdict, res.Verdict)
	}
	if ta.WorstSlopePct != res.WorstSlopePct {
		t.Errorf("worstSlopePct 不一致: terrainAhead=%.2f ProbePath=%.2f (同探 %gm)",
			ta.WorstSlopePct, res.WorstSlopePct, lookM)
	}
	if ta.DropM != res.MaxDrop {
		t.Errorf("maxDrop 不一致: %.2f vs %.2f", ta.DropM, res.MaxDrop)
	}
	t.Logf("一致: verdict=%s slope=%.0f%% drop=%.2f", res.Verdict, res.WorstSlopePct, res.MaxDrop)
}