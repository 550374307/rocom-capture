package server

// api_script_player_state.go 给脚本用的角色完整状态接口(二开新增)。
//
// 设计动机(YG 2026-12-05): 自动化要「实时判断角色状态」--
//   是否进战、步行/跑步/飞行/游泳/攀爬、是否乘骑、体力还剩多少、附近有无威胁。
//   之前这些散在多个接口里, 每次都要拼; 现在一次拿全。
//
// 字段来源全部是抓包(协议级), 不用截图识图:
//   位置/移动模式/乘骑 -> ZONE_SCENE_MOVE_REQ(0x0133) 投影后的 position
//   体力              -> ZONE_SCENE_SYNC_STAMINA_RSP(0x035f) 等
//   战斗              -> ZONE_BATTLE_* 系列
//   界面              -> 见 api_script_state.go (心跳 + 界面专属包)
//
// 只读、无副作用、字段只增不改。

import (
	"github.com/whoisnian/rocom-capture/internal/store"
	"math"
	"net/http"
	"strconv"
)

// battleOpenMaxAgeSec 是「库里未结束的战斗行」的有效期上限。
// 超过这么久还没收到结算的,一律当残留行(异常断线留下的)处理,不当成当前战斗。
//
// 实测 163 场已结束的战斗:时长中位数 29s、P90 108s、最大 8466s(挂机);
// 而异常断线留下的残留行实测都在 49 分钟以上。故取 5 分钟:
// 足够覆盖正常战斗与挂机,又能把全部残留行排除掉。
const battleOpenMaxAgeSec = 5 * 60

// scriptPlayerState 是 /api/script/player_state 的响应,也是
// /api/script/characters 每一项的内嵌主体(见 api_script_characters.go)。
type scriptPlayerState struct {
	Account string `json:"account,omitempty"`
	// HasData 为 false 表示该账号本次运行从未收到过包: 下列字段全是零值,
	// 前端必须显示「无数据」而不是把 0 当成真实坐标/体力。
	HasData bool `json:"hasData"`
	// HasPosition 为 true 才代表 x/y/z/u/v/heading/速度是本次抓到的实时值;
	// false 时那些字段都是零值占位, 不要拿去算路径。
	HasPosition bool `json:"hasPosition"`
	// SceneSource: position=位置包里的场景; session=上次会话落盘(本次未收到位置包)。
	SceneSource string `json:"sceneSource"`

	UIState     string `json:"uiState"`
	UIReason    string `json:"uiReason"`
	HeartbeatMs int64  `json:"heartbeatMs"`
	Online      bool   `json:"online"`

	SceneRes  int32   `json:"sceneResId"`
	SceneName string  `json:"sceneName"`
	LayerID   int32   `json:"layerId"`
	X         int32   `json:"x"`
	Y         int32   `json:"y"`
	Z         int32   `json:"z"`
	U         float64 `json:"u"`
	V         float64 `json:"v"`
	Heading   float64 `json:"heading"`
	CamYaw    float64 `json:"camYaw"`   // 相机偏航(度), 3D 视角水平转向
	CamPitch  float64 `json:"camPitch"` // 相机俯仰(度), 抬头正低头负
	AgeMs     int64   `json:"ageMs"`

	MoveMode      int32   `json:"moveMode"`
	MoveModeName  string  `json:"moveModeName"`
	MoveModeLabel string  `json:"moveModeLabel"`
	Stop          bool    `json:"stop"`
	Speed         float64 `json:"speed"`
	SpeedX        float64 `json:"speedX"`
	SpeedY        float64 `json:"speedY"`
	Riding        bool    `json:"riding"`
	Moving        bool    `json:"moving"`
	Flying        bool    `json:"flying"`
	Swimming      bool    `json:"swimming"`
	Climbing      bool    `json:"climbing"`
	Spurting      bool    `json:"spurting"`
	StaminaDrain  bool    `json:"staminaDrain"`

	// MainPet 当前大世界出战精灵(来自 0x18ba 切换请求), Slot 是队伍槽位下标；
	// -1 表示不在队伍里(数据可能过期)。
	MainPet      *store.MainPet `json:"mainPet,omitempty"`
	StaminaOK    bool           `json:"staminaOk"`
	StaminaCur   int64          `json:"staminaCur"`
	StaminaMax   int64          `json:"staminaMax"`
	StaminaRatio float64        `json:"staminaRatio"`
	StaminaLow   bool           `json:"staminaLow"`
	StaminaCrit  bool           `json:"staminaCritical"`
	// StaminaStatus 是服务端的体力状态枚举(0x035f field4):
	// 0=NONE 1=WAITING 2=RECOVERING 3=COSTING 4=FORBIDEN
	// 只有 3(COSTING) 才需要监控体力 —— 静止/恢复时不消耗。
	StaminaStatus int32 `json:"staminaStatus"`

	// 当前选中的投掷物(球或精灵)。数据来自 0x0204 切球包 + 0x0200 投掷包。
	SelectedBall      int32  `json:"selectedBall"`
	SelectedBallCount int32  `json:"selectedBallCount"`
	SelectedBallKind  int32  `json:"selectedBallKind"` // 1=球 2=精灵/其它
	SelectedBallName  string `json:"selectedBallName"`
	InBattle          bool   `json:"inBattle"`
	BattleID          int64  `json:"battleId"`
	BattleCfg         int32  `json:"battleCfgId"`
	BattleMode        int32  `json:"battleMode"`
	BattleRound       int32  `json:"battleRound"`
	BattleChess       bool   `json:"battleChess"`

	NearbyThreats []scriptThreat `json:"nearbyThreats"`
	// TerrainAhead 是前方地形风险(悬崖/水域/屏障), 由 ProbePath 计算。
	// 之前 NearbyThreats 只列野怪实体, 地形风险另要单独调 /api/terrain/probe;
	// 现在合并进一次调用, 脚本侧不必再拼。
	// 判据见 docs/NAV_SAFETY.md + docs/TERRAIN_PROBE.md。
	TerrainAhead *TerrainAhead `json:"terrainAhead,omitempty"`
	// Safety 是动作建议: 把地形风险/体力/战斗翻译成「现在该做什么」。
	// 判据与动作遵循 docs/NAV_SAFETY.md 与 docs/PREVENT_FALL.md。
	// 关键: MustOnGround 的动作用户必须在地面才能执行(空中无法召唤/起飞)。
	Safety *SafetyAdvice `json:"safety,omitempty"`
}

