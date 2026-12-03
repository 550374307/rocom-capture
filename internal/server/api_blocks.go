package server

import "net/http"

// SetMapBlocks 记录已解锁的地图区块。
func (s *Server) SetMapBlocks(account string, blocks []int32) {
	if account == "" || len(blocks) == 0 {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastMapBlocks == nil {
		s.lastMapBlocks = map[string][]int32{}
	}
	s.lastMapBlocks[account] = blocks
}

// handleScriptMapBlocks 返回已解锁的地图区块。
//
//	GET /api/script/mapblocks?account=UID:xxx
func (s *Server) handleScriptMapBlocks(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	s.posMu.Lock()
	b := s.lastMapBlocks[acc]
	s.posMu.Unlock()
	if b == nil {
		writeJSON(w, []int32{})
		return
	}
	writeJSON(w, b)
}
