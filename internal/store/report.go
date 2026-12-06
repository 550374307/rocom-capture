package store

import "time"

// 回顾(精灵报告)数据存储。
//
// 0x0253 全量下发每只精灵的 PetReportInfo，一次回顾约 522 只、分 3 页。
// 每页到达即整页 upsert；报告数据是服务器权威，无对账问题
// （与背包不同：报告表只增不改，回顾后精灵还在）。

// PetReportRow 是一只精灵的回顾记录。
type PetReportRow struct {
	Gid       uint32 `json:"gid"`
	ConfID    uint32 `json:"confId"`
	Reports   string `json:"reports"` // JSON 数组(ReportItem)
	Ratio     uint32 `json:"ratio"`
	BaseCoin  uint32 `json:"baseCoin"`
	TotalCoin uint32 `json:"totalCoin"`
}

// SetPetReports 整页 upsert 报告。
func (sc *Scoped) SetPetReports(rows []PetReportRow) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := sc.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO pet_report(account, gid, conf_id, reports, ratio, base_coin, total_coin, updated_at)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(account,gid) DO UPDATE SET
conf_id=excluded.conf_id, reports=excluded.reports, ratio=excluded.ratio,
base_coin=excluded.base_coin, total_coin=excluded.total_coin, updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().Unix()
	for _, r := range rows {
		if _, err := stmt.Exec(sc.account, r.Gid, r.ConfID, r.Reports,
			r.Ratio, r.BaseCoin, r.TotalCoin, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// PetReports 返回某账号全部精灵的回顾记录。
func (sc *Scoped) PetReports() ([]PetReportRow, error) {
	rows, err := sc.rdb.Query(`SELECT gid, conf_id, reports, ratio, base_coin, total_coin
FROM pet_report WHERE account=? ORDER BY total_coin DESC, ratio DESC`, sc.account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PetReportRow
	for rows.Next() {
		var r PetReportRow
		if err := rows.Scan(&r.Gid, &r.ConfID, &r.Reports, &r.Ratio, &r.BaseCoin, &r.TotalCoin); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// PetReportStats 是回顾统计汇总。
type PetReportStats struct {
	Total       int   `json:"total"`       // 有报告的精灵数
	TotalCoin   int64 `json:"totalCoin"`   // 全部回顾价值合计
	MaxCoin     int64 `json:"maxCoin"`     // 单只最高
	ByRatio     []RatioStat `json:"byRatio"` // 按倍率分组
}

// RatioStat 是倍率分组统计。
type RatioStat struct {
	Ratio uint32 `json:"ratio"` // 1/10000 单位
	Count int    `json:"count"`
	Coins int64  `json:"coins"`
}

// PetReportStatsFor 汇总回顾数据。
func (sc *Scoped) PetReportStatsFor() (*PetReportStats, error) {
	st := &PetReportStats{}
	byRatio := map[uint32]*RatioStat{}
	rows, err := sc.rdb.Query(`SELECT ratio, total_coin FROM pet_report WHERE account=?`, sc.account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ratio uint32
		var coin int64
		if err := rows.Scan(&ratio, &coin); err != nil {
			continue
		}
		st.Total++
		st.TotalCoin += coin
		if coin > st.MaxCoin {
			st.MaxCoin = coin
		}
		b := byRatio[ratio]
		if b == nil {
			b = &RatioStat{Ratio: ratio}
			byRatio[ratio] = b
		}
		b.Count++
		b.Coins += coin
	}
	for _, b := range byRatio {
		st.ByRatio = append(st.ByRatio, *b)
	}
	return st, nil
}


// ReportHistoryRow 是一次回顾结算的记录。
type ReportHistoryRow struct {
	AtMs      int64 `json:"atMs"`
	Count     int   `json:"count"`
	TotalCoin int64 `json:"totalCoin"`
}

// SettleReports 回顾结算：把当前报告合计记入历史并清空当前表。
// 由 0x0255(FINISH_PET_REPORT_RSP) 触发 —— 用户已领取，这批精灵不能再回顾。
func (sc *Scoped) SettleReports(nowMs int64) (ReportHistoryRow, error) {
	var hist ReportHistoryRow
	hist.AtMs = nowMs
	tx, err := sc.db.Begin()
	if err != nil {
		return hist, err
	}
	defer tx.Rollback()
	q := "SELECT count(*), COALESCE(sum(total_coin),0) FROM pet_report WHERE account=?"
	if err := tx.QueryRow(q, sc.account).Scan(&hist.Count, &hist.TotalCoin); err != nil {
		return hist, err
	}
	if hist.Count == 0 {
		return hist, nil
	}
	q2 := "INSERT INTO pet_report_history(account, at_ms, count, total_coin) VALUES(?,?,?,?)"
	if _, err := tx.Exec(q2, sc.account, nowMs, hist.Count, hist.TotalCoin); err != nil {
		return hist, err
	}
	if _, err := tx.Exec("DELETE FROM pet_report WHERE account=?", sc.account); err != nil {
		return hist, err
	}
	return hist, tx.Commit()
}

// ReportHistory 返回回顾结算历史（倒序）。
func (sc *Scoped) ReportHistory(limit int) ([]ReportHistoryRow, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	q := "SELECT at_ms, count, total_coin FROM pet_report_history WHERE account=? ORDER BY at_ms DESC LIMIT ?"
	rows, err := sc.rdb.Query(q, sc.account, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReportHistoryRow
	for rows.Next() {
		var r ReportHistoryRow
		if err := rows.Scan(&r.AtMs, &r.Count, &r.TotalCoin); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// ReportClaimedTotal 返回历史累计已领洛克贝。
func (sc *Scoped) ReportClaimedTotal() (int64, error) {
	var total int64
	q := "SELECT COALESCE(sum(total_coin),0) FROM pet_report_history WHERE account=?"
	err := sc.rdb.QueryRow(q, sc.account).Scan(&total)
	return total, err
}

