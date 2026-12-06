package gamedata

import "testing"

// 确认投掷物 id 能从 embed 的 bag_items.json 里查到名字。
// 2026-12-06：接口返回的 itemName 一直为空，排查时先排除这一步。
func TestBagItem_ThrowBall(t *testing.T) {
	db, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if info, ok := db.BagItem(100274); ok {
		t.Logf("100274 -> %q", info.Name)
		if info.Name == "" {
			t.Error("名字为空")
		}
	} else {
		t.Error("BagItem(100274) 未找到")
	}
}
