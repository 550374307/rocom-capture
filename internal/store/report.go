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
