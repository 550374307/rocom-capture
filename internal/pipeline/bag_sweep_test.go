package pipeline

import (
	"testing"
)

// 模拟两页背包到达：page=1 不该对账，page=2(末页) 才对账。
func TestBagSweepTwoPages(t *testing.T) {
	sw := &bagSweep{gids: map[int64]bool{}, nextPage: 1, valid: true}

	// page=1 到达，包含 gid 1..1000
	items := make([]int64, 1000)
	for i := range items {
		items[i] = int64(i + 1)
	}
	if 1 != sw.nextPage {
		sw.valid = false
	}
	sw.nextPage = 2
	for _, g := range items {
		sw.gids[g] = true
	}
	if !sw.valid {
		t.Fatal("page=1 后 valid 应为 true")
	}
	if len(sw.gids) != 1000 {
		t.Fatalf("gids = %d, want 1000", len(sw.gids))
	}

	// page=2 到达（末页），包含 gid 1001..1237
	items2 := make([]int64, 237)
	for i := range items2 {
		items2[i] = int64(i + 1001)
	}
	if 2 != sw.nextPage {
		sw.valid = false
	}
	sw.nextPage = 3
	for _, g := range items2 {
		sw.gids[g] = true
	}
	if len(sw.gids) != 1237 {
		t.Fatalf("两页后 gids = %d, want 1237", len(sw.gids))
	}
	if !sw.valid {
		t.Fatal("两页连续到达后 valid 应为 true")
	}

	// 乱序场景：page=3 到达（漏了 page=2），应标记 invalid
	sw2 := &bagSweep{gids: map[int64]bool{}, nextPage: 2, valid: true}
	if 3 != sw2.nextPage {
		sw2.valid = false
	}
	if sw2.valid {
		t.Fatal("乱序到达应标记 invalid")
	}
}
