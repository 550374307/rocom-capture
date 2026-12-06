package server

// api_admin_clean_throws.go 清理投掷记录(二开新增)。
//
// 背景: 2026-12-06 之前 throw_log 的 caught 标志被两条回填路径各写一次,
// 导致 caughtCount 翻倍(42 而实际约 21 只)。修复后历史数据仍是脏的,
// 且 target_species 大量为空, 前端显示「未知精灵」。
//
// 用法: POST /api/admin/clean_throws           清空全部
//       POST /api/admin/clean_throws?mode=dirty 只清「caught 但无 species」
//
// 必须由服务自己执行 DELETE: 库开着 WAL, 外部只读连接看不到。

import (
	"log"
	"net/http"
	"time"
)

func (s *Server) handleAdminCleanThrows(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, map[string]any{"error": "POST required"})
		return
	}
	mode := r.URL.Query().Get("mode")
	acc := r.URL.Query().Get("account")
	if acc == "" {
		acc = "UID:436266821"
	}
	sc := s.store.For(acc)
	var n int64
	var err error
	switch mode {
	case "petthrow":
		// 丢精灵(throwType=2, itemConfID=0)本来就不该被标记 caught ——
		// 双写时代 throw_catch_notify 把它也算了进去。清掉这些错误标记,
		// 只保留球(itemConfID>0)的捕获记录。
		n, err = sc.DeleteThrowsWhere("item_conf_id=0")
	case "dirty":
		// 只清「标记为捕获但没有精灵名」的记录 —— 这些是双写时代留下的,
		// 既没有名字也占用了一发, 留着只会让统计更乱。
		n, err = sc.DeleteThrowsWhere("caught=1 AND (target_species IS NULL OR target_species='')")
	default:
		// 全部清: 先存档再清空, 历史战绩不丢(前端仍能看累计)。
		var archived int64
		archived, _, err = sc.ArchiveThrows(time.Now().UnixMilli())
		if err == nil {
			log.Printf("清空投掷统计: 存档 %d 条", archived)
		}
	}
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}
	left, _ := sc.CountThrows()
	writeJSON(w, map[string]any{"deleted": n, "remaining": left, "mode": mode, "account": acc})
}
