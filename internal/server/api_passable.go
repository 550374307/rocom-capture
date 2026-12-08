package server

import (
	"net/http"
	"strconv"
)

// 可通行网格 API(2026-12-09 新增)。
//
// 数据来源: internal/pipeline/player_track.go 把 AOI 里所有 server_move/client_move
// 落进 player_track 表, 这里按网格聚合返回。
//
// 为什么有用:
//
//	  · 别人走过 N 次的格子 = 实测可通行(比静态 navgeom 推断可靠)
//	  · 多个 actor 走过同一格 = 交叉验证
//	  · z 范围能看出高低差(能否飞行/有无落差)
//	  · 我们一个号跑图覆盖不了的区域, 靠路人白送
//
//		GET /api/script/passable?account=UID:xxx&grid=200&min=2&limit=500
//
//	  grid  网格大小 cm(默认 200, 与 nav 一致)
//	  min   最少走过次数(默认 1; 传 2 表示至少两人/两次验证过)
//	  limit 返回上限(默认 2000)
//	  near  可选, 只返回该半径内(配合 x/y 用)
type scriptPassable struct {
	OK       bool             `json:"ok"`
	Account  string           `json:"account,omitempty"`
	GridCM   int32            `json:"gridCm"`
	MinVisit int              `json:"minVisit"`
	Total    int              `json:"total"`
	Cells    []passableCellJS `json:"cells"`
	Error    string           `json:"error,omitempty"`
}

type passableCellJS struct {
	GX     int32 `json:"gx"`
	GY     int32 `json:"gy"`
	Visits int   `json:"visits"`
	Actors int   `json:"actors"`
	MinZ   int32 `json:"minZ"`
	MaxZ   int32 `json:"maxZ"`
}

// handleScriptPassable 返回按网格聚合的可通行格子。
func (s *Server) handleScriptPassable(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	if acc == "" {
		writeJSON(w, scriptPassable{OK: false, Error: "no account"})
		return
	}

	grid := int32(200)
	if v := r.URL.Query().Get("grid"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 50 && n <= 5000 {
			grid = int32(n)
		}
	}
	minVisit := 1
	if v := r.URL.Query().Get("min"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 1 {
			minVisit = n
		}
	}
	limit := 2000
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 5000 {
			limit = n
		}
	}

	rows, err := s.store.For(acc).QueryPassableCells(grid, minVisit, limit)
	if err != nil {
		writeJSON(w, scriptPassable{OK: false, Account: acc, Error: err.Error()})
		return
	}

	out := scriptPassable{
		OK: true, Account: acc, GridCM: grid, MinVisit: minVisit,
		Total: len(rows), Cells: make([]passableCellJS, 0, len(rows)),
	}
	for _, c := range rows {
		out.Cells = append(out.Cells, passableCellJS{
			GX: c.GX, GY: c.GY, Visits: c.Visits,
			Actors: c.Actors, MinZ: c.MinZ, MaxZ: c.MaxZ,
		})
	}
	writeJSON(w, out)
}
