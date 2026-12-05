package server

// api_admin_clean_gathers.go 一次性清理采集点库中的噪声(二开新增)。
//
// 背景: gather_point 早期入库时还没有 GatherNpcInfo 白名单,
// 把 AOI 下发的全部实体(含大世界场景座椅)都写进了库, 导致
// /api/script/gathers 返回 16 条座椅 + 8 条空名。
//
// 必须由服务自己执行 DELETE: 库开着 WAL, 外部只读连接看不到表。

import (
	"net/http"
)

func (s *Server) handleAdminCleanGathers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]any{"error": "POST required"})
		return
	}
	conds := []string{
		"name LIKE '%座椅%' OR name LIKE '%长椅%' OR name LIKE '%长凳%' OR name LIKE '%凳子%'",
		"name = '' OR name IS NULL",
		"kind = 'teleport'",
	}
	result := map[string]any{}
	total := 0
	for _, c := range conds {
		n, err := s.store.DeleteGatherPointsWhere(c)
		if err != nil {
			result[c] = err.Error()
			continue
		}
		result[c] = n
		total += int(n)
	}
	after, _ := s.store.CountGatherPoints()
	writeJSON(w, map[string]any{
		"deleted":      result,
		"deletedTotal": total,
		"remaining":    after,
	})
}
