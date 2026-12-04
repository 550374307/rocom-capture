package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// 三维地形数据(二开新增)。
//
// 数据源：AREA_CONF 的区域多边形（每个顶点带完整 xyz）。
// 这不是真正的「地形网格」（游戏里那套 Heightmap_*.luac 是场景物件清单，
// 只有 22 个文件、每个几条，撑不起网格），而是**可行走区域的三维轮廓**：
// 能看出地形起伏、分层（洞穴层）、以及哪些地方不能走。
//
// 用途：Web 端做立体示意地图 + 自动跑图的可行走判定。
// 坐标已归一化到 0~1（u/v），z 保留世界单位，前端按 zmin/zmax 映射高度。

// TerrainScene 是一个场景的三维地形。
type TerrainScene struct {
	Name    string        `json:"name"`
	OX      int32         `json:"ox"`
	OY      int32         `json:"oy"`
	Side    int32         `json:"side"`
	ZMin    int32         `json:"zmin"`
	ZMax    int32         `json:"zmax"`
	Wm      float64       `json:"widthM"` // 地图宽度(米)
	ZSpanM  float64       `json:"zspanM"` // 高度跨度(米)
	Polys   []TerrainPoly `json:"polys"`
	Marks   []TerrainMark `json:"marks,omitempty"`
	Props   []TerrainProp `json:"props,omitempty"`
	MarkPts []TerrainMark `json:"markPts,omitempty"` // 玩家在地图上标的点
}

// TerrainMark 是一个 POI 地标（传送点/采集点等）。
type TerrainMark struct {
	K string  `json:"k,omitempty"`
	N string  `json:"n,omitempty"`
	U float64 `json:"u"`
	V float64 `json:"v"`
	Z int32   `json:"z"`
}

// TerrainProp 是一个场景物块（Heightmap 提取）。
type TerrainProp struct {
	N string  `json:"n,omitempty"`
	U float64 `json:"u"`
	V float64 `json:"v"`
	Z float64 `json:"z"`
	R float64 `json:"r,omitempty"`
}

// TerrainPoly 是一个区域多边形（t=1 可走，t=2 标记区域）。
type TerrainPoly struct {
	T int32        `json:"t"`
	P [][3]float64 `json:"p"` // [u, v, z]
}

var (
	terrainOnce sync.Once
	terrainData map[string]*TerrainScene
)

// loadTerrain 惰性加载 terrain3d.json（1MB，只读一次，常驻内存）。
func (s *Server) loadTerrain() map[string]*TerrainScene {
	s.libMu.Lock()
	defer s.libMu.Unlock()
	if terrainData == nil {
		loaded := map[string]*TerrainScene{}
		// 数据文件与 gamedata 同目录，随二进制 embed 不方便（1MB），
		// 这里从工作目录旁的 data 目录读；找不到就返回空（前端降级为二维）。
		paths := []string{
			"internal/gamedata/data/scene3d.json",
			"data/scene3d.json",
			// exe 同目录：部署时数据文件与二进制放一起是最省事的布局。
			filepath.Join(filepath.Dir(os.Args[0]), "scene3d.json"),
			// 二进制常被拷到别处（部署、测试）：按 exe 位置向上找项目内的数据目录。
			filepath.Join(filepath.Dir(os.Args[0]), "..", "gamedata", "data", "scene3d.json"),
			filepath.Join(filepath.Dir(os.Args[0]), "data", "scene3d.json"),
		}
		for _, p := range paths {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if err := json.Unmarshal(b, &loaded); err == nil && len(loaded) > 0 {
				terrainData = loaded
				log.Printf("地形数据已加载: %s (%d 个场景)", p, len(loaded))
				break
			}
		}
		// 只有全部路径都失败才留 nil（下次调用重试）。
		// 注意不能无条件 terrainData=nil：成功时上面已经赋过值，
		// 那样写会把刚读到的数据当场清掉，表现为「文件明明在，接口一直报未安装」。
		if terrainData == nil {
			log.Printf("地形数据加载失败：尝试过 %v，均未找到 scene3d.json", paths)
		}
	}
	return terrainData
}

// handleTerrain 返回某场景的三维地形；不带 scene 时返回场景清单。
//
//	GET /api/terrain                  → [{sceneResId, name, polys, zmin, zmax}]
//	GET /api/terrain?scene=10003      → 该场景完整多边形
func (s *Server) handleTerrain(w http.ResponseWriter, r *http.Request) {
	all := s.loadTerrain()
	if len(all) == 0 {
		writeJSONError(w, http.StatusServiceUnavailable, "地形数据未安装")
		return
	}

	sceneStr := r.URL.Query().Get("scene")
	if sceneStr == "" {
		// 场景清单（不含多边形，体积极小）
		out := make([]map[string]any, 0, len(all))
		for sid, sc := range all {
			id, _ := strconv.Atoi(sid)
			out = append(out, map[string]any{
				"sceneResId": id,
				"name":       sc.Name,
				"polys":      len(sc.Polys),
				"zmin":       sc.ZMin,
				"zmax":       sc.ZMax,
			})
		}
		writeJSON(w, out)
		return
	}

	sc, ok := all[sceneStr]
	if !ok {
		http.Error(w, "无该场景地形", http.StatusNotFound)
		return
	}
	// 补米制换算（1 世界单位 = 1 厘米，故 /100 得米）
	sc.Wm = float64(sc.Side) / 100.0
	sc.ZSpanM = float64(sc.ZMax-sc.ZMin) / 100.0
	// 玩家自定义标记（抓包 0x0277 落库的），只取本场景的
	sc.MarkPts = nil
	writeJSON(w, sc)
}

// handleScene3D 与 handleTerrain 同源，语义上区分：
// handleTerrain 只给地形多边形，handleScene3D 额外带 POI 地标与物块。
func (s *Server) handleScene3D(w http.ResponseWriter, r *http.Request) {
	s.handleTerrain(w, r)
}
