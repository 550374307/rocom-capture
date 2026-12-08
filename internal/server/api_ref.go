package server

import (
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// 参考数据 API(2026-12-09 接入)。
//
// 提供抓包拿不到的静态数据:
//   GET /api/ref/term?name=中毒        查战斗术语
//   GET /api/ref/term                   列全部 54 条术语
//   GET /api/ref/habitat?pet=壳栗丝鼠   查精灵栖息地
//   GET /api/ref/items?category=精灵果实 按分类列物品
//   GET /api/ref/reviewgold?starlight=80 算期望回顾值
//
// **定位**: 这些是参考数据, 不是主数据源。
// 涉及会随版本变化的数值时, 以抓包反推为准。

func (s *Server) handleRefTerm(w http.ResponseWriter, r *http.Request) {
	ref, err := gamedata.LoadRefData()
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		writeJSON(w, map[string]any{
			"count": len(ref.Terms),
			"terms": ref.Terms,
		})
		return
	}
	term, ok := ref.LookupTerm(name)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "未找到术语: "+name)
		return
	}
	writeJSON(w, term)
}

func (s *Server) handleRefHabitat(w http.ResponseWriter, r *http.Request) {
	ref, err := gamedata.LoadRefData()
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	pet := r.URL.Query().Get("pet")
	if pet == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 pet 参数")
		return
	}
	h, ok := ref.HabitatOf(pet)
	if !ok {
		writeJSONError(w, http.StatusNotFound, "未找到精灵: "+pet)
		return
	}
	writeJSON(w, map[string]any{"pet": pet, "habitat": h.Habitat, "areas": h.Areas})
}

func (s *Server) handleRefItems(w http.ResponseWriter, r *http.Request) {
	ref, err := gamedata.LoadRefData()
	if err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	cat := r.URL.Query().Get("category")
	if cat == "" {
		// 没指定分类时返回分类统计
		counts := map[string]int{}
		for _, it := range ref.Items {
			counts[it.Category]++
		}
		writeJSON(w, map[string]any{"total": len(ref.Items), "categories": counts})
		return
	}
	items := ref.ItemsByCategory(cat)
	writeJSON(w, map[string]any{"category": cat, "count": len(items), "items": items})
}

// handleRefReviewGold 按星光值算期望的回顾基准值。
//
// 规则 review_gold = starlight x 50(2026-12-09 验证 9 档全吻合)。
// 用于校验抓包反推出的 base_coin。
func (s *Server) handleRefReviewGold(w http.ResponseWriter, r *http.Request) {
	qs := r.URL.Query().Get("starlight")
	if qs == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 starlight 参数")
		return
	}
	sl, err := strconv.Atoi(qs)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "starlight 必须是整数")
		return
	}
	writeJSON(w, map[string]any{
		"starlight":    sl,
		"review_gold":  gamedata.ExpectedReviewGold(sl),
		"formula":      "review_gold = starlight * 50",
	})
}