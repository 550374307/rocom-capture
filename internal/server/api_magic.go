package server

import (
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// 魔力值(角色血量)查询(2026-12-09 接入)。
//
// 协议与实测见 docs/MAGIC_HP.md:
//   0x0208 ZoneSubRoleHpReq  f1=变化量 f2=原因 f3=半伤
//   0x0415 复活传送 —— 与 sub_val=6 配对确认摔死(6/6 命中)
//
//	GET /api/magic/hp?account=UID:xxx&limit=100
//	  -> {account, stats:{...}, rows:[{atMs,subVal,subReason,halfInjure,death}]}
//
// **限制**: 协议只报变化量, 不含当前血量。
// 要算当前值必须有已知基准(魔力之源回满)后累加。

// handleMagicHp 返回该账号的魔力值事件与统计。
func (s *Server) handleMagicHp(w http.ResponseWriter, r *http.Request) {
	acc := r.URL.Query().Get("account")
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "account 必填")
		return
	}
	limit := 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}

	stats, err := s.store.StatsMagicHp(acc)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	rows, err := s.store.ListMagicHp(acc, limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []store.MagicHpRow{}
	}

	writeJSON(w, map[string]any{
		"account": acc,
		"stats":   stats,
		"rows":    rows,
	})
}