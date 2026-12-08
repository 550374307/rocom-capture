package gamedata

import (
	"os"
	"testing"
)

func TestReviewGoldRule(t *testing.T) {
	// 2026-12-09 实测: 9 档全部吻合 review_gold = starlight x 50
	cases := []struct{ starlight, gold int }{
		{16, 800}, {24, 1200}, {28, 1400}, {32, 1600}, {40, 2000},
		{42, 2100}, {56, 2800}, {60, 3000}, {80, 4000},
	}
	for _, c := range cases {
		if ok, expect := CheckReviewGold(c.starlight, c.gold); !ok {
			t.Errorf("星光 %d: 反推 %d != 期望 %d", c.starlight, c.gold, expect)
		}
	}
}

func TestExpectedReviewGold(t *testing.T) {
	if got := ExpectedReviewGold(80); got != 4000 {
		t.Errorf("ExpectedReviewGold(80)=%d, 期望 4000", got)
	}
	if got := ExpectedReviewGold(0); got != 0 {
		t.Errorf("ExpectedReviewGold(0)=%d, 期望 0", got)
	}
}

func TestCheckReviewGoldMismatch(t *testing.T) {
	// 不一致的情况(版本调整或反推 bug)
	ok, expect := CheckReviewGold(80, 5000)
	if ok {
		t.Error("5000 与期望 4000 不符, 应返回 false")
	}
	if expect != 4000 {
		t.Errorf("期望值应为 4000, 实际 %d", expect)
	}
}

func TestRefDataLoad(t *testing.T) {
	dir := os.Getenv("ROCOM_NAVGEOM_DIR")
	if dir == "" {
		os.Setenv("ROCOM_REFDATA", "/opt/src/rocom-capture/navdata/ref_data.json")
	}
	r, err := LoadRefData()
	if err != nil {
		t.Skipf("无参考数据: %v", err)
	}
	if len(r.Terms) != 54 {
		t.Errorf("术语数=%d, 期望 54", len(r.Terms))
	}
	if len(r.Habitats) != 468 {
		t.Errorf("栖息地数=%d, 期望 468", len(r.Habitats))
	}
	t.Logf("术语 %d, 栖息地 %d, 物品 %d", len(r.Terms), len(r.Habitats), len(r.Items))
}

func TestLookupTerm(t *testing.T) {
	os.Setenv("ROCOM_REFDATA", "/opt/src/rocom-capture/navdata/ref_data.json")
	r, err := LoadRefData()
	if err != nil {
		t.Skipf("无参考数据: %v", err)
	}
	term, ok := r.LookupTerm("中毒")
	if !ok {
		t.Fatal("未找到「中毒」")
	}
	if term.Desc == "" {
		t.Error("中毒 定义为空")
	}
	t.Logf("中毒 = %s", term.Desc)
}

func TestHabitatOf(t *testing.T) {
	os.Setenv("ROCOM_REFDATA", "/opt/src/rocom-capture/navdata/ref_data.json")
	r, err := LoadRefData()
	if err != nil {
		t.Skipf("无参考数据: %v", err)
	}
	h, ok := r.HabitatOf("壳栗丝鼠")
	if !ok {
		t.Skip("未找到壳栗丝鼠")
	}
	t.Logf("壳栗丝鼠: %s / %s", h.Habitat, h.Areas)
}