package server

import (
	"net/http"
	"time"
)

// 当前战斗状态(二开新增)——给自动跑图/自动战斗脚本用。
//
// 为什么单独一个接口:跑图脚本每 100~200ms 轮询一次,需要极小的响应体和极低的延迟。
// 数据有两个源,优先内存(毫秒级),库兜底(服务重启后仍能判断):
//   ① 内存 s.inBattle:0x1316 进战斗时挂上,0x132c 结束时摘掉;
//   ② battle_log 表里 end_time=0 的最新一行(重启后内存空,靠它恢复)。

// scriptBattle 是当前战斗状态。
type scriptBattle struct {
	InBattle    bool  `json:"inBattle"`
	BattleRow   int64 `json:"battleRow,omitempty"` // battle_log 行 id(取回合数据用)
	BattleCfgID int32 `json:"battleCfgId,omitempty"`
	BattleMode  int32 `json:"battleMode,omitempty"`
	Round       int32 `json:"round,omitempty"` // 当前回合
	Chess       bool  `json:"chess,omitempty"` // 是否龙骑士(赛季奇遇)战斗
	CanFlee     bool  `json:"canFlee"`         // 脚本是否应立即逃跑:PVE 一般可逃,PVP 不可
	AgeMs       int64 `json:"ageMs,omitempty"` // 距进战斗多久
	StartedAt   int64 `json:"startedAt,omitempty"`
}

// handleScriptBattle 返回当前是否在战斗中。
//
//	GET /api/script/battle?account=UID:xxx
//
// 跑图脚本的高频循环:一看到 inBattle=true 且 canFlee=true 就按 B 逃跑。
func (s *Server) handleScriptBattle(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)

	s.posMu.Lock()
	st, ok := s.lastBattle[acc]
	if !ok && acc == "" {
		// 单账号可省略 ?account=：从头一条顶上。必须同时置 ok=true ——
		// 早前只赋 acc/st，ok 仍 false，下面 return inBattle:false，兜底成了死代码。
		for a, v := range s.lastBattle {
			acc, st, ok = a, v, true
			break
		}
	}
	s.posMu.Unlock()

	if !ok || st == nil {
		writeJSON(w, scriptBattle{InBattle: false})
		return
	}

	out := scriptBattle{
		InBattle:    st.inBattle,
		BattleRow:   st.rowID,
		BattleCfgID: st.cfgID,
		BattleMode:  st.mode,
		Round:       st.round,
		Chess:       st.chess,
		StartedAt:   st.startedAt,
	}
	if st.inBattle && st.startedAt > 0 {
		out.AgeMs = time.Since(time.Unix(st.startedAt, 0)).Milliseconds()
	}
	// 逃跑判定:PVE(battle_mode 1)可逃;PVP(mode 2+)与龙骑士棋局不可逃。
	// battle_mode 语义见 scene.BattleEnter:1=普通PVE,2=PVP,9=活动,11=其他。
	out.CanFlee = st.inBattle && st.mode == 1
	writeJSON(w, out)
}

// battleLive 是内存里的战斗实时状态。
type battleLive struct {
	inBattle  bool
	rowID     int64
	cfgID     int32
	mode      int32
	round     int32
	chess     bool
	startedAt int64
}

// SetBattleLive 更新某账号的战斗状态(由 pipeline 在 0x1316/0x132a/0x132c 时调用)。
func (s *Server) SetBattleLive(account string, inBattle bool, rowID int64, cfgID, mode, round int32, chess bool) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastBattle == nil {
		s.lastBattle = make(map[string]*battleLive, 8)
	}
	cur := s.lastBattle[account]
	if cur == nil {
		cur = &battleLive{}
		s.lastBattle[account] = cur
	}
	cur.inBattle = inBattle
	if rowID != 0 {
		cur.rowID = rowID
	}
	if cfgID != 0 {
		cur.cfgID = cfgID
	}
	if mode != 0 {
		cur.mode = mode
	}
	if round != 0 {
		cur.round = round
	}
	cur.chess = chess
	if inBattle && cur.startedAt == 0 {
		cur.startedAt = time.Now().Unix()
	}
	if !inBattle {
		cur.startedAt = 0
	}
}
