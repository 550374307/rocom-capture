package server

import "testing"

// 安全决策层的单测(2026-12-07)。
//
// 核心测的是 PREVENT_FALL.md 的约束: 悬崖/水域的预骑动作只能在**地面**执行,
// 空中无法召唤/起飞。这条如果判错, 策略会在空中发一个执行不了的动作, 角色摔死。
func TestSafetyAdvice_CliffOnGround(t *testing.T) {
	ta := &TerrainAhead{
		Verdict: "blocked",
		FirstRisk: &ProbeReason{Kind: "cliff", Dist: 12, Detail: "悬崖: 比起点低 24.0m"},
	}
	adv := SafetyAdviceOf(ta, 1 /*GROUND_STATIC*/, 1.0, true, false)

	if !adv.CanPreRide {
		t.Error("在地面时 CanPreRide 应为 true")
	}
	if len(adv.Actions) == 0 || adv.Actions[0].Kind != ActPreRideFly {
		t.Fatalf("地面遇悬崖应首推 pre_ride_fly, 实际 %+v", adv.Actions)
	}
	if !adv.Actions[0].MustOnGround {
		t.Error("pre_ride_fly 必须标 MustOnGround")
	}
	if adv.Actions[0].Urgency != "critical" {
		t.Errorf("悬崖应为 critical, 实际 %s", adv.Actions[0].Urgency)
	}
	t.Logf("地面+悬崖 → %s (mustOnGround=%v)", adv.Actions[0].Kind, adv.Actions[0].MustOnGround)
}

func TestSafetyAdvice_CliffInAir(t *testing.T) {
	ta := &TerrainAhead{
		Verdict: "blocked",
		FirstRisk: &ProbeReason{Kind: "cliff", Dist: 12},
	}
	// 已在滑翔(6) —— 此时不能预骑。
	adv := SafetyAdviceOf(ta, 6 /*FLY_GLIDING*/, 0.8, true, false)

	if adv.CanPreRide {
		t.Error("在空中时 CanPreRide 必须为 false")
	}
	for _, a := range adv.Actions {
		if a.Kind == ActPreRideFly {
			t.Fatal("空中不能给 pre_ride_fly —— 这是执行不了的动作")
		}
	}
	if len(adv.Actions) == 0 || adv.Actions[0].Kind != ActTurnAway {
		t.Fatalf("空中遇悬崖应改为转向绕开, 实际 %+v", adv.Actions)
	}
	t.Logf("空中+悬崖 → %s", adv.Actions[0].Kind)
}

func TestSafetyAdvice_Falling(t *testing.T) {
	// FLY_DOWN(5) = 正在下坠。PREVENT_FALL 明确这是不可恢复状态。
	adv := SafetyAdviceOf(nil, 5, 0.5, true, false)
	if len(adv.Actions) == 0 || adv.Actions[0].Kind != ActWaitLanding {
		t.Fatalf("下坠应首推 wait_landing, 实际 %+v", adv.Actions)
	}
	if adv.Actions[0].Urgency != "critical" {
		t.Error("下坠应为 critical")
	}
	t.Logf("下坠 → %s", adv.Actions[0].Kind)
}

func TestSafetyAdvice_Swimming(t *testing.T) {
	// SWIM_MOVE(8) = 正在游。落水不自动上岸。
	adv := SafetyAdviceOf(nil, 8, 0.6, true, false)
	if len(adv.Actions) == 0 || adv.Actions[0].Kind != ActSwimToLand {
		t.Fatalf("游泳应首推 swim_to_land, 实际 %+v", adv.Actions)
	}
	if !adv.InWater {
		t.Error("InWater 应为 true")
	}
	t.Logf("游泳 → %s", adv.Actions[0].Kind)
}

func TestSafetyAdvice_LowStamina(t *testing.T) {
	// 体力 8% = 危急
	adv := SafetyAdviceOf(nil, 6, 0.08, true, false)
	found := false
	for _, a := range adv.Actions {
		if a.Kind == ActGroundRest && a.Urgency == "critical" {
			found = true
		}
	}
	if !found {
		t.Fatalf("体力 8%% 应给 critical 的 ground_rest, 实际 %+v", adv.Actions)
	}
	t.Logf("体力 8%% → %+v", adv.Actions)
}

func TestSafetyAdvice_OK(t *testing.T) {
	// 一切正常: 应给 none/low。
	adv := SafetyAdviceOf(&TerrainAhead{Verdict: "ok"}, 2, 1.0, true, false)
	if len(adv.Actions) != 1 || adv.Actions[0].Kind != ActNone {
		t.Fatalf("正常时应只有 none, 实际 %+v", adv.Actions)
	}
	if adv.Actions[0].Urgency != "low" {
		t.Error("none 应为 low")
	}
}

func TestSafetyAdvice_UrgencyOrder(t *testing.T) {
	// 同时有 cliffs 与低体力: critical 必须排在前面。
	ta := &TerrainAhead{FirstRisk: &ProbeReason{Kind: "cliff"}}
	adv := SafetyAdviceOf(ta, 1, 0.09, true, false)
	order := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
	prev := -1
	for _, a := range adv.Actions {
		if order[a.Urgency] < prev {
			t.Fatalf("排序错误: %+v", adv.Actions)
		}
		prev = order[a.Urgency]
	}
	t.Logf("排序正确: %d 条", len(adv.Actions))
}