package store

import (
	"testing"
)

// SettleReports 结算：当前报告合计记入历史并清空当前表。
func TestSettleReports(t *testing.T) {
	st := newTestStore(t)
	sc := st.For("UID:test")

	// 写入 3 只报告
	rows := []PetReportRow{
		{Gid: 1, ConfID: 100, Ratio: 60000, BaseCoin: 1800, TotalCoin: 10800},
		{Gid: 2, ConfID: 101, Ratio: 50000, BaseCoin: 2400, TotalCoin: 12000},
		{Gid: 3, ConfID: 102, Ratio: 10000, BaseCoin: 4500, TotalCoin: 4500},
	}
	if err := sc.SetPetReports(rows); err != nil {
		t.Fatal(err)
	}

	// 结算
	hist, err := sc.SettleReports(1700000000000)
	if err != nil {
		t.Fatal(err)
	}
	if hist.Count != 3 {
		t.Errorf("count = %d, want 3", hist.Count)
	}
	if hist.TotalCoin != 10800+12000+4500 {
		t.Errorf("total = %d, want %d", hist.TotalCoin, 10800+12000+4500)
	}

	// 当前表应清空
	stats, err := sc.PetReportStatsFor()
	if err != nil {
		t.Fatal(err)
	}
	if stats.Total != 0 {
		t.Errorf("结算后 total = %d, want 0", stats.Total)
	}

	// 历史应可查
	hists, err := sc.ReportHistory(10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hists) != 1 {
		t.Fatalf("history = %d, want 1", len(hists))
	}
	if hists[0].Count != 3 {
		t.Errorf("hist count = %d, want 3", hists[0].Count)
	}

	// 已领累计
	claimed, err := sc.ReportClaimedTotal()
	if err != nil {
		t.Fatal(err)
	}
	if claimed != 10800+12000+4500 {
		t.Errorf("claimed = %d, want %d", claimed, 10800+12000+4500)
	}

	// 空结算不写历史
	_, err = sc.SettleReports(1700000001000)
	if err != nil {
		t.Fatal(err)
	}
	hists, _ = sc.ReportHistory(10)
	if len(hists) != 1 {
		t.Errorf("空结算后 history = %d, want 1", len(hists))
	}
}
