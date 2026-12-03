package server

import (
	"net/http"
	"time"
)

// 体力实时状态(二开)。
//
// 飞行消耗体力，耗尽后会缓慢被迫下落且**无法**再召唤飞行精灵免伤 ——
// 玩家原话：「体力用完会缓慢乘坐飞行精灵下落，此时收起精灵将会直接摔死」。
// 所以自动飞行必须在体力低于阈值时主动落地休息。

// staminaLive 是内存里的体力快照。
type staminaLive struct {
	Cur      int64
	Max      int64
	State    int32
	UpdatedAt int64
}

// SetStamina 更新某账号体力(由 pipeline 在 0x035f/0x1426/0x142f 时调用)。
func (s *Server) SetStamina(account string, cur, max int64, state int32) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastStamina == nil {
		s.lastStamina = make(map[string]*staminaLive, 8)
	}
	st := s.lastStamina[account]
	if st == nil {
		st = &staminaLive{}
		s.lastStamina[account] = st
	}
	if cur >= 0 {
		st.Cur = cur
	}
	if max > 0 {
		st.Max = max
	}
	st.State = state
	st.UpdatedAt = time.Now().Unix()
}

// AddStaminaDelta 按变化量调整体力(0x142f 通知只给增量)。
func (s *Server) AddStaminaDelta(account string, delta int64) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastStamina == nil {
		s.lastStamina = make(map[string]*staminaLive, 8)
	}
	st := s.lastStamina[account]
	if st == nil {
		st = &staminaLive{}
		s.lastStamina[account] = st
	}
	st.Cur += delta
	if st.Cur < 0 {
		st.Cur = 0
	}
	st.UpdatedAt = time.Now().Unix()
}

// scriptStamina 是给脚本的体力视图。
type scriptStamina struct {
	OK       bool    `json:"ok"`             // 是否拿到过体力数据
	Cur      int64   `json:"cur"`
	Max      int64   `json:"max"`
	Ratio    float64 `json:"ratio"`          // 0~1
	State    int32   `json:"state,omitempty"`
	AgeMs    int64   `json:"ageMs,omitempty"`
	Low      bool    `json:"low"`            // 是否低于安全阈值(25%)
	Critical bool    `json:"critical"`       // 是否极低(10%)，必须立刻落地
}

// handleScriptStamina 返回当前体力。
//
//	GET /api/script/stamina?account=UID:xxx
func (s *Server) handleScriptStamina(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	s.posMu.Lock()
	st := s.lastStamina[acc]
	if st == nil && acc == "" {
		for a, v := range s.lastStamina {
			acc, st = a, v
			break
		}
	}
	s.posMu.Unlock()

	if st == nil || st.Max <= 0 {
		writeJSON(w, scriptStamina{OK: false})
		return
	}
	ratio := float64(st.Cur) / float64(st.Max)
	out := scriptStamina{
		OK: true, Cur: st.Cur, Max: st.Max, Ratio: ratio, State: st.State,
		Low: ratio < 0.25, Critical: ratio < 0.10,
	}
	if st.UpdatedAt > 0 {
		out.AgeMs = time.Since(time.Unix(st.UpdatedAt, 0)).Milliseconds()
	}
	writeJSON(w, out)
}
