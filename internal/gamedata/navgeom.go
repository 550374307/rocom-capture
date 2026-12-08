package gamedata

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
)

// navgeom 三维可行走几何(2026-12-09 接入)。
//
// ## 为什么需要它
//
// 高度场(heightfield)是 2.5D 的 —— 每个网格只有一个 z 值。
// 桥、码头悬空平台、洞穴这类「同一 xy 有上下两层」的结构表达不了。
// 实测桥坐标: 玩家站在桥上 z=243, 高度场记录的是河床 z=-122, 差 365cm。
//
// navgeom 是完整三维三角面, 同一 xy 能查到多个相交 z。
//
// ## 数据来源
//
// `/root/Downloads/rocom/_navmesh_probe/out/navgeom.bin` + `.idx`
// 由 `_navmesh_probe/navgeom/Program.cs` 从 pak 提取, 耗时 96 分钟。
//
// 实测统计(380 瓦片):
//   totalTris = 50,523,021 (terrain 12.07M, object 38.46M)
//   来源: NavCollision 33.94M / RenderLod0 7.56M / Convex 0.13M / Box 5K
//   与高度场对照: 中位差 3cm, 绝大多数 <35cm
//
// ## 已知限制
//
// **不含桥面/码头平台**。实测四个桥相关坐标, navgeom 的高度层都只有河床:
//   桥下 (437650,709824) 实际z=-56   navgeom: [-265..-250, -38]
//   桥上 (437797,709498) 实际z=243   navgeom: [-251..-239, -120]
//   拱桥内 (411613,653078) 实际z=-202 navgeom: [-575..-87]
//   卡住点 (411445,653110) 实际z=266 navgeom: [-464, -87]
//
// 原因: navgeom 收的是 NavCollision(UE Recast 的输入), 桥面是装饰性 Mesh,
// 没有 NavCollision 数据。所以桥洞问题**不能靠 navgeom 解决**。
//
// ## 文件格式
//
// navgeom.bin:
//   头: "NAVGEO01"(8B) + sceneCount(u32)
//   每场景: ti(u32) ox(i32) oy(i32) side(i32) zmin(f32) zmax(f32)
//           然后 tris 个三角面, 每面 9 个 float: (x0,y0,z0, x1,y1,z1, x2,y2,z2)
//
// navgeom.idx:
//   头: "NAVIDX01"(8B) + count(u32)
//   每条 40B: id(u32) ox(i32) oy(i32) side(i32) zmin(f32) zmax(f32)
//            off(i64) tris(u32) pad(u32)

var (
	navGeoOnce sync.Once
	navGeo     *NavGeo
	navGeoErr  error
)

// NavTile 一个瓦片的索引项。
type NavTile struct {
	ID   uint32
	Ox   int32
	Oy   int32
	Side int32
	ZMin float32
	ZMax float32
	Off  int64
	Tris uint32
}

// NavGeo 全部瓦片索引(不常驻三角面, 按需读)。
type NavGeo struct {
	binPath string
	tiles   []NavTile
	byID    map[uint32]int
}

// NavGeoPaths 返回 navgeom 文件路径。
// 优先 ROCOM_NAVGEOM_DIR 环境变量, 否则用默认目录。
func navGeoPaths() (bin string, idx string) {
	dir := os.Getenv("ROCOM_NAVGEOM_DIR")
	if dir == "" {
		dir = "/opt/rocom/navgeom"
	}
	return filepath.Join(dir, "navgeom.bin"), filepath.Join(dir, "navgeom.idx")
}

// LoadNavGeo 加载索引(只读 idx, 不读 1.8GB 的 bin)。
func LoadNavGeo() (*NavGeo, error) {
	navGeoOnce.Do(func() {
		navGeo, navGeoErr = loadNavGeo()
	})
	return navGeo, navGeoErr
}

