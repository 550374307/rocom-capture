package server

import (
	"fmt"
	"strconv"
	"net/http"
	"sort"
	"sync"
)

// 抓包诊断（二开）：统计最近收到的 opcode，用于排查「某个协议为什么没生效」。
//
//	GET /api/debug/opcodes
//
// 返回 [{opcode, name, c2s, s2c}]，按总数降序。
// 只在内存里计数，不落库，服务重启清零。

var (
	opcodeMu    sync.Mutex
	opcodeCount = map[int32]*opcodeStat{}
)

type opcodeStat struct {
	C2S int
	S2C int
}

// NoteOpcode 由 pipeline 在每条消息时调用。
func NoteOpcode(op int32, s2c bool) {
	opcodeMu.Lock()
	st := opcodeCount[op]
	if st == nil {
		st = &opcodeStat{}
		opcodeCount[op] = st
	}
	if s2c {
		st.S2C++
	} else {
		st.C2S++
	}
	opcodeMu.Unlock()
}

func (s *Server) handleDebugOpcodes(w http.ResponseWriter, r *http.Request) {
	opcodeMu.Lock()
	type row struct {
		Op   int32  `json:"opcode"`
		Name string `json:"name,omitempty"`
		C2S  int    `json:"c2s"`
		S2C  int    `json:"s2c"`
	}
	out := make([]row, 0, len(opcodeCount))
	for op, st := range opcodeCount {
		out = append(out, row{Op: op, C2S: st.C2S, S2C: st.S2C})
	}
	opcodeMu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].C2S+out[i].S2C > out[j].C2S+out[j].S2C
	})
	if len(out) > 120 {
		out = out[:120]
	}
	writeJSON(w, out)
}

// handleDebugOpAges 暴露各 opcode 的最后到达时间(毫秒; -1=从未见过)。
// 用于排查「某协议还在不在来」这类时序问题(如战斗界面挂机时服务端还推不推包)。
func (s *Server) handleDebugOpAges(w http.ResponseWriter, r *http.Request) {
	s.posMu.Lock()
	o := s.ops
	s.posMu.Unlock()
	if o == nil || o.Age == nil {
		writeJSON(w, map[string]any{})
		return
	}
	out := map[string]int64{}
	for op, age := range o.Age {
		out[strconv.FormatUint(uint64(op), 10)] = age
	}
	writeJSON(w, out)
}

// handleDebugBattleOps 返回战斗相关 opcode 的最后到达时间(毫秒)与在战斗状态。
// 用途:实测「战斗界面挂机时服务端还推不推回合包」——这是战斗状态判定的关键依据。
func (s *Server) handleDebugBattleOps(w http.ResponseWriter, r *http.Request) {
	ops := []uint32{0x1316, 0x131a, 0x1322, 0x1324, 0x132c, 0x1497, 0x1498, 0x0317, 0x0319}
	ages := map[string]int64{}
	for _, op := range ops {
		ages[fmt.Sprintf("0x%04x", op)] = s.opAge(op)
	}
	active, bl := s.battleActive(r.URL.Query().Get("account"))
	out := map[string]any{"ages": ages, "inBattle": active}
	if bl != nil {
		out["rowID"] = bl.rowID
		out["cfgID"] = bl.cfgID
		out["mode"] = bl.mode
		out["startedAt"] = bl.startedAt
		out["lastActivity"] = bl.lastActivity.UnixMilli()
	}
	writeJSON(w, out)
}
