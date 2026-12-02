package server

import (
	"net/http"
	"sort"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// 背包 API(二开新增)。数据来自 0x1344 全量快照,见 pipeline/bag.go。
//
// 两类物品额外补展示信息(用户需求):
//   - 精灵蛋(type 8):按 item_id 关联 eggs 表,带出已孵化/孵化中状态、亲本、异色/炫彩等,
//     点进去能跳到「精灵蛋」页看完整记录;
//   - 精灵果实(type 11):按 item_id 查 OWL_PET_FRUIT_CONF,列出这枚果实能吸引的精灵名。

// bagGroup 是一个物品大类及其物品。
type bagGroup struct {
	Type     int          `json:"type"`
	TypeName string       `json:"typeName"`
	Count    int          `json:"count"`
	Total    int64        `json:"total"`
	Items    []bagItemOut `json:"items"`
}

type bagItemOut struct {
	GID         int64  `json:"gid"`
	ItemID      int64  `json:"itemId"`
	Name        string `json:"name"`
	Num         int64  `json:"num"`
	Level       int64  `json:"level,omitempty"`
	Stage       int64  `json:"stage,omitempty"`
	Icon        string `json:"icon,omitempty"`
	ExpireTime  int64  `json:"expireTime,omitempty"`
	CanInBattle bool   `json:"canInBattle,omitempty"`
	Extra       string `json:"extra,omitempty"`
	// 精灵果实:能吸引的精灵名(来自 OWL_PET_FRUIT_CONF)。
	FruitPets []string `json:"fruitPets,omitempty"`
	// 精灵蛋:关联「精灵蛋」页的记录(item_id 相同)。
	Egg *store.EggBrief `json:"egg,omitempty"`
}


// handleBag 返回本账号背包,按大类分组。
func (s *Server) handleBag(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.For(s.acct(r)).BagItems()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// 蛋关联表:item_id → 该 item 的蛋记录汇总(只查一次)
	eggByItem := map[int64]*store.EggBrief{}
	if rows, err := s.store.For(s.acct(r)).EggsByItemID(); err == nil {
		for _, e := range rows {
			eggByItem[e.ItemID] = e
		}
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
		out := bagItemOut{
			GID: it.GID, ItemID: it.ItemID, Name: it.Name, Num: it.Num,
			Level: it.Level, Stage: it.Stage, Icon: it.Icon,
			ExpireTime: it.ExpireTime, CanInBattle: it.CanInBattle, Extra: it.Extra,
		}
		// 精灵果实:补能吸引的精灵
		if fruit, ok := s.db.PetFruitInfo(uint32(it.ItemID)); ok && len(fruit.Pets) > 0 {
			out.FruitPets = dedup(fruit.Pets)
		}
		// 精灵蛋:补关联记录
		if it.Type == 8 {
			if e, ok := eggByItem[it.ItemID]; ok {
				out.Egg = e
			}
		}
		g.Items = append(g.Items, out)
		g.Count++
		g.Total += it.Num
	}
	res := make([]bagGroup, 0, len(agg))
	for _, t := range order {
		res = append(res, *agg[t])
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Type < res[j].Type })
	writeJSON(w, res)
}

// dedup 按首次出现顺序去重(果实吸引列表来自配置,同一精灵可能被多个刷新项重复列出)。
func dedup(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}
