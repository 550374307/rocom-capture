package server

import (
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
