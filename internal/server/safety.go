package server

// 安全决策层(2026-12-07 接入地形预判)。
//
// 把「前方有什么」翻译成「现在该做什么」。判据与动作严格遵循:
//   docs/NAV_SAFETY.md  —— 状态机与七项检查
//   docs/PREVENT_FALL.md —— 防摔死的关键修正
//
// **PREVENT_FALL.md 的核心约束**:
//   空中无法召唤精灵、无法空中起飞。
//   所以悬崖必须**还在地面时**就预骑起飞, 等下坠了再召唤是执行不了的动作。
//   同理水域必须在岸上预骑水系坐骑 —— 落水不自动上岸, 体力归零直接淹死。
//
// 因此本层输出的 action 里, 凡是「预骑/起飞」类动作都带 MustOnGround 标记:
// 调用方若发现已经不在地面, 这些动作**不可执行**, 只能走 fallback。

// SafetyAction 是一条动作建议。
type SafetyAction struct {
	// Kind 是动作类型。
	Kind string `json:"kind"`
	// Urgency: critical(立即) | high(本轮处理) | medium(下轮) | low(仅提示)
	Urgency string `json:"urgency"`
	// MustOnGround 为 true 表示这个动作只能在地面做(空中无法召唤/起飞)。
	// 调用方必须先看 moveMode 是否地面, 否则执行了也没用。
	MustOnGround bool `json:"mustOnGround"`
	// Reason 是人读的原因。
	Reason string `json:"reason"`
	// Fallback 是 MustOnGround 但当前不在地面时的替代动作。
	Fallback string `json:"fallback,omitempty"`
}

// 动作类型常量(供脚本侧 switch)。
const (
	ActPreRideFly   = "pre_ride_fly"   // 地面预骑飞行精灵再连跳起飞
	ActPreRideSwim  = "pre_ride_swim"  // 地面预骑水系坐骑
	ActSwimToLand   = "swim_to_land"   // 已落水: 朝最近干燥格游
	ActWaitLanding  = "wait_landing"   // 已在下坠: 只能等落地
	ActTurnAway     = "turn_away"      // 换方向绕开
	ActSideStep     = "side_step"      // 侧移试探
	ActGroundRest   = "ground_rest"    // 地面待机回体力
	ActEscapeBattle = "escape_battle"  // 逃跑
	ActNone         = "none"
)

// 地面移动模式(1=STATIC 2=MOVE 3=SPURT)。其余都是空中/水中/攀爬。
func isGroundMode(m int32) bool {
	return m == 1 || m == 2 || m == 3
}

// 飞行模式(4=FLY_UP 5=FLY_DOWN 6=FLY_GLIDING 7=FLY_STATIC)。
func isFlyMode(m int32) bool {
	return m >= 4 && m <= 7
}

// 游泳模式(8/9/10)。
func isSwimMode(m int32) bool {
	return m >= 8 && m <= 10
}

// SafetyAdvice 综合地形与状态给出动作建议。
type SafetyAdvice struct {
	// Actions 按 Urgency 排序(critical 在前)。
	Actions []SafetyAction `json:"actions"`
	// InAir 为 true 表示当前不在地面 —— 预骑类动作都不可执行。
	InAir bool `json:"inAir"`
	// InWater 为 true 表示正在游泳。
	InWater bool `json:"inWater"`
	// CanPreRide 为 true 表示「预骑/起飞」这类动作现在可执行。
	CanPreRide bool `json:"canPreRide"`
}

