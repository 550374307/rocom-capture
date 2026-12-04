package server

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
)

// 世界点位库（二开新增）。
//
// 数据来源：aismile.dev 的 /api/roco/map-tracker/world-points（13710 个点位），
// 按 wiki 的 8 大类重新归类，供地图页图层面板使用：
//   传送和功能 335 / 首领战 63 / 特殊玩法 253 / 奖励资源 2742 /
//   商店 46 / 精灵生态 6156 / 采集物 4004 / 对战NPC 111
//
// 坐标是地图图层坐标（lng/lat 原始值），前端按底图 u/v 归一化使用：
//   u = (x - minX) / (maxX - minX)   ——  由 scene3d 的 ox/oy/side 换算

// WorldPoint 是一个点位。
type WorldPoint struct {
	T    int32   `json:"t"`           // markType
	N    string  `json:"n"`           // 名称
	X    float64 `json:"x"`           // 图层坐标 lng
	Y    float64 `json:"y"`           // 图层坐标 lat
	L    string  `json:"l,omitempty"` // 层级 G/U/...
	Icon string  `json:"icon,omitempty"`
}

// WorldGroup 是一组点位。
type WorldGroup struct {
	Name   string       `json:"name"`
	Points []WorldPoint `json:"points"`
}

// WorldPointLib 是整个点位库。
type WorldPointLib struct {
	Version int          `json:"version"`
	Groups  []WorldGroup `json:"groups"`
}

var (
	worldLibOnce sync.Once
	worldLib     *WorldPointLib
)

func (s *Server) loadWorldLib() *WorldPointLib {
	s.libMu.Lock()
	defer s.libMu.Unlock()
	if worldLib == nil {
		lib := &WorldPointLib{}
		paths := []string{
			"internal/gamedata/data/world_groups.json",
			"data/world_groups.json",
			filepath.Join(filepath.Dir(os.Args[0]), "world_groups.json"),
			// 二进制常被拷到别处（部署、测试）：按 exe 位置向上找项目内的数据目录。
			filepath.Join(filepath.Dir(os.Args[0]), "..", "gamedata", "data", "world_groups.json"),
			filepath.Join(filepath.Dir(os.Args[0]), "data", "world_groups.json"),
		}
		for _, p := range paths {
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if err := json.Unmarshal(b, lib); err == nil && len(lib.Groups) > 0 {
				worldLib = lib
				log.Printf("点位库已加载: %s (%d 个分组)", p, len(lib.Groups))
				break
			}
		}
		// 只有全部路径都失败才留 nil（下次调用重试，**不缓存空结果**）。
		// 注意日志必须放进 if：早前它挂在遍历之后无条件执行，
		// 成功加载打完「已加载」紧接着又打「加载失败」，日志自相矛盾、误导排查。
		if worldLib == nil {
			log.Printf("点位库加载失败：尝试过 %v，均未找到 world_groups.json", paths)
		}
	}
	return worldLib
}

// handleWorldPoints 返回点位库。
//
//	GET /api/world/points             → 全部（约 1.4MB，前端首次加载后缓存）
//	GET /api/world/points?group=采集物 → 只返回该组
//	GET /api/world/groups             → 只要分组名与数量（轻量，面板先渲染用）
func (s *Server) handleWorldPoints(w http.ResponseWriter, r *http.Request) {
	lib := s.loadWorldLib()
	if lib == nil || len(lib.Groups) == 0 {
		writeJSONError(w, http.StatusServiceUnavailable, "点位库未安装")
		return
	}

	// 只要分组概览
	if r.URL.Query().Get("meta") != "" || r.URL.Path == "/api/world/groups" {
		out := make([]map[string]any, 0, len(lib.Groups))
		for _, g := range lib.Groups {
			out = append(out, map[string]any{
				"name":   g.Name,
				"points": len(g.Points),
			})
		}
		writeJSON(w, out)
		return
	}

	// 单组
	if want := r.URL.Query().Get("group"); want != "" {
		for _, g := range lib.Groups {
			if g.Name == want {
				writeJSON(w, g)
				return
			}
		}
		http.Error(w, "无该分组", http.StatusNotFound)
		return
	}

	writeJSON(w, lib)
}
