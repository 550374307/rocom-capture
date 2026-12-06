package server

// api_script_mana.go 输出「角色实时解锁的魔力之源」及其坐标(二开新增)。
//
// YG 需求(2026-12-05): 服务端能否根据角色识别实时地图解锁的魔力之源？
// 能，三份数据关联:
//
//   1. 角色解锁列表: 开地图时服务器下发 0x01df WORLD_MAP_ENTRY_INCR_NTY,
//      由 scene.CollectTeleports 解析后存入 lastTeleports[account]（只含已解锁点）。
//      TeleportEntry.CfgID 即 WORLD_MAP_CONF.id。
//
//   2. 配置规则: WORLD_MAP_CONF 每点带
//        npcicon_lock   = Interestplace_Campinghui_png （灰=未解锁）
//        npcicon_unlock = Interestplace_Campinglan_png （蓝=已解锁）
//        teleport_id > 0 才有「传送」按钮。
//
//   3. 名称与 uv: s.db.POIs(res) 的 mana 点位；按世界坐标与 teleports 配对
//      （实测 43/43 命中，0.0m 误差）。
//
// 只读、无副作用。

import (
	"math"
	"net/http"
	"sort"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
)

type manaUnlockedItem struct {
	Name       string  `json:"name"`
	CfgID      int32   `json:"cfgId"`
	NpcID      int32   `json:"npcId,omitempty"`
	U          float64 `json:"u"`
	V          float64 `json:"v"`
	X          int32   `json:"x"`
	Y          int32   `json:"y"`
	Z          int32   `json:"z,omitempty"`
	Unlocked   bool    `json:"unlocked"`
	MatchM     float64 `json:"matchMeters,omitempty"`
	TeleportID int32   `json:"teleportId,omitempty"`
	IsMana     bool    `json:"isManaPoint"`
	HasButton  bool    `json:"hasTeleportButton"`
}

// handleScriptManaUnlocked 返回角色已解锁的魔力之源列表。
//
//	GET /api/script/mana_unlocked?account=UID:xxx&res=10003
func (s *Server) handleScriptManaUnlocked(w http.ResponseWriter, r *http.Request) {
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

	s.posMu.Lock()
	tps := append([]scene.TeleportEntry(nil), s.lastTeleports[acc]...)
	s.posMu.Unlock()

	// 内存为空(服务刚重启)时从库恢复,与 /api/script/teleports 保持一致
	if len(tps) == 0 {
		if rows, err := s.store.LoadTeleports(acc); err == nil && len(rows) > 0 {
			tps = make([]scene.TeleportEntry, 0, len(rows))
			for _, rr := range rows {
				tps = append(tps, scene.TeleportEntry{
					CfgID: rr.CfgID, NpcID: rr.NpcID, X: rr.X, Y: rr.Y, Z: rr.Z})
			}
			s.posMu.Lock()
			if s.lastTeleports == nil {
				s.lastTeleports = map[string][]scene.TeleportEntry{}
			}
			s.lastTeleports[acc] = tps
			s.posMu.Unlock()
		}
	}

	out := make([]manaUnlockedItem, 0, 64)
	hit := 0
	tele := 0
	for _, p := range s.db.POIs(res) {
		if p.K != "mana" {
			continue
		}
		it := manaUnlockedItem{Name: p.N, X: p.X, Y: p.Y, Z: p.Z}
		if u, v, ok := s.db.Project(res, p.X, p.Y); ok {
			it.U, it.V = u, v
		}
		best := -1
		bestD := 0.0
		for i, t := range tps {
			d := math.Hypot(float64(t.X-p.X), float64(t.Y-p.Y)) / 100.0
			if best < 0 || d < bestD {
				best, bestD = i, d
			}
		}
		if best >= 0 && bestD < 50 {
			t := tps[best]
			it.CfgID = t.CfgID
			it.NpcID = t.NpcID
			it.Unlocked = true
			it.MatchM = math.Round(bestD*10) / 10
			if rule, ok := gamedata.TeleportRuleFor(t.CfgID); ok {
				it.TeleportID = rule.TP
				it.IsMana = rule.Icon == "Interestplace_Campinglan_png"
				it.HasButton = rule.TP > 0 || rule.STP > 0 || rule.Rule > 0
			}
			hit++
			if it.HasButton {
				tele++
			}
		}
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })

	writeJSON(w, map[string]any{
		"account":          acc,
		"res":              res,
		"unlockedTotal":    len(tps),
		"manaTotal":        len(out),
		"manaUnlocked":     hit,
		"manaTeleportable": tele,
		"mana":             out,
	})
}