// SafetyAdvice 根据当前状态与前方地形给建议。
//
// ta 可为 nil(无地形数据), 此时只按状态给建议(体力/战斗/游泳)。
func SafetyAdviceOf(ta *TerrainAhead, moveMode int32, staminaRatio float64, staminaOK bool, inBattle bool) SafetyAdvice {
	var out SafetyAdvice
	inGround := isGroundMode(moveMode)
	out.InAir = isFlyMode(moveMode)
	out.InWater = isSwimMode(moveMode)
	out.CanPreRide = inGround

	add := func(a SafetyAction) {
		out.Actions = append(out.Actions, a)
	}

	// 1. 已在下坠 —— PREVENT_FALL 明确: 这是不可恢复状态。
	if moveMode == 5 { // FLY_DOWN
		add(SafetyAction{
			Kind: ActWaitLanding, Urgency: "critical",
			Reason: "正在下坠: 空中无法召唤/起飞, 只能等落地",
			Fallback: ActWaitLanding,
		})
	}

	// 2. 已落水 —— 落水不自动上岸, 体力归零直接淹死。
	if out.InWater {
		add(SafetyAction{
			Kind: ActSwimToLand, Urgency: "critical",
			Reason: "已落水: 落水不自动上岸, 体力归零会淹死, 必须朝陆地游",
		})
	}

	// 3. 战斗 —— canFlee 只在普通 PVE 为 true。
	if inBattle {
		add(SafetyAction{
			Kind: ActEscapeBattle, Urgency: "high",
			Reason: "在战斗中: 普通 PVE 可按 B 逃跑, PVP/活动玩法无逃跑按钮",
		})
	}

	// 4. 体力不足 —— 飞行约 24 点/秒, 全局共享池。
	if staminaOK && staminaRatio < 0.25 {
		urg := "high"
		reason := "体力 < 25%: 飞行约 24 点/秒, 应立即落地"
		if staminaRatio < 0.10 {
			urg = "critical"
			reason = "体力 < 10%: 危急, 直找最近地面, 体力归零会淹死/摔死"
		}
		add(SafetyAction{Kind: ActGroundRest, Urgency: urg, Reason: reason})
	}

	// 5. 地形风险 —— 这是本轮新增的核心。
	if ta != nil {
		for _, r := range firstRisks(ta) {
			switch r.Kind {
			case "cliff":
				// 关键: 必须还在地面时预骑起飞。
				if inGround {
					add(SafetyAction{
						Kind: ActPreRideFly, Urgency: "critical", MustOnGround: true,
						Reason: "前方悬崖: 在地面预骑飞行精灵, 连跳两下起飞(空中无法召唤)",
					})
				} else if out.InAir {
					// 已在空中遇到悬崖: 不能预骑了, 只能祈祷飞得过去。
					add(SafetyAction{
						Kind: ActTurnAway, Urgency: "critical",
						Reason: "前方悬崖但已在空中: 无法预骑, 立即转向绕开",
					})
				}
			case "water":
				if inGround {
					add(SafetyAction{
						Kind: ActPreRideSwim, Urgency: "high", MustOnGround: true,
						Reason: "前方水域: 在地面预骑水系坐骑(坐骑载人渡河也会淹死, 不能硬渡)",
						Fallback: ActTurnAway,
					})
				}
			case "blocked", "slope":
				add(SafetyAction{
					Kind: ActTurnAway, Urgency: "high",
					Reason: "前方" + riskWord(r.Kind) + ": 换方向绕开",
				})
			}
		}
	}

	// 无任何风险时的兜底: 让调用方知道可以继续走。
	if len(out.Actions) == 0 {
		add(SafetyAction{Kind: ActNone, Urgency: "low", Reason: "未发现问题, 可继续"})
	}

	// 排序: critical > high > medium > low。
	order := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
	for i := 0; i < len(out.Actions); i++ {
		for j := i + 1; j < len(out.Actions); j++ {
			if order[out.Actions[j].Urgency] < order[out.Actions[i].Urgency] {
				out.Actions[i], out.Actions[j] = out.Actions[j], out.Actions[i]
			}
		}
	}
	return out
}

// firstRisks 取每种风险的第一条, 避免同一类刷屏。
func firstRisks(ta *TerrainAhead) []ProbeReason {
	if ta == nil || ta.FirstRisk == nil {
		return nil
	}
	return []ProbeReason{*ta.FirstRisk}
}

// riskWord 把风险类型转成中文。
func riskWord(kind string) string {
	switch kind {
	case "cliff":
		return "悬崖"
	case "slope":
		return "陡坡"
	case "water":
		return "水域"
	case "blocked":
		return "障碍(撞过墙)"
	}
	return kind
}