type scriptThreat struct {
	ID    int64  `json:"id"`
	Name  string `json:"name,omitempty"`
	Level int32  `json:"level,omitempty"`
	Dist  int64  `json:"dist"`
	Shiny bool   `json:"shiny,omitempty"`
}

// moveModeName 把协议 SceneMoveType 转成可读名。
func moveModeName(m int32) string {
	// 枚举值来自 ScriptC/Data/PB/all.pb 的 SceneMoveType 定义顺序(0 起递增):
	//   0 NONE  1 GROUND_STATIC  2 GROUND_MOVE  3 GROUND_SPURT
	//   4 FLY_UP  5 FLY_DOWN  6 FLY_GLIDING  7 FLY_STATIC
	//   8 SWIM_MOVE  9 SWIM_SPURT  10 SWIM_STATIC
	//   11 CLIMB_STATIC  12 CLIMB_MOVE  13 CLIMB_JUMP  14 CLIMB_WATER_JUMP
	//   15 STAR  16 WIND  17 CREATE  18 LIQUEFY  19 LIGHT ...
	//
	// 此前映射整体错位(6 当 FLY_UP、11-13 当 SWIM、16-19 当 CLIMB), 导致:
	//   趴墙(mode=11 CLIMB_STATIC) 显示成飞行上升;
	//   滑翔(mode=6 FLY_GLIDING) 显示成飞行上升(实测 z=-300 在掉高度);
	//   真正上升(mode=4 FLY_UP) 反而落进 default。
	switch m {
	case 1:
		return "STATIC"
	case 2:
		return "MOVE"
	case 3:
		return "SPURT"
	case 4:
		return "SWIM"
	case 5:
		return "FLY_DOWN"
	case 6:
		return "FLY_GLIDING"
	case 7:
		return "FLY_STATIC"
	case 8, 9, 10:
		return "SWIM"
	case 11, 12, 13, 14:
		return "CLIMB"
	}
	return "UNKNOWN"
}

