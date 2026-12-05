package server

// api_script_session_scene.go 会话场景兜底(二开新增)。
//
// 为什么需要: 场景 res 只在 ZONE_ENTER_SCENE_RSP(0x0152) / ZONE_SCENE_TELEPORT_NOTIFY(0x015c)
// 下发, 而这两条包**不会因为抓包服务重启而重发** —— 客户端 TCP 连接是持续的, 游戏里也没换场景。
// 玩家静止时客户端又不发位置包(0x0133)。两者叠加: 服务刚重启后 lastPos 为空,
// /api/script/player_state 的 sceneName 就是空、坐标全是 0, 直到玩家动一下才恢复。
//
// pipeline 早已把「连接 → 场景 res」落盘在 sessions 表(它自己重启后靠它恢复投影)。
// 这里把同一份数据按账号读出来做只读兜底: **只补场景名, 绝不伪造坐标**。
// 载荷里的 sceneSource 说明这个场景名是哪来的, 调用方据此决定能不能信。
//
// 只读、无副作用。

// sceneSource 取值
const (
	sceneFromPosition = "position" // 本次运行收到的位置包里的场景(权威)
	sceneFromSession  = "session"  // 上次会话落盘的场景(兜底, 可能已过期)
)

// loadSessionSceneFallback 从 sessions 表读出 账号 → 场景 res 的兜底映射。
//
// 连接 id → 账号与连接 id → 场景 res 分属两次查询, 在这里 join。
// 任何一步失败都只让兜底失效, 不影响服务启动。
func (s *Server) loadSessionSceneFallback() {
	scenes, err := s.store.LoadSessionScenes()
	if err != nil || len(scenes) == 0 {
		return
	}
	accs, err := s.store.LoadSessionAccounts()
	if err != nil || len(accs) == 0 {
		return
	}
	out := make(map[string]int32, len(accs))
	for conn, acc := range accs {
		if acc == "" {
			continue
		}
		if sc, ok := scenes[conn]; ok && sc.Res != 0 {
			out[acc] = sc.Res
		}
	}
	if len(out) > 0 {
		s.fallbackScene = out
	}
}

// sessionSceneFor 返回某账号的兜底场景 res(0=没有)。
//
// 只在启动时写一次、之后只读, 故不需要加锁。
func (s *Server) sessionSceneFor(acc string) int32 {
	if s.fallbackScene == nil || acc == "" {
		return 0
	}
	return s.fallbackScene[acc]
}

// fillSceneFromSession 在本次没有任何位置包时, 用上次会话的场景补上场景名。
//
// 坐标一律保持零值并在载荷里标明 hasPosition=false —— 位置是「不知道」,
// 不能拿一个旧坐标冒充实时数据, 否则脚本会按错误坐标跑图。
func (s *Server) fillSceneFromSession(out *scriptPosition) {
	if out.SceneRes != 0 || out.SceneName != "" {
		out.SceneSource = sceneFromPosition
		return
	}
	res := s.sessionSceneFor(out.Account)
	if res == 0 {
		return
	}
	out.SceneRes = res
	out.SceneName = s.db.SceneResName(res)
	out.SceneSource = sceneFromSession
}
