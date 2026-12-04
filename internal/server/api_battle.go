package server

import (
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// handleBattles 返回本账号最近的战斗记录(按 id 倒序)。
//
// 查询参数:limit(默认 100,上限 500)、beforeId(翻页)、chess=1(只看龙棋士战斗)。
// 列表不含 raw 原文(单场十几 KB),只给 rawLen;要原文用 /api/battles/{id}。
func (s *Server) handleBattles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	beforeID, _ := strconv.Atoi(q.Get("beforeId"))
	onlyChess := q.Get("chess") == "1"
	list, err := s.store.For(s.acct(r)).ListBattles(limit, beforeID, onlyChess)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if list == nil {
		list = []*store.BattleEncounter{}
	}
	writeJSON(w, list)
}

// handleBattle 返回单场战斗的完整记录,含 0x1316 解密的原始字节(base64)。
// 原始字节交给调用方用 pbdesc 自行解码,便于逆向战斗逻辑与离线重放。
func (s *Server) handleBattle(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "bad id", 400)
		return
	}
	b, err := s.store.For(s.acct(r)).BattleByID(id)
	if err != nil {
		// 返回 JSON 而不是纯文本:前端按 JSON 解析,纯文本会抛 SyntaxError。
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{
		"battle":  b,
		"rawBody": b.RawBody, // []byte -> base64(encoding/json 默认行为)
	})
}

// handleBattleCount 返回战斗记录总数,供前端显示。
func (s *Server) handleBattleCount(w http.ResponseWriter, r *http.Request) {
	n, err := s.store.For(s.acct(r)).CountBattles()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, map[string]any{"count": n})
}
