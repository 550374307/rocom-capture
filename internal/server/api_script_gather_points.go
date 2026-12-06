package server

// api_script_gather_points.go 返回静态采集点及其采集状态(二开新增)。
//
// 三段拼成:
//   1. 点位: gamedata.GatherStaticPoints(res) —— wiki_poi.json 的 wt_gather(3932 个, 坐标固定)
//   2. 状态: store.gather_point_state —— 由 pipeline 的 sweepGathers 按 AOI 实测推断
//           1=未采集(收到过实体) / 2=已采集(走进判定圈无实体) / 0=未确认
//   3. 图标: gamedata.GatherIconPath(name) —— 每种矿物/花用自己的图(gather_<iconId>.webp)
//
// 与 /api/script/gathers 的分工:
//   gather_points  静态全集 + 状态(知道哪里有点、有没有被采)
//   gathers        动态累积(当前 AOI 里实际有哪些实体, 带 actorId)

import (
	"math"
	"net/http"
	"sort"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// gatherGroup 是某一种采集物的汇总(前端按种类生成分层开关)。
type gatherGroup struct {
	Name      string `json:"name"`
	Icon      string `json:"icon,omitempty"`
	Total     int    `json:"total"`
	Unpicked  int    `json:"unpicked"`
	Collected int    `json:"collected"`
}

// gatherPointView 是给脚本/前端看的静态采集点。
type gatherPointView struct {
	X        int32   `json:"x"`
	Y        int32   `json:"y"`
	Z        int32   `json:"z,omitempty"`
	U        float64 `json:"u"`
	V        float64 `json:"v"`
	Name     string  `json:"name"`
	Icon     string  `json:"icon,omitempty"`
	State    int     `json:"state"` // 0 未确认 / 1 未采集 / 2 已采集
	DistM    float64 `json:"distMeters,omitempty"`
	Priority int     `json:"priority,omitempty"` // 未采集的排前面
}

// handleScriptGatherPoints 返回静态采集点全集(含采集状态)。
//
//	GET /api/script/gather_points?account=UID:xxx&res=10003&near=1&limit=50&state=1
func (s *Server) handleScriptGatherPoints(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	resStr := r.URL.Query().Get("res")
	if resStr == "" {
		resStr = "10003"
	}
	res64, err := strconv.ParseUint(resStr, 10, 32)
	if err != nil {
		writeJSON(w, map[string]any{"error": "bad res"})
		return
	}
	res := uint32(res64)

	states := map[[2]int32]int{}
	if acc != "" {
		for _, p := range s.store.GatherPointStates(acc, int32(res)) {
			states[[2]int32{p.X, p.Y}] = p.State
		}
	}

	s.posMu.Lock()
	pos := s.lastPos[acc]
	s.posMu.Unlock()
	px, py := int32(0), int32(0)
	havePos := pos != nil
	if havePos {
		px, py = toI32(pos["x"]), toI32(pos["y"])
	}

	wantState := -1
	if v := r.URL.Query().Get("state"); v != "" {
		if n, e := strconv.Atoi(v); e == nil {
			wantState = n
		}
	}

	groups := map[string]*gatherGroup{}
	total, unpicked, collected, unknown := 0, 0, 0, 0
	out := make([]gatherPointView, 0, 512)
	for _, g := range s.db.GatherStaticPoints(res) {
		st := states[[2]int32{g.X, g.Y}]
		switch st {
		case 1:
			unpicked++
		case 2:
			collected++
		default:
			unknown++
		}
		total++

		// 每个种类的汇总不受 state 过滤影响(开关上要显示全量)
		grp := groups[g.Name]
		if grp == nil {
			grp = &gatherGroup{Name: g.Name, Icon: gamedata.GatherIconPath(g.Name)}
			groups[g.Name] = grp
		}
		grp.Total++
		if st == 1 {
			grp.Unpicked++
		} else if st == 2 {
			grp.Collected++
		}

		if wantState >= 0 && st != wantState {
			continue
		}
		it := gatherPointView{X: g.X, Y: g.Y, Z: g.Z, Name: g.Name, State: st}
		it.Icon = gamedata.GatherIconPath(g.Name)
		if u, v, ok := s.db.Project(res, g.X, g.Y); ok {
			it.U, it.V = u, v
		}
		if havePos {
			d := math.Hypot(float64(px-g.X), float64(py-g.Y)) / 100.0
			it.DistM = math.Round(d*10) / 10
		}
		if st == 1 {
			it.Priority = 0
		} else if st == 0 {
			it.Priority = 1
		} else {
			it.Priority = 2
		}
		out = append(out, it)
	}

	if r.URL.Query().Get("near") == "1" && havePos {
		sort.Slice(out, func(i, j int) bool {
			if out[i].Priority != out[j].Priority {
				return out[i].Priority < out[j].Priority
			}
			return out[i].DistM < out[j].DistM
		})
	}
	if limit := toI32(mustQuery(r, "limit")); limit > 0 && int(limit) < len(out) {
		out = out[:limit]
	}

	grpList := make([]gatherGroup, 0, len(groups))
	for _, g := range groups {
		grpList = append(grpList, *g)
	}
	sort.Slice(grpList, func(i, j int) bool {
		if grpList[i].Total != grpList[j].Total {
			return grpList[i].Total > grpList[j].Total
		}
		return grpList[i].Name < grpList[j].Name
	})

	writeJSON(w, map[string]any{
		"account":   acc,
		"res":       res,
		"total":     total,
		"unpicked":  unpicked,
		"collected": collected,
		"unknown":   unknown,
		"returned":  len(out),
		"groups":    grpList,
		"points":    out,
	})
}