// moveModeLabel 给出中文移动模式(角色页直接显示, 免得前端再抄一份映射表)。
// 乘骑优先: 骑乘时底层 moveMode 仍是地面/飞行的值, 只按它显示会丢掉「骑着坐骑」这一态。
func moveModeLabel(m int32, riding bool) string {
	if riding {
		return "乘骑"
	}
	switch m {
	case 1, 7:
		return "静止"
	case 2:
		return "步行"
	case 3:
		return "冲刺"
	case 4:
		return "游泳"
	case 5:
		return "飞行·下降"
	case 6:
		return "飞行·滑翔"
	case 8, 9, 10:
		return "游泳"
	case 11, 12, 13, 14:
		return "攀爬"
	}
	return "未知"
}

// staminaDrains 判断该移动模式是否消耗体力。
//
// 实测: 步行(MOVE)不耗体力; 冲刺(SPURT)、飞行(FLY_*)、游泳(SWIM)、攀爬(CLIMB) 消耗。
func staminaDrains(m int32) bool {
	switch m {
	case 1, 2:
		return false
	case 3, 6, 7, 8, 9, 11, 12, 13, 16, 17, 18, 19:
		return true
	}
	return false
}

// handleScriptPlayerState 一次返回角色完整状态。
//
//	GET /api/script/player_state?account=UID:xxx
func (s *Server) handleScriptPlayerState(w http.ResponseWriter, r *http.Request) {
	st, _ := s.playerStateFor(r.URL.Query().Get("account"), qTx(r), qTy(r))
	writeJSON(w, st)
}

