package scene

import (
	"encoding/hex"
	"testing"
)

// 两页背包的真实样本（2026-12-06，1237 件物品 = 1000 + 237 两页）。
// 只截取包体开头：ret_info(1) total_page(2) req_page(3) bag_info(4) page_num(5) 都在最前面。
func TestParseBagInfo_PageFields(t *testing.T) {
	// page=1 的样本：0a020800 1002 1801 ...
	// 0a02 0800 = ret_info{ret_code=0}，10 02 = total_page=2，18 01 = req_page=1
	h1 := "0a02080010021801"
	b1, _ := hex.DecodeString(h1)
	_, page1, total1, _ := ParseBagInfo(b1)
	if page1 != 1 {
		t.Errorf("page = %d, want 1", page1)
	}
	if total1 != 2 {
		t.Errorf("total = %d, want 2", total1)
	}

	// page=2 的样本
	h2 := "0a02080010021802"
	b2, _ := hex.DecodeString(h2)
	_, page2, total2, _ := ParseBagInfo(b2)
	if page2 != 2 {
		t.Errorf("page = %d, want 2", page2)
	}
	if total2 != 2 {
		t.Errorf("total = %d, want 2", total2)
	}
}
