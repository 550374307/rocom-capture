package server

import (
	"net/http"
	"strconv"
)

// handleScriptThrows 返回最近的投掷记录 + 统计汇总。
//
//	GET /api/script/throws?limit=100&window=0
//	  limit  最近多少条明细（默认 100，最大 500）
//	  window 统计窗口条数（0/省略 = 全部）
//
// 字段含义见 internal/store/throw.go 的 ThrowLog / ThrowStats。
func (s *Server) handleScriptThrows(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := 100
	if v := q.Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			limit = n
		}
	}
	window := 0
	if v := q.Get("window"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			window = n
		}
	}
	// account 必填: 投掷记录归属到具体账号, 兜底猜账号会静默返回空数据(见 acctStrict 注释)。
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	sc := s.store.For(acc)
	list, err := sc.ListThrows(limit)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, err := sc.StatsThrows(window)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, map[string]any{"throws": list, "stats": stats})
}