// playerStateFor 组装某账号的角色状态,并报告本次是否真的抓到过数据。
//
// /api/script/player_state 与 /api/script/characters 共用它, 保证两边字段同源。
func (s *Server) playerStateFor(acc string, tx, ty int32) (scriptPlayerState, bool) {
	pos := s.scriptPositionFor(acc)
	if pos == nil { // 兜底: scriptPositionFor 现在总会返回结构体, 但别让调用方踩空指针
		return scriptPlayerState{Account: acc}, false
	}
	// 本次还没有位置包时, 用上次会话落盘的场景补上场景名(只补场景, 不伪造坐标)。
	s.fillSceneFromSession(pos)

	// 「是否抓到过数据」不能看 AgeMs: scriptPositionFor 在无位置包时也返回 AgeMs=0,
	// 与「刚收到一个包」无法区分。直接查快照表与心跳才是准的;
	// 兜底场景(res!=0)也算有一条可信信息, 否则兜底就白做了。
	s.posMu.Lock()
	_, hasPos := s.lastPos[pos.Account]
	s.posMu.Unlock()
	hasData := hasPos || pos.HeartbeatMs > 0 || pos.SceneRes != 0

	// 当前选中的投掷物: 权威依据是最近一次投掷(0x0200)的 item_conf_id,
	// 0=精灵 >0=球。selected_ball 表(0x0204)提供类型码与数量。

	throwSlotKind, throwSlotID, throwSlotName, throwSlotCount := s.currentThrowSlot(pos.Account)

	out := scriptPlayerState{
		Account:       pos.Account,
		MainPet:       mainPetOrNil(s, pos.Account),
		HasPosition:   pos.HasPos,
		SceneSource:   pos.SceneSource,
		HasData:       hasData,
		HeartbeatMs:   pos.HeartbeatMs,
		Online:        pos.Online,
		SceneRes:      pos.SceneRes,
		SceneName:     pos.SceneName,
		LayerID:       pos.LayerID,
		X:             pos.X,
		Y:             pos.Y,
		Z:             pos.Z,
		U:             pos.U,
		V:             pos.V,
		Heading:       pos.Heading,
		CamYaw:        pos.CamYaw,
		CamPitch:      pos.CamPitch,
		AgeMs:         pos.AgeMs,
		MoveMode:      pos.MoveMode,
		MoveModeName:  moveModeName(pos.MoveMode),
		MoveModeLabel: moveModeLabel(pos.MoveMode, pos.Riding),
		Stop:          pos.Stop,
		Speed:         pos.Speed,
		SpeedX:        pos.SpeedX,
		SpeedY:        pos.SpeedY,
		Riding:        pos.Riding,
		// 当前选中的投掷物: 权威依据是最近一次投掷(0x0200)的 item_conf_id,
		// 0=精灵 >0=球。selected_ball 表(0x0204)补充类型码与数量。
		SelectedBall:      throwSlotID,
		SelectedBallCount: throwSlotCount,
		SelectedBallKind:  throwSlotKind,
		SelectedBallName:  throwSlotName,
	}
	// 移动判定必须以速度为主, move_mode 只作辅助。
	//
	// 回放实测(2026-12-02 pcap, UID:3620757): move_mode=1(STATIC) + stop=false + speed=419cm/s
	// 三个字段互相矛盾。move_mode 是客户端上报的意图态, 在网络/插值边界会滞后;
	// speed 是实测位移(419cm/s = 15km/h)。只看 move_mode 会把在跑/在飞的角色显示成静止。
	// ── 移动状态判定(2026-12-05 用真实 pcap 校准)──────────────────
	//
	// 三个信号, 优先级从高到低:
	//   1. RideMove(field 18): 1=乘骑。这是权威标志, 乘骑时速度与地面移动不是一个量级
	//      (实测乘骑巡航 750~1300cm/s, 步行 120), 只按速度判会把乘骑当冲刺。
	//   2. MoveMode(field 6): SceneMoveType 意图枚举。1=地面 3=冲刺 6~9=飞行 11~13=游泳 16~19=攀爬。
	//      注意 mode=1 里混了「步行/跑步/静止」三档, 必须再看速度。
	//   3. Speed: 实测直方图(ride=0)三个主峰 120=步行 / 420=跑步(双击Ctrl) / 610=冲刺(Shift)。
	//      阈值取相邻峰之间的 30 / 250 / 530。
	//
	// 修掉的两个真实 bug(回放 2094 个移动包验证):
	//   a) 乘骑高速跑被误判成冲刺 —— 旧逻辑只看 speed>800 就判 SPURT。
	//   b) 地面按 Shift 冲刺被误判成步行 —— 旧逻辑 mode=1 就判 MOVE, 没看速度。
	mm := pos.MoveMode
	// 垂直/水平分量与飞行子状态(1012 包实测校准, 见下方注释)
	zSpd := pos.SpeedZ
	horiz := math.Hypot(pos.SpeedX, pos.SpeedY)
	cm := pos.CustomMode
	flySub := ""
	riding := pos.Riding
	spd := pos.Speed
	staticByMode := mm == 1 || mm == 9 || mm == 0
	movingBySpeed := spd > 30 // 厘米/秒: 低于此视为静止(抖动 0-10)
	effMode := mm
	out.Moving = movingBySpeed || (!staticByMode && mm > 1)
	switch {
	case riding:
		// 乘骑: 保留底层档位, 由 Riding 字段与 label 表达「乘骑·X」; 静止但实测在动则修正
		if staticByMode && movingBySpeed {
			effMode = 2
		}
	case mm == 3:
		effMode = 3 // 客户端明确说冲刺
	case mm == 6 || mm == 5 || mm == 7:
		// 飞行族。1012 个实测移动包(爬墙+飞行+体力耗尽坠落)给出:
		//   f6=6 f7=8  461包  z中位 +40  总速 90   288升/117平/56降  => 缓慢滑翔
		//   f6=6 f7=6  250包  z中位 -125 总速 576  99升/15平/136降   => 体力耗尽高速下坠
		// 所以细分类要用 f7(customMode) + z 速度, 不能只看 f6。
		effMode = mm
		switch {
		case zSpd > 200:
			flySub = "飞行·急速上升"
		case zSpd < -200:
			flySub = "飞行·急速下坠"
		case cm == 6:
			flySub = "飞行·下坠" // f7=6 实测以下降为主
		case zSpd > 30:
			flySub = "飞行·上升"
		case zSpd < -30:
			flySub = "飞行·下降"
		case horiz > 200:
			flySub = "飞行·滑翔"
		default:
			flySub = "飞行·悬停"
		}
	case mm == 3:
		// f6=3 实测有两种行为: 起跳(z=+600) 与 体力耗尽坠落(z=-1407)
		if zSpd < -200 {
			effMode = 3
			flySub = "坠落"
		} else {
			effMode = 3
		}
	case mm >= 11 && mm <= 14:
		effMode = mm // 攀爬族(实测未出现, 保留以备)
	case mm == 4 || (mm >= 8 && mm <= 10):
		effMode = mm // 游泳族
	default:
		// 地面(mode=1)或未知: 按速度分步行/跑步/冲刺三档
		switch {
		case !movingBySpeed:
			effMode = 1 // 静止
		case spd <= 250:
			effMode = 2 // 步行 ~120
		case spd <= 530:
			effMode = 100 // 跑步 ~420(自定义档 100, 避开协议枚举 FLY_DOWN=5)
		default:
			effMode = 3 // 冲刺 ~610
		}
	}
	out.Flying = effMode == 5 || effMode == 6 || effMode == 7
	out.Swimming = effMode == 4 || (effMode >= 8 && effMode <= 10)
	out.Climbing = effMode >= 11 && effMode <= 14
	out.Spurting = effMode == 3 && !riding // 乘骑不算冲刺
	out.StaminaDrain = staminaDrains(effMode)
	out.MoveMode = effMode
	out.MoveModeName = moveModeNameEx(effMode)
	out.MoveModeLabel = moveModeLabelEx(effMode, riding)
	if flySub != "" {
		if riding {
			out.MoveModeLabel = "乘骑·" + flySub
		} else {
			out.MoveModeLabel = flySub
		}
	}

	ui := s.uiStateFor(pos)
	out.UIState = ui.State
	out.UIReason = ui.Reason

	s.posMu.Lock()
	st := s.lastStamina[pos.Account]
	if st == nil && pos.Account == "" {
		for _, v := range s.lastStamina {
			st = v
			break
		}
	}
	s.posMu.Unlock()
	if st != nil && st.Max > 0 {
		ratio := float64(st.Cur) / float64(st.Max)
		out.StaminaOK = true
		out.StaminaCur = st.Cur
		out.StaminaMax = st.Max
		out.StaminaRatio = ratio
		out.StaminaLow = ratio < 0.25
		out.StaminaCrit = ratio < 0.10
		out.StaminaStatus = st.State
	}

	// 战斗状态:内存优先(毫秒级),内存没有就查库兜底。
	// 库兜底是必须的:服务重启后内存清空,而 battle_log 里那场没结束的战斗行还在
	// —— 没有兜底时,重启后一律显示「空闲」,哪怕战斗正在进行(用户实测挂机时显示空闲)。
	// battleActive 会顺带把「长时间没有战斗流量」的陈旧状态判为已结束:
	// 有些玩法(周挑战等)结束时不发 0x132c,没有这层兜底会一直显示「战斗中」。
	active, bl := s.battleActive(pos.Account)
	if active && bl != nil {
		out.InBattle = true
		out.BattleID = bl.rowID
		out.BattleCfg = bl.cfgID
		out.BattleMode = bl.mode
		out.BattleRound = bl.round
		out.BattleChess = bl.chess
	} else if ob, err := s.store.For(pos.Account).OpenBattle(battleOpenMaxAgeSec); err == nil && ob != nil {
		// 库里有一场未结束的战斗:服务重启后内存丢了这状态,这里补回来。
		// 同时把内存状态也补上,避免每轮都查库。
		out.InBattle = true
		out.BattleID = ob.ID
		out.BattleCfg = int32(ob.BattleCfgID)
		out.BattleMode = int32(ob.BattleMode)
		out.BattleChess = ob.Chess
		s.SetBattleLive(pos.Account, true, ob.ID, int32(ob.BattleCfgID), int32(ob.BattleMode), 0, ob.Chess)
	}

	s.posMu.Lock()
	wild := s.lastWild[pos.Account]
	s.posMu.Unlock()
	if list, ok := wild.([]any); ok {
		n := 0
		for _, it := range list {
			if n >= 5 {
				break
			}
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			out.NearbyThreats = append(out.NearbyThreats, scriptThreat{
				ID:    toI64(m["id"]),
				Name:  toStr(m["name"]),
				Level: toI32(m["level"]),
				Dist:  toI64(m["dist"]),
				Shiny: toBool(m["shiny"]),
			})
			n++
		}
	}
	// 地形风险: 按朝向探 30m。目标点由脚本用 tx/ty 传入(可选)。
	// 判据全在 ProbePath 里, 这里只做一次调用。
	if out.HasPosition {
		bearing := out.Heading
		toward := false
		if tx != 0 || ty != 0 {
			bearing = math.Atan2(float64(ty-out.Y), float64(tx-out.X)) * 180 / math.Pi
			toward = true
		}
		out.TerrainAhead = s.terrainAhead(pos.Account, out.X, out.Y, bearing, 30)
		if out.TerrainAhead != nil {
			out.TerrainAhead.TowardTarget = toward
		}
		adv := SafetyAdviceOf(out.TerrainAhead, out.MoveMode, out.StaminaRatio, out.StaminaOK, out.InBattle)
		out.Safety = &adv
	}
	return out, hasData
}

