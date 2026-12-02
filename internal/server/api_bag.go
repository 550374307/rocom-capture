package server

import (
	"net/http"
	"sort"
)

// 背包 API(二开新增)。数据来自 0x1344 全量快照,见 pipeline/bag.go。

// bagGroup 是一个物品大类及其物品。
type bagGroup struct {
	Type     int    `json:"type"`
	TypeName string `json:"typeName"`
	Count    int    `json:"count"` // 该类物品件数
	Total    int64  `json:"total"` // 该类数量合计
	Items    []bagItemOut `json:"items"`
}

type bagItemOut struct {
	GID        int64  `json:"gid"`
	ItemID     int64  `json:"itemId"`
	Name       string `json:"name"`
	Num        int64  `json:"num"`
	Level      int64  `json:"level,omitempty"`
	Stage      int64  `json:"stage,omitempty"`
	Icon       string `json:"icon,omitempty"`
	ExpireTime int64  `json:"expireTime,omitempty"`
	CanInBattle bool  `json:"canInBattle,omitempty"`
	Extra      string `json:"extra,omitempty"`
}

// handleBag 返回本账号背包,按大类分组。
func (s *Server) handleBag(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.For(s.acct(r)).BagItems()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	agg := map[int]*bagGroup{}
	var order []int
	for _, it := range items {
		g := agg[it.Type]
		if g == nil {
			g = &bagGroup{Type: it.Type, TypeName: it.TypeName}
			agg[it.Type] = g
			order = append(order, it.Type)
		}
		if g.TypeName == "" {
			g.TypeName = it.TypeName
		}
		g.Items = append(g.Items, bagItemOut{
			GID: it.GID, ItemID: it.ItemID, Name: it.Name, Num: it.Num,
			Level: it.Level, Stage: it.Stage, Icon: it.Icon,
			ExpireTime: it.ExpireTime, CanInBattle: it.CanInBattle, Extra: it.Extra,
		})
		g.Count++
		g.Total += it.Num
	}
	out := make([]bagGroup, 0, len(agg))
	for _, t := range order {
		out = append(out, *agg[t])
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Type < out[j].Type })
	writeJSON(w, out)
}
