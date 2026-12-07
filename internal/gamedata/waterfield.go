package gamedata

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
)

// 水域掩码(2026-12-06 接入)。
//
// 数据源: 大世界瓦片关卡里的水面 Actor ——
//   ArtRes/Level/Game/BigWorld/L_Bigworld_01_Release/Heightmap/HeightMap_x*_y*.umap
//   → StaticMeshActor(WaterMeshBaker/SplitedWater) → StaticMeshComponent.RelativeLocation
// 每个水块是一个矩形面, 范围取静态网格的 ExtendedBounds。
// 涟漪装饰(Ripple)已排除 —— 它是贴地特效, 不是可游泳区域。
//
// 坐标与高度图一致: 世界 x → 网格列 gx, 世界 y → 网格行 gy, 间距 2m。
//
// 用途: 跑图前判断路径上有没有水要绕开。

// waterMeta 是 waterfield.json 的内容。
type waterMeta struct {
	Format        string `json:"format"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	OriginWorldCm [2]int32 `json:"origin_world_cm"`
	SpacingCm     int    `json:"spacing_cm"`
	Source        string `json:"source"`
	WaterCells    int    `json:"water_cells"`
}

// WaterField 是可查询的水域掩码(每格 1 bit)。
type WaterField struct {
	meta waterMeta
	bits []byte
}

var (
	wfOnce  sync.Once
	wfCache *WaterField
)

// LoadWaterField 惰性加载水域掩码(约 740KB, 常驻内存)。找不到返回 nil。
func LoadWaterField() *WaterField {
	wfOnce.Do(func() {
		for _, p := range waterFieldPaths() {
			metaPath := filepath.Join(filepath.Dir(p), "waterfield.json")
			mb, err := os.ReadFile(metaPath)
			if err != nil {
				continue
			}
			var m waterMeta
			if err := json.Unmarshal(mb, &m); err != nil || m.Width <= 0 || m.Height <= 0 {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			need := (m.Width*m.Height + 7) / 8
			if len(raw) < need {
				log.Printf("水域掩码数据不完整: %s (%d < %d 字节)", p, len(raw), need)
				continue
			}
			wfCache = &WaterField{meta: m, bits: raw[:need]}
			log.Printf("水域掩码已加载: %s (%d 个水格)", p, m.WaterCells)
			break
		}
		if wfCache == nil {
			log.Printf("水域掩码加载失败：尝试过 %v，均未找到 waterfield.raw", waterFieldPaths())
		}
	})
	return wfCache
}

// waterFieldPaths 是水域数据的候选路径(与高度场同一套布局)。
func waterFieldPaths() []string {
	if d := os.Getenv("ROCOM_TERRAIN_DIR"); d != "" {
		return []string{filepath.Join(d, "waterfield.raw")}
	}
	exeDir := filepath.Dir(os.Args[0])
	return []string{
		"internal/gamedata/data/waterfield.raw",
		"data/waterfield.raw",
		filepath.Join(exeDir, "waterfield.raw"),
		filepath.Join(exeDir, "data", "waterfield.raw"),
		filepath.Join(exeDir, "..", "gamedata", "data", "waterfield.raw"),
	}
}

// IsWaterCm 查询世界坐标(厘米)处是否在水域内。越界返回 false。
func (w *WaterField) IsWaterCm(x, y int32) bool {
	if w == nil {
		return false
	}
	gx := int((x - w.meta.OriginWorldCm[0]) / int32(w.meta.SpacingCm))
	gy := int((y - w.meta.OriginWorldCm[1]) / int32(w.meta.SpacingCm))
	return w.at(gx, gy)
}

// at 查网格格是否为水。
func (w *WaterField) at(gx, gy int) bool {
	if gx < 0 || gy < 0 || gx >= w.meta.Width || gy >= w.meta.Height {
		return false
	}
	idx := gy*w.meta.Width + gx
	return w.bits[idx>>3]&(1<<(idx&7)) != 0
}

// WaterAlongCm 沿方位角 brg(度) 从 (x,y) 走 distCm, 返回是否经过水域。
// step 是采样步长(厘米), 一般用高度场的网格间距。
//
// 用于跑图前判断「这条路上要不要绕开水」。
func (w *WaterField) WaterAlongCm(x, y int32, brg float64, distCm int32, step int32) (hit bool, hitX, hitY int32) {
	if w == nil {
		return false, 0, 0
	}
	if step <= 0 {
		step = 200
	}
	for d := int32(0); d <= distCm; d += step {
		px := x + int32(float64(d)*cosDeg(brg))
		py := y + int32(float64(d)*sinDeg(brg))
		if w.IsWaterCm(px, py) {
			return true, px, py
		}
	}
	return false, 0, 0
}

// WaterCellsInRadiusCm 统计以 (x,y) 为中心、半径 r 厘米内的水格比例(0~1)。
// 用于判断「这里是不是大片水域」。
func (w *WaterField) WaterCellsInRadiusCm(x, y int32, r int32) float64 {
	if w == nil || r <= 0 {
		return 0
	}
	step := int32(w.meta.SpacingCm)
	total := 0
	water := 0
	for dy := -r; dy <= r; dy += step {
		for dx := -r; dx <= r; dx += step {
			total++
			if w.IsWaterCm(x+dx, y+dy) {
				water++
			}
		}
	}
	if total == 0 {
		return 0
	}
	return float64(water) / float64(total)
}