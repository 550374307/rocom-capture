package server

import (
	"net/http"
)

// handleScriptReports 返回回顾(精灵报告)数据。
//
//	GET /api/script/reports?account=UID:xxx
//
// 返回 {stats, reports}:
//	stats: total 只数 / totalCoin 合计 / maxCoin 单只最高 / byRatio 倍率分组
//	reports: 按 total_coin 降序的每只精灵报告(reports 字段是 JSON 字符串)
//
// 回顾价值算法见 internal/scene/report.go 头注释:
//	total_coin = base_coin × final_ratio ÷ 10000
//	final_ratio = ∏(每条 report.ratio) ÷ 10000^(n-1)
func (s *Server) handleScriptReports(w http.ResponseWriter, r *http.Request) {
	sc := s.store.For(s.acct(r))
	stats, err := sc.PetReportStatsFor()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	reports, err := sc.PetReports()
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	claimed, _ := sc.ReportClaimedTotal()
	history, _ := sc.ReportHistory(10)
	writeJSON(w, map[string]any{
		"stats": stats, "reports": reports,
		"claimedTotal": claimed, "history": history,
	})
}