// moveModeNameEx 在标准 SceneMoveType 之外多认一个自定义档: 5 = RUNNING(跑步)。
// 协议里没有这个值, 是后端按速度推断出来的 —— 用来把「双击 Ctrl 跑步(~420)」与
// 「步行(~120)」「Shift 冲刺(~610)」分开。
func moveModeNameEx(m int32) string {
	if m == 100 {
		return "RUNNING"
	}
	return moveModeName(m)
}

// moveModeLabelEx 同 moveModeNameEx, 给出前端可直接显示的中文。
// 乘骑优先: 骑乘时底层仍是地面/飞行值, 不额外标出会丢掉「骑着坐骑」这一态。
func moveModeLabelEx(m int32, riding bool) string {
	if riding {
		switch m {
		case 5, 6, 7:
			switch m {
			case 4:
				return "乘骑·游泳"
			case 5:
				return "乘骑·飞行下降"
			case 6:
				return "乘骑·滑翔"
			default:
				return "乘骑·飞行"
			}
		case 8, 9, 10:
			return "乘骑·游泳"
		case 11, 12, 13, 14:
			return "乘骑·攀爬"
		case 3:
			return "乘骑·冲刺"
		case 100:
			return "乘骑·奔跑"
		default:
			return "乘骑"
		}
	}
	if m == 100 {
		return "跑步"
	}
	return moveModeLabel(m, riding)
}

