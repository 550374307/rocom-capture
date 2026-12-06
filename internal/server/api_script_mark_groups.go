package server

// 地图自定义标记及其按种类分组(二开新增)。
//
// 玩家在地图上标的点由 0x0277 带回(见 scene/mapmark.go), 已存 map_mark 表。
// 这里按 mark_type(图标类型)分组, 供前端生成按种类显示的开关。

import (
	"net/http"
	"sort"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// mapMarkGroup 是某一类标记的汇总。
type mapMarkGroup struct {
	Type  int32  `json:"type"`
	Label string `json:"label"`
	Total int    `json:"total"`
	Track int    `json:"track"` // 其中正在追踪的
}

// markView 是标记 + 底图归一化坐标(前端直接摆点)。
type markView struct {
	store.MapMarkRow
	U float64 `json:"u"`
	V float64 `json:"v"`
}

// handleScriptMarkGroups 返回按类型分组的标记统计 + 全部标记。
//
//	GET /api/script/mark_groups?account=UID:xxx&scene=10003
func (s *Server) handleScriptMarkGroups(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	scene := int32(0)
	if v := r.URL.Query().Get("scene"); v != "" {
		if n, e := strconv.Atoi(v); e == nil {
			scene = int32(n)
		}
	}
	list, err := s.store.ListMapMarks(acc, scene)
	if err != nil {
		writeJSON(w, map[string]any{"error": err.Error()})
		return
	}

	// 按 type 分组
	cnt := map[int32]*mapMarkGroup{}
	for _, m := range list {
		g := cnt[m.Type]
		if g == nil {
			g = &mapMarkGroup{Type: m.Type, Label: markTypeLabel(m.Type)}
			cnt[m.Type] = g
		}
		g.Total++
		if m.IsTrack {
			g.Track++
		}
	}
	groups := make([]mapMarkGroup, 0, len(cnt))
	for _, g := range cnt {
		groups = append(groups, *g)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Total != groups[j].Total {
			return groups[i].Total > groups[j].Total
		}
		return groups[i].Type < groups[j].Type
	})

	// 补投影
	views := make([]markView, 0, len(list))
	for _, m := range list {
		mv := markView{MapMarkRow: m}
		if u, v, ok := s.db.Project(uint32(m.SceneResID), m.X, m.Y); ok {
			mv.U, mv.V = u, v
		}
		views = append(views, mv)
	}

	writeJSON(w, map[string]any{
		"account": acc,
		"total":   len(list),
		"groups":  groups,
		"marks":   views,
	})
}

// markTypeLabel 给标记类型一个人能读的名字。
func markTypeLabel(t int32) string {
	if t == 0 {
		return "默认标记"
	}
	return "标记 " + strconv.Itoa(int(t))
}
