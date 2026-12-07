package gamedata

import (
	"encoding/binary"
	"encoding/json"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// 真实地形高度场(2026-12-06 接入)。
//
// 数据来源: 大世界 Landscape 高度图(ArtRes/Level/Game/BigWorld/L_Bigworld_01_Release/Heightmap/),
// 由 /root/hm/decode.py 解出 380 瓦片拼接成 2521×2395 的 uint16 网格。
// 详见 docs/TERRAIN_BREAKTHROUGH.md。
//
// 用途: 判断角色周围是否有悬崖/陡坡(跑图安全)、坡度、沿某方向的落差。
// 精度: 1 raw LSB = 1.5625 cm;网格间距 2 m。
//
// 坐标映射(实测校准): 世界 x -> 网格列(gx), 世界 y -> 网格行(gy)。
// 反向(gy -> y)是错的, 会差几公里。

// heightMeta 是 heightfield.json 的内容。
type heightMeta struct {
	Format          string  `json:"format"`
	Width           int     `json:"width"`
	Height          int     `json:"height"`
	OriginWorldCm   [2]int32 `json:"origin_world_cm"`
	SpacingCm       int     `json:"spacing_cm"`
	HeightFormula   string  `json:"height_formula"`
	Source          string  `json:"source"`
	Verified        string  `json:"verified"`
}

// HeightField 是可查询的地形高度场。
type HeightField struct {
	meta     heightMeta
	raw      []byte // uint16 little-endian, row-major
	minZ     int32
	maxZ     int32
}

var (
	hfOnce  sync.Once
	hfCache *HeightField
)

// heightFieldPaths 是数据文件的候选路径(照 scene3d.json 的做法)。
func heightFieldPaths() []string {
	// ROCOM_TERRAIN_DIR 可覆盖数据目录(测试与非常规部署用)。
	if d := os.Getenv("ROCOM_TERRAIN_DIR"); d != "" {
		return []string{filepath.Join(d, "heightfield.raw")}
	}
	exeDir := filepath.Dir(os.Args[0])
	return []string{
		"internal/gamedata/data/heightfield.raw",
		"data/heightfield.raw",
		filepath.Join(exeDir, "heightfield.raw"),
		filepath.Join(exeDir, "data", "heightfield.raw"),
		filepath.Join(exeDir, "..", "gamedata", "data", "heightfield.raw"),
	}
}

// LoadHeightField 惰性加载高度场(约 12MB, 常驻内存)。找不到文件返回 nil。
func LoadHeightField() *HeightField {
	hfOnce.Do(func() {
		var metaPaths []string
		for _, p := range heightFieldPaths() {
			metaPaths = append(metaPaths,
				filepath.Join(filepath.Dir(p), "heightfield.json"))
		}
		for i, p := range heightFieldPaths() {
			metaPath := filepath.Join(filepath.Dir(p), "heightfield.json")
			mb, err := os.ReadFile(metaPath)
			if err != nil {
				continue
			}
			var m heightMeta
			if err := json.Unmarshal(mb, &m); err != nil || m.Width <= 0 || m.Height <= 0 {
				continue
			}
			raw, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			need := m.Width * m.Height * 2
			if len(raw) < need {
				log.Printf("高度场数据不完整: %s (%d < %d 字节)", p, len(raw), need)
				continue
			}
			hfCache = &HeightField{meta: m, raw: raw[:need]}
			hfCache.computeRange()
			log.Printf("地形高度场已加载: %s (原 %s, 元数据 %s)", p, metaPaths[i], metaPath)
			break
		}
		if hfCache == nil {
			log.Printf("地形高度场加载失败：尝试过 %v，均未找到 heightfield.raw", heightFieldPaths())
		}
	})
	return hfCache
}

// computeRange 统计高度范围(给前端做色阶)。
func (h *HeightField) computeRange() {
	minZ, maxZ := int32(1<<30), int32(-1<<30)
	for gy := 0; gy < h.meta.Height; gy++ {
		for gx := 0; gx < h.meta.Width; gx++ {
			v := h.rawAt(gx, gy)
			if v == 0xFFFF {
				continue
			}
			z := h.rawToZ(v)
			if z < minZ {
				minZ = z
			}
			if z > maxZ {
				maxZ = z
			}
		}
	}
	h.minZ, h.maxZ = minZ, maxZ
}

// rawAt 取网格原始值, 越界或空洞返回 0xFFFF。
func (h *HeightField) rawAt(gx, gy int) uint16 {
	if gx < 0 || gy < 0 || gx >= h.meta.Width || gy >= h.meta.Height {
		return 0xFFFF
	}
	return binary.LittleEndian.Uint16(h.raw[(gy*h.meta.Width+gx)*2:])
}

// rawToZ 把原始值换算成世界 z(厘米)。
// worldZ_cm = 40000 + (raw - 32768) / 128 * 200
func (h *HeightField) rawToZ(v uint16) int32 {
	return 40000 + int32(int32(v)-32768)/128*200
}

// ZAtCm 查询世界坐标(厘米)处的地形高度(厘米)。
// 用双线性插值 —— 网格间距 2m, 而角色位置一般不在格点上。
// 越界返回 false。
func (h *HeightField) ZAtCm(x, y int32) (int32, bool) {
	if h == nil {
		return 0, false
	}
	fx := float64(x-h.meta.OriginWorldCm[0]) / float64(h.meta.SpacingCm)
	fy := float64(y-h.meta.OriginWorldCm[1]) / float64(h.meta.SpacingCm)
	jx := int(fx)
	jy := int(fy)
	tx := fx - float64(jx)
	ty := fy - float64(jy)

	var z [4]int32
	for i, d := range [][2]int{{0, 0}, {1, 0}, {0, 1}, {1, 1}} {
		v := h.rawAt(jx+d[0], jy+d[1])
		if v == 0xFFFF {
			return 0, false
		}
		z[i] = h.rawToZ(v)
	}
	z00, z10, z01, z11 := z[0], z[1], z[2], z[3]
	return int32((float64(z00)*(1-tx)+float64(z10)*tx)*(1-ty) +
		(float64(z01)*(1-tx)+float64(z11)*tx)*ty), true
}

// SlopeAtCm 查询坡度(米/米, 即 tan 值)。缺数据返回 false。
func (h *HeightField) SlopeAtCm(x, y int32) (float64, bool) {
	dx, dy, ok := h.gradient(x, y)
	if !ok {
		return 0, false
	}
	return math.Sqrt(dx*dx + dy*dy), true
}

// gradient 返回 (dz/dx, dz/dy), 单位 米/米。
func (h *HeightField) gradient(x, y int32) (float64, float64, bool) {
	sp := float64(h.meta.SpacingCm)
	zx0, ok0 := h.ZAtCm(x-int32(sp), y)
	zx1, ok1 := h.ZAtCm(x+int32(sp), y)
	zy0, ok2 := h.ZAtCm(x, y-int32(sp))
	zy1, ok3 := h.ZAtCm(x, y+int32(sp))
	if !ok0 || !ok1 || !ok2 || !ok3 {
		return 0, 0, false
	}
	dx := (float64(zx1) - float64(zx0)) / (2 * sp) // cm/cm
	dy := (float64(zy1) - float64(zy0)) / (2 * sp)
	return dx, dy, true
}

// ProfileCm 沿方位角 brg(度) 从 (x,y) 走 distCm, 返回每 2m 一个采样点的 z。
// 用于看前方有没有悬崖。
func (h *HeightField) ProfileCm(x, y int32, brg float64, distCm int32) []int32 {
	if h == nil || distCm <= 0 {
		return nil
	}
	step := int32(h.meta.SpacingCm)
	var out []int32
	for d := int32(0); d <= distCm; d += step {
		px := x + int32(float64(d)*cosDeg(brg))
		py := y + int32(float64(d)*sinDeg(brg))
		z, ok := h.ZAtCm(px, py)
		if !ok {
			break
		}
		out = append(out, z)
	}
	return out
}

// MaxDropCm 沿方位角 brg(度) 走 distCm 内的最大落差(米, 正数=向下)。
// 返回 (最大落差米, 发生在第几米)。
func (h *HeightField) MaxDropCm(x, y int32, brg float64, distCm int32) (float64, int32, bool) {
	prof := h.ProfileCm(x, y, brg, distCm)
	if len(prof) < 2 {
		return 0, 0, false
	}
	maxDrop := 0.0
	maxDist := int32(0)
	for i := 1; i < len(prof); i++ {
		d := float64(prof[0]-prof[i]) / 100.0 // 米
		if d > maxDrop {
			maxDrop = d
			maxDist = int32(i) * int32(h.meta.SpacingCm)
		}
	}
	return maxDrop, maxDist, true
}

// cosDeg/sinDeg 是角度制三角函数。
func cosDeg(d float64) float64 {
	r := d * 3.14159265358979 / 180
	return math.Cos(r)
}

func sinDeg(d float64) float64 {
	r := d * 3.14159265358979 / 180
	return math.Sin(r)
}
// MinZ 是高度场的最低点(厘米)。
func (h *HeightField) MinZ() int32 {
	if h == nil {
		return 0
	}
	return h.minZ
}

// MaxZ 是高度场的最高点(厘米)。
func (h *HeightField) MaxZ() int32 {
	if h == nil {
		return 0
	}
	return h.maxZ
}
