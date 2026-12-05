package server

// api_script_state.go 给脚本用的「会话/界面/角色状态」接口(二开新增)。
//
// 设计动机(YG 2026-12-05):
//   之前自动化靠截图识图判断「现在在哪个界面」, 反复误判 --
//   背包/精灵编队页会被当成大世界, 导致盲目按键累积退到主菜单。
//   而这些界面一打开, 服务器就会下发专属响应包,
//   包到达时间才是权威信号。抓包优先, 图像只作辅助。
//
// 判据来源:
//   心跳新鲜度  -> 是否还在游戏世界内(退到主菜单后心跳停止)
//   位置包      -> 是否在 3D 大世界(UI 界面里推杆不产生位置包)
//   界面专属包  -> 背包/精灵编队
//
// 只读、无副作用、字段只增不改。

import (
	"net/http"
)

// / 界面判定阈值
const (
	uiSignalFreshMs = 3000 // 界面专属包在此窗口内到达 -> 判定在该界面
	uiHeartbeatMs   = 8000 // 心跳超过此值 -> 客户端已离开游戏世界
	// 位置包在此窗口内 -> 在 3D 大世界。实测角色静止时客户端不发位置包,
	// 间隔可达 15-30s, 所以不能用很短的阈值。
	uiMoveFreshMs = 30000
	// 超过此值才认为不是「静止」而是界面遮挡。
	uiMoveStaleMs = 90000
)

// scriptUIState 是 /api/script/ui_state 的响应。
type scriptUIState struct {
	Account     string           `json:"account,omitempty"`
	State       string           `json:"state"` // world|bag|pet_team|menu|unknown
	Reason      string           `json:"reason,omitempty"`
	HeartbeatMs int64            `json:"heartbeatMs"`
	AgeMs       int64            `json:"ageMs"`
	Signals     map[string]int64 `json:"signals,omitempty"` // 名称 -> ageMs(-1=从未见过)
}

// handleScriptUIState 判定当前界面。
//
//	GET /api/script/ui_state?account=UID:xxx
//
// state 含义:
//
//	world     在 3D 大世界, 可以移动/交互
//	bag       背包界面(OpBagItemInfoByPageRsp 刚到达)
//	pet_team  精灵/编队界面(OpGetPetInfoByPageRsp 或队伍包刚到达)
//	menu      已离开游戏世界(心跳停止), 需人工恢复
//	unknown   无法判定, 停止自动化而不是盲试
func (s *Server) handleScriptUIState(w http.ResponseWriter, r *http.Request) {
	acc := r.URL.Query().Get("account")
	pos := s.scriptPositionFor(acc)
	if pos == nil {
		writeJSON(w, scriptUIState{State: "unknown", Reason: "无位置数据"})
		return
	}
	writeJSON(w, s.uiStateFor(pos))
}

// uiStateFor 是 handleScriptUIState 的核心逻辑,供 player_state 复用。
func (s *Server) uiStateFor(pos *scriptPosition) scriptUIState {
	sig := s.uiSignalAges()
	out := scriptUIState{
		Account:     pos.Account,
		HeartbeatMs: pos.HeartbeatMs,
		AgeMs:       pos.AgeMs,
		Signals:     sig,
	}
	if pos.HeartbeatMs > uiHeartbeatMs {
		out.State = "menu"
		out.Reason = "心跳停止, 客户端已离开游戏世界"
		return out
	}
	if a, ok := sig["bag"]; ok && a >= 0 && a <= uiSignalFreshMs {
		out.State = "bag"
		out.Reason = "背包分页响应刚到达"
		return out
	}
	if a, ok := sig["pet_team"]; ok && a >= 0 && a <= uiSignalFreshMs {
		out.State = "pet_team"
		out.Reason = "精灵分页/队伍响应刚到达"
		return out
	}
	// 服务刚启动/从未抓到包: 坐标全 0 且心跳 0 -> 无数据, 不是 world
	if pos.HeartbeatMs == 0 && pos.AgeMs == 0 && pos.X == 0 && pos.Y == 0 {
		out.State = "unknown"
		out.Reason = "尚无抓包数据(服务刚启动或客户端未连接)"
		return out
	}
	// 运动包(0x0133)刚到达 -> 一定在 3D 大世界且可操作
	if a, ok := sig["move"]; ok && a >= 0 && a <= 8000 {
		out.State = "world"
		out.Reason = "运动包刚到达(角色刚移动)"
		return out
	}
	// 静止时客户端不发位置包(实测间隔可达 15-30s), 所以不能用很短的阈值。
	// HasPos 必须为真: 从未收到过位置包时 AgeMs 是 0, 直接比较会
	// 把「一条位置包都没有」误判成「位置包刚刚到达」。
	if !pos.HasPos {
		out.State = "unknown"
		out.Reason = "心跳在但尚无位置包(角色未移动过, 客户端静止不上报)"
		return out
	}
	if pos.AgeMs <= uiMoveFreshMs {
		out.State = "world"
		out.Reason = "位置包新鲜"
		return out
	}
	if pos.AgeMs <= uiMoveStaleMs && pos.SceneName != "" {
		out.State = "world"
		out.Reason = "静止(位置包陈旧, 场景 " + pos.SceneName + ")"
		return out
	}
	// 心跳新 + 场景名有效 -> 判 world（可能是长时间静止，也可能在 UI）。
	// 调用方应再用推杆验证(位置包是否刷新)来确认，不能只靠本判据。
	if pos.SceneName != "" {
		out.State = "world"
		out.Reason = "心跳新且在场景内(位置包陈旧, 可能静止)"
		return out
	}
	out.State = "unknown"
	out.Reason = "心跳新但无场景信息"
	return out
}
