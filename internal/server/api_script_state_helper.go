package server

// api_script_state_helper.go 支撑 /api/script/ui_state 的辅助函数。

import (
	"math"
	"time"

	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

// uiSignalAges 汇总界面信号包的到达时间。
//
// 这些包一到达就说明对应界面刚被打开/刷新:
//
//	bag       背包分页响应 OpBagItemInfoByPageRsp
//	pet_team  精灵分页响应 OpGetPetInfoByPageRsp / 队伍相关包
//
// 单位毫秒; -1 表示从未见过(服务刚启动或该界面从未打开)。
func (s *Server) uiSignalAges() map[string]int64 {
	out := make(map[string]int64, 4)

	out["bag"] = s.opAge(scene.OpBagItemInfoByPageRsp)
	// 运动包 ZONE_SCENE_MOVE_REQ(0x0133): 只有 3D 大世界推杆才会产生。
	// 这是区分「静止」和「在 UI 界面」的关键信号。
	out["move"] = s.opAge(scene.OpSceneMoveReq)
	out["pet_page"] = s.opAge(pet.OpGetPetInfoByPageRsp)
	// 队伍变更包在 ZoneSvrCmd 524-527(十进制), 直接列 opcode
	var teamBest int64 = -1
	for op := uint32(524); op <= 527; op++ {
		a := s.opAge(op)
		if a >= 0 && (teamBest < 0 || a < teamBest) {
			teamBest = a
		}
	}
	out["team"] = teamBest
	// pet_team 取两者中更近的一个
	if teamBest >= 0 && (out["pet_page"] < 0 || teamBest < out["pet_page"]) {
		out["pet_team"] = teamBest
	} else {
		out["pet_team"] = out["pet_page"]
	}
	return out
}

// scriptPositionFor 复用 handleScriptPosition 的取数逻辑,但返回结构体。
//
// acc 为空时回退到任意一个有位置的账号(单开玩家最常用)。
func (s *Server) scriptPositionFor(acc string) *scriptPosition {
	s.posMu.Lock()
	pos := s.lastPos[acc]
	if pos == nil && acc == "" {
		for a, p := range s.lastPos {
			acc, pos = a, p
			break
		}
	}
	s.posMu.Unlock()

	if pos == nil {
		hbAge := store.HeartbeatAge(acc)
		return &scriptPosition{
			Account:     acc,
			HeartbeatMs: hbAge.Milliseconds(),
			Online:      hbAge > 0 && hbAge <= hbStale,
		}
	}

	out := &scriptPosition{
		HasPos:    true,
		Account:   acc,
		SceneRes:  toI32(pos["sceneResId"]),
		SceneName: toStr(pos["sceneName"]),
		X:         toI32(pos["x"]),
		Y:         toI32(pos["y"]),
		Z:         toI32(pos["z"]),
		U:         toF64(pos["u"]),
		V:         toF64(pos["v"]),
		Heading:   toF64(pos["heading"]),
		CamYaw:    toF64(pos["camYaw"]),
		CamPitch:  toF64(pos["camPitch"]),
		Stop:      toBool(pos["stop"]),
		MoveMode:  toI32(pos["moveMode"]),
		SpeedX:    toF64(pos["speedX"]),
		SpeedY:    toF64(pos["speedY"]),
		// 垂直分量与飞行子模式: 判升降/坠落必需(见 player_state 的飞行细分类)
		SpeedZ:     toF64(pos["speedZ"]),
		CustomMode: toI32(pos["customMode"]),
		Riding:     toBool(pos["riding"]),
	}
	if lp, ok := pos["layer"].(map[string]any); ok {
		out.LayerID = toI32(lp["id"])
	}
	// 心跳与在线判定**不能**只写在 tsMs 分支里: 位置快照缺 tsMs(迁移数据/手工写入)
	// 时会把「心跳正常在线」误判成离线。两者本就独立, 各自算。
	out.HeartbeatMs = store.HeartbeatAge(acc).Milliseconds()
	if ts, ok := pos["tsMs"].(int64); ok {
		out.AgeMs = time.Since(time.UnixMilli(ts)).Milliseconds()
	}
	// 合速度必须在这里算: 早前只有 handleScriptPosition 自己算,
	// 于是 player_state / characters 拿到的 speed 恒为 0(分速却非零)。
	out.Speed = math.Hypot(out.SpeedX, out.SpeedY)
	// HasPos 才是「有过位置包」的判据; AgeMs 刚从 0 起算的那一瞬也仍是在线。
	// 在线 = 位置新鲜 或 心跳新鲜。两者必须独立: 静止站立时客户端不发位置包
	// (实测 8 秒 age 从 100s 涨到 108s 而心跳照常), 只看位置包会把站着的在线玩家判成离线。
	posFresh := out.HasPos && out.AgeMs <= posStale.Milliseconds()
	hbFresh := out.HeartbeatMs > 0 && out.HeartbeatMs <= hbStale.Milliseconds()
	out.Online = posFresh || hbFresh
	// 心跳年龄为 0(本次运行还没收到心跳包, 服务刚重启)但场景是从会话表兜底恢复的,
	// 说明客户端连接仍在 —— 归为在线, 否则页面会出现「有场景名却显示离线」的矛盾。
	if !out.Online && out.HeartbeatMs == 0 && out.SceneSource == "session" && out.SceneRes != 0 {
		out.Online = true
	}
	return out
}
