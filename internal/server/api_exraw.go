package server

import (
	"encoding/hex"
	"net/http"
	"os"
	"sync"
)

// 探索进度原始数据转储（临时诊断）。
//
// 目的：确认「精灵踪迹」这一类的 npc_id 到底是什么。
// 之前按 WORLD_EXPLORING_STATISTIC_CONF 推断是 0，但表里根本没有 npc_id=0 的行，
// 说明真实编码与配置的 option.npc_id 不同。直接把 0x0152 里
// layered_world_map_explore_info 的每个 explore_info 原样打出来最快。
//
//	GET /api/debug/explore-raw
var (
	exploreRawMu  sync.Mutex
	exploreRawBuf [][]string
)

// NoteExploreRaw 由 pipeline 把原始字段写入。
func NoteExploreRaw(lines []string) {
	if len(lines) == 0 {
		return
	}
	exploreRawMu.Lock()
	exploreRawBuf = append(exploreRawBuf, lines)
	if len(exploreRawBuf) > 8 {
		exploreRawBuf = exploreRawBuf[len(exploreRawBuf)-8:]
	}
	exploreRawMu.Unlock()
}

func (s *Server) handleDebugExploreRaw(w http.ResponseWriter, r *http.Request) {
	exploreRawMu.Lock()
	out := make([][]string, len(exploreRawBuf))
	copy(out, exploreRawBuf)
	exploreRawMu.Unlock()
	writeJSON(w, out)
}

var _ = hex.EncodeToString
var _ = os.Getenv
