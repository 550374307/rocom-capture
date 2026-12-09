package server

// 性格对照表(二开新增)。
//
// 性格对六维的影响是**固定**的, 与个体无关: 每种性格 +10% 一维、-10% 另一维。
// 玩家记不住, 所以整表提供出去, 前端在「捕获事件」/「联机」等处直接显示。
//
// 映射依据(实测反推 800 只宠物, 正负两侧各命中 5 次, 无歧义):
//   NATURE_CONF.positive_effect / negative_effect 的取值 79-84 对应六维:
//   79=生命 80=物攻 81=魔攻 82=物防 83=魔防 84=速度
//   (与 gamedata/NatureInfo.Pos/Neg 同源; 这里的编码常量单独列出便于校对)

import "net/http"

// natureEffectDim 把 NATURE_CONF 的效果编码转成六维键名。
var dimCN = map[string]string{
	"hp": "生命", "attack": "物攻", "spAttack": "魔攻",
	"defense": "物防", "spDefense": "魔防", "speed": "速度",
}

var natureEffectDim = map[int32]string{
	79: "hp", 80: "attack", 81: "spAttack",
	82: "defense", 83: "spDefense", 84: "speed",
}

// NatureRow 是一条性格说明。
type NatureRow struct {
	ID      uint32 `json:"id"`
	Name    string `json:"name"`
	Pos     string `json:"pos,omitempty"`     // +10% 的维度键(hp/attack/…)
	Neg     string `json:"neg,omitempty"`     // -10% 的维度键
	PosName string `json:"posName,omitempty"` // 中文维度名
	// PosP/NegP 初始比例(百分数, 10 = 10%); PosGrow 每星追加(百分数, 2 = +2%/星)。
	PosP    int32  `json:"posP,omitempty"`
	NegP    int32  `json:"negP,omitempty"`
	PosGrow int32  `json:"posGrow,omitempty"`
	NegName string `json:"negName,omitempty"`
}

// handleNatures 返回全部性格及其固定增减。
//
//	GET /api/natures
func (s *Server) handleNatures(w http.ResponseWriter, r *http.Request) {
	out := make([]NatureRow, 0, 32)
	// 只取 1-30: NATURE_CONF 有 31 行, 但第 31 行又叫「平和」(pos/neg 与 28 号互换),
	// 是配置冗余。游戏内实际只有 30 种, 故按玩家可见范围截断。
	seen := make(map[string]bool, 32)
	for id := uint32(1); id <= 30; id++ {
		ni, ok := s.db.NatureInfoOf(id)
		if !ok || ni.Name == "" || seen[ni.Name] {
			continue
		}
		seen[ni.Name] = true
		out = append(out, NatureRow{
			ID: id, Name: ni.Name,
			Pos: natureEffectDim[ni.Pos], Neg: natureEffectDim[ni.Neg],
			PosName: dimCN[natureEffectDim[ni.Pos]], NegName: dimCN[natureEffectDim[ni.Neg]],
			PosP:    ni.PosProp / 100, NegP: ni.NegProp / 100, PosGrow: ni.PosGrow / 100,
		})
	}
	writeJSON(w, map[string]any{"natures": out, "count": len(out)})
}
