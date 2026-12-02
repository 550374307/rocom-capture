package server

import (
	"net/http"
	"strconv"
)

// 系别克制查询(二开新增)。
//
// 战斗模拟脚本最需要的两个数:这一下打多少倍、自己会被什么打疼。
// 数据来自 TYPE_DICTIONARY(22 系 × 114 条克制关系),与抓包得到的伤害倍率一致。

// handleTypeChart 返回整张克制表。
//
//	GET /api/type-chart
func (s *Server) handleTypeChart(w http.ResponseWriter, r *http.Request) {
	all := s.db.TypeChartAll()
	// 转成前端/脚本友好的结构:id 为字符串键
	out := make(map[string]any, len(all))
	for id, t := range all {
		out[strconv.FormatUint(uint64(id), 10)] = map[string]any{
			"name":  t.Name,
			"short": t.Short,
			"rst":   t.Rst,
		}
	}
	writeJSON(w, out)
}

// handleRestraint 查单对系别的克制倍率。
//
//	GET /api/restraint?atk=4&def=3     → {"atk":4,"def":3,"type":1,"multiplier":2}
//
// atk/def 是系别 id(见 /api/type-chart 的键)。
func (s *Server) handleRestraint(w http.ResponseWriter, r *http.Request) {
	atk, _ := strconv.Atoi(r.URL.Query().Get("atk"))
	def, _ := strconv.Atoi(r.URL.Query().Get("def"))
	ta := s.db.RestraintType(uint32(atk), uint32(def))
	writeJSON(w, map[string]any{
		"atk":        atk,
		"def":        def,
		"atkName":    s.db.TypeName(uint32(atk)),
		"defName":    s.db.TypeName(uint32(def)),
		"type":       ta,
		"multiplier": s.db.RestraintMultiplier(uint32(atk), uint32(def)),
	})
}

// handleSkillDetail 返回单个技能的完整战斗参数(脚本算伤害用)。
//
//	GET /api/skill/{id}      id 是 SKILL_CONF 的 id(帧内 skillId/100)
func (s *Server) handleSkillDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.PathValue("id"), 10, 32)
	if err != nil {
		http.Error(w, "bad id", 400)
		return
	}
	si, ok := s.db.SkillInfoOf(uint32(id))
	if !ok {
		http.Error(w, "skill not found", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{
		"id":     id,
		"name":   si.Name,
		"desc":   si.Desc,
		"icon":   si.Icon,
		"type":   si.Type,
		"energy": si.Energy,
	})
}