// currentThrowSlot 返回当前选中的投掷物。
// 返回 (kind, conf_id, name, count):
//
//	kind: 1=球 2=精灵/其它 0=未知
//	conf_id: 球=配置ID; 精灵=实例 gid
//
// 权威依据: 最近一次投掷(0x0200)的 item_conf_id —— 0=精灵, >0=球。
// selected_ball 表(0x0204 切包)提供类型码与剩余数量, 辅助显示。
func (s *Server) currentThrowSlot(account string) (int32, int32, string, int32) {
	var kind, count int32
	if sb, sc, _, k, err := s.store.For(account).SelectedBall(account); err == nil && sb > 0 {
		kind, count = k, sc
	}
	// 最近一次投掷: item_conf_id=0 表示投的是精灵。
	if row, err := s.store.For(account).LastThrow(); err == nil && row != nil {
		if row.ItemConfID > 0 {
			name := ""
			if info, found := s.db.BagItem(uint32(row.ItemConfID)); found {
				name = info.Name
			}
			// ITEM=0 是球
			return 0, row.ItemConfID, name, count
		}
		name := ""
		if row.Gid > 0 {
			if pe, perr := s.store.For(account).GetPet(uint32(row.Gid)); perr == nil && pe != nil {
				name = pe.Species
			}
		}
		// PET=1 是精灵
		return 1, int32(row.Gid), name, count
	}
	return kind, 0, "", count
}