func loadNavGeo() (*NavGeo, error) {
	binPath, idxPath := navGeoPaths()
	data, err := os.ReadFile(idxPath)
	if err != nil {
		return nil, fmt.Errorf("读 navgeom.idx: %w", err)
	}
	if len(data) < 12 || string(data[:8]) != "NAVIDX01" {
		return nil, fmt.Errorf("navgeom.idx 格式不对")
	}
	count := int(binary.LittleEndian.Uint32(data[8:12]))
	if len(data) < 12+count*40 {
		return nil, fmt.Errorf("navgeom.idx 长度不足: %d 条需要 %d 字节, 实际 %d", count, 12+count*40, len(data))
	}
	g := &NavGeo{
		binPath: binPath,
		tiles:   make([]NavTile, 0, count),
		byID:    make(map[uint32]int, count),
	}
	for i := 0; i < count; i++ {
		b := data[12+i*40 : 12+(i+1)*40]
		t := NavTile{
			ID:   binary.LittleEndian.Uint32(b[0:4]),
			Ox:   int32(binary.LittleEndian.Uint32(b[4:8])),
			Oy:   int32(binary.LittleEndian.Uint32(b[8:12])),
			Side: int32(binary.LittleEndian.Uint32(b[12:16])),
			ZMin: math.Float32frombits(binary.LittleEndian.Uint32(b[16:20])),
			ZMax: math.Float32frombits(binary.LittleEndian.Uint32(b[20:24])),
			Off:  int64(binary.LittleEndian.Uint64(b[24:32])),
			Tris: binary.LittleEndian.Uint32(b[32:36]),
		}
		g.byID[t.ID] = len(g.tiles)
		g.tiles = append(g.tiles, t)
	}
	return g, nil
}

// TileOf 找包含该世界坐标的瓦片。
func (g *NavGeo) TileOf(x, y int32) *NavTile {
	for i := range g.tiles {
		t := &g.tiles[i]
		if x >= t.Ox && x < t.Ox+t.Side && y >= t.Oy && y < t.Oy+t.Side {
			return t
		}
	}
	return nil
}

// TileCount 瓦片数。
func (g *NavGeo) TileCount() int { return len(g.tiles) }
// HeightsAt 返回该世界坐标处所有相交三角面的高度(升序)。
//
// 这是 navgeom 相对高度场的核心价值: 同一 xy 可能返回多个 z,
// 代表「上下重叠」的结构(洞穴层、悬空平台等)。
//
// **注意**: 桥面/码头平台不在 navgeom 里(见文件头说明),
// 所以这个函数查不到桥。它查的是 NavCollision 几何。
func (g *NavGeo) HeightsAt(x, y int32) ([]float32, error) {
	t := g.TileOf(x, y)
	if t == nil {
		return nil, nil
	}
	f, err := os.Open(g.binPath)
	if err != nil {
		return nil, fmt.Errorf("打开 navgeom.bin: %w", err)
	}
	defer f.Close()

	// 跳到三角面数据(8 字节文件头 + off + 24 字节场景头)
	if _, err := f.Seek(8+t.Off+24, 0); err != nil {
		return nil, fmt.Errorf("定位三角面: %w", err)
	}

	const triBytes = 9 * 4
	buf := make([]byte, triBytes)
	fx, fy := float32(x), float32(y)
	var out []float32
	for i := uint32(0); i < t.Tris; i++ {
		if _, err := f.Read(buf); err != nil {
			break
		}
		var v [9]float32
		for j := 0; j < 9; j++ {
			v[j] = math.Float32frombits(binary.LittleEndian.Uint32(buf[j*4 : j*4+4]))
		}
		// 顶点布局实测是 (高度, x, y), 不是 (x, y, z)。
		// Python 侧验证: v[b+1], v[b+4], v[b+7] 是 x; v[b+2], v[b+5], v[b+8] 是 y。
		// 高度在 v[b], v[b+3], v[b+6]。
		x1, y1, x2, y2, x3, y3 := v[1], v[2], v[4], v[5], v[7], v[8]
		if fx < min32(x1, x2, x3) || fx > max32(x1, x2, x3) {
			continue
		}
		if fy < min32(y1, y2, y3) || fy > max32(y1, y2, y3) {
			continue
		}
		den := (y2-y3)*(x1-x3) + (x3-x2)*(y1-y3)
		if den > -1e-6 && den < 1e-6 {
			continue
		}
		a := ((y2-y3)*(fx-x3) + (x3-x2)*(fy-y3)) / den
		b := ((y3-y1)*(fx-x3) + (x1-x3)*(fy-y3)) / den
		c := 1 - a - b
		if a < -0.01 || b < -0.01 || c < -0.01 {
			continue
		}
		out = append(out, a*v[0]+b*v[3]+c*v[6])
	}
	sortFloat32(out)
	return out, nil
}

func min32(a, b, c float32) float32 {
	m := a
	if b < m { m = b }
	if c < m { m = c }
	return m
}

func max32(a, b, c float32) float32 {
	m := a
	if b > m { m = b }
	if c > m { m = c }
	return m
}

func sortFloat32(s []float32) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}