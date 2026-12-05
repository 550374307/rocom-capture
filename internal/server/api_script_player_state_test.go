package server

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 快照 → 响应 的完整链路: 实时位置包在场时各字段必须如实透出。
func TestPlayerStateLiveSnapshot(t *testing.T) {
	acc := "UID:436266821"
	s := &Server{
		lastPos: map[string]map[string]any{
			acc: {
				"account": acc, "sceneResId": int32(10003), "sceneName": "卡洛西亚大陆",
				"x": int32(426850), "y": int32(661780), "z": int32(1753),
				"u": 0.2962, "v": 0.622, "heading": -97.0,
				"moveMode": int32(8), "riding": true, "stop": false,
				"speedX": 100.5, "speedY": 200.0,
				"layer": map[string]any{"id": int32(7)},
				"tsMs":   time.Now().UnixMilli(),
			},
		},
		lastStamina: map[string]*staminaLive{acc: {Cur: 400, Max: 2000, State: 1}},
		lastBattle:  map[string]*battleLive{acc: {inBattle: true, rowID: 99, cfgID: 12, mode: 2, round: 3}},
	}
	st, has := s.playerStateFor(acc)
	if !has || !st.HasData || !st.HasPosition {
		t.Fatalf("live: has=%v HasData=%v HasPosition=%v", has, st.HasData, st.HasPosition)
	}
	raw, _ := json.Marshal(st)
	var m map[string]any
	json.Unmarshal(raw, &m)
	want := map[string]any{
		"sceneName": "卡洛西亚大陆", "sceneResId": float64(10003), "layerId": float64(7),
		"sceneSource": "position",
		"x":           float64(426850), "y": float64(661780), "z": float64(1753),
		"moveModeLabel": "乘骑", "moveModeName": "FLY_GLIDING",
		"heading":      float64(-97), "riding": true, "flying": true, "moving": true,
		"staminaOk":    true, "staminaCur": float64(400), "staminaMax": float64(2000),
		"staminaLow":   true, "staminaCritical": false,
		"inBattle":     true, "battleId": float64(99), "battleRound": float64(3),
		"online":       true, "uiState": "world",
	}
	for k, v := range want {
		if m[k] != v {
			t.Fatalf("field %s = %v, want %v\nfull: %s", k, m[k], v, raw)
		}
	}
	if math.Abs(st.Speed-math.Hypot(100.5, 200)) > 1e-9 {
		t.Fatalf("speed = %v", st.Speed)
	}
	if math.Abs(st.StaminaRatio-0.2) > 1e-9 {
		t.Fatalf("staminaRatio = %v", st.StaminaRatio)
	}
}

// 无本次抓包、只有上次会话落盘的场景: 补场景名, 但坐标/在线/界面必须保持「没有」。
func TestPlayerStateSessionSceneFallback(t *testing.T) {
	db, err := gamedata.Load()
	if err != nil {
		t.Skipf("gamedata 不可用, 跳过: %v", err)
	}
	acc := "UID:436266821"
	s := &Server{db: db, fallbackScene: map[string]int32{acc: 10003}}
	st, has := s.playerStateFor(acc)
	if !has {
		t.Fatal("fallback: 有兜底场景就算 hasData")
	}
	if st.HasPosition {
		t.Fatal("fallback: 没有位置包时 HasPosition 必须为 false")
	}
	if st.SceneRes != 10003 || st.SceneSource != "session" {
		t.Fatalf("fallback: sceneRes=%d sceneSource=%q", st.SceneRes, st.SceneSource)
	}
	if st.SceneName == "" {
		t.Fatal("fallback: 场景名应从 gamedata 解出来")
	}
	if st.X != 0 || st.Y != 0 || st.Z != 0 || st.Online {
		t.Fatalf("fallback: 坐标/在线不能凭空造, x=%d y=%d z=%d online=%v", st.X, st.Y, st.Z, st.Online)
	}
	if st.UIState != "unknown" {
		t.Fatalf("fallback: 本次无包, uiState 应为 unknown, 实得 %q", st.UIState)
	}

	empty, _ := s.playerStateFor("UID:NONE")
	if empty.HasData || empty.HasPosition || empty.SceneSource != "" || empty.SceneName != "" {
		t.Fatalf("无兜底账号不该有数据: %+v", empty)
	}
}