// TerrainAhead 是角色前方的地形风险摘要(2026-12-07 合并进玩家状态)。
//
// 之前的缺口: NearbyThreats 只有野怪实体, 地形风险(悬崖/水/墙)要另调
// /api/terrain/probe。脚本每轮导航都要拼两次, 现在合并。
//
// 计算方式: 按角色当前朝向 heading 向前探 lookM 米, 走 ProbePath。
// 若给了目标点, 用「朝目标」而不是当前朝向 —— 那才是真正要走的路。
type TerrainAhead struct {
	// LookM 是探测距离(米)。
	LookM float64 `json:"lookM"`
	// Bearing 是探测方位(度)。有目标时朝目标, 否则用 heading。
	Bearing float64 `json:"bearing"`
	// TowardTarget 为 true 表示这次是按目标方向探的。
	TowardTarget bool `json:"towardTarget"`
	// Verdict: blocked | caution | ok, 与 /api/terrain/probe 同一套。
	Verdict string `json:"verdict"`
	// DropM / ClimbM 是沿途最大落差/爬升(米)。
	DropM  float64 `json:"dropM"`
	ClimbM float64 `json:"climbM"`
	// WorstSlopePct 是沿途最陡一段的坡度百分比(100 = 45°)。
	WorstSlopePct float64 `json:"worstSlopePct"`
	// FirstRisk 是最近的一处风险(没有则为 nil)。
	FirstRisk *ProbeReason `json:"firstRisk,omitempty"`
	// RiskCount 是风险条数。
	RiskCount int `json:"riskCount"`
}

// terrainAhead 按方位探一段, 给玩家状态用。
//
// bearingDeg 是要走的方向(度, 0=世界+X)。lookM 是探测距离(米)。
// 数据缺失时返回 nil(前端显示「无地形数据」, 不显示 ok)。
func (s *Server) terrainAhead(account string, x, y int32, bearingDeg, lookM float64) *TerrainAhead {
	if lookM <= 0 || lookM > 200 {
		lookM = 30
	}
	res := ProbePathBearing(x, y, bearingDeg, lookM, 200, s.blockedIndex(account))
	if res == nil {
		return nil
	}
	out := &TerrainAhead{
		LookM: round2(lookM), Bearing: round2(bearingDeg),
		Verdict: res.Verdict, DropM: res.MaxDrop, ClimbM: res.MaxClimb,
		WorstSlopePct: res.WorstSlopePct, RiskCount: len(res.Reasons),
	}
	// 只取「会挡路」的第一处, 水域这种可绕的不优先报。
	for i := range res.Reasons {
		r := res.Reasons[i]
		if r.Kind == "cliff" || r.Kind == "blocked" || r.Kind == "slope" {
			out.FirstRisk = &r
			break
		}
	}
	if out.FirstRisk == nil && len(res.Reasons) > 0 {
		out.FirstRisk = &res.Reasons[0]
	}
	return out
}

// qTx/qTy 从 query 取目标点(世界坐标厘米)。缺省返回 0 —— 默认按朝向探。
func qTx(r *http.Request) int32 {
	v, _ := strconv.ParseInt(r.URL.Query().Get("tx"), 10, 32)
	return int32(v)
}

func qTy(r *http.Request) int32 {
	v, _ := strconv.ParseInt(r.URL.Query().Get("ty"), 10, 32)
	return int32(v)
}

// mainPetOrNil 取当前出战精灵；无记录返回 nil（前端不必区分 0 与缺失）。
func mainPetOrNil(s *Server, acc string) *store.MainPet {
	mp := s.store.For(acc).MainPet()
	if mp.Gid == 0 {
		return nil
	}
	return &mp
}
