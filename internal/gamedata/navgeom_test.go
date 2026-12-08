package gamedata

import (
	"os"
	"testing"
)

func TestNavGeoLoad(t *testing.T) {
	dir := os.Getenv("ROCOM_NAVGEOM_DIR")
	if dir == "" {
		dir = "/root/Downloads/rocom/_navmesh_probe/out"
		os.Setenv("ROCOM_NAVGEOM_DIR", dir)
	}
	g, err := LoadNavGeo()
	if err != nil {
		t.Skipf("无 navgeom 数据: %v", err)
	}
	if g.TileCount() != 380 {
		t.Errorf("TileCount=%d, 期望 380", g.TileCount())
	}
	tile := g.TileOf(437650, 709824)
	if tile == nil {
		t.Fatal("找不到桥所在瓦片")
	}
	t.Logf("桥瓦片 id=%d z=[%.0f,%.0f] tris=%d", tile.ID, tile.ZMin, tile.ZMax, tile.Tris)
}

func TestNavGeoHeightsAt(t *testing.T) {
	os.Setenv("ROCOM_NAVGEOM_DIR", "/root/Downloads/rocom/_navmesh_probe/out")
	g, err := LoadNavGeo()
	if err != nil {
		t.Skipf("无数据: %v", err)
	}
	hs, err := g.HeightsAt(433400, 685400)
	if err != nil {
		t.Fatalf("HeightsAt 失败: %v", err)
	}
	if len(hs) == 0 {
		t.Fatal("应至少有一个高度层")
	}
	t.Logf("(433400,685400) 高度层: %v", hs)
	if hs[0] < 800 || hs[0] > 1100 {
		t.Errorf("高度 %.0f 超出预期(高度场约 936)", hs[0])
	}
}

func TestNavGeoBridgeNotIncluded(t *testing.T) {
	// 验证已知限制: 桥面不在 navgeom 里
	os.Setenv("ROCOM_NAVGEOM_DIR", "/root/Downloads/rocom/_navmesh_probe/out")
	g, err := LoadNavGeo()
	if err != nil {
		t.Skipf("无数据: %v", err)
	}
	hs, _ := g.HeightsAt(437797, 709498)
	for _, z := range hs {
		if z > 100 && z < 400 {
			t.Errorf("发现桥面高度 %.0f (实际玩家站 z=243) — 说明限制已解除, 更新文档", z)
		}
	}
	t.Logf("桥上点 (437797,709498) 高度层: %v (无桥面, 符合已知限制)", hs)
}
