package gamedata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// 参考数据(2026-12-09 接入)。
//
// ## 定位: 交叉校验基准, 不是主数据源
//
// 主数据源永远是**抓包反推** —— 它跟随版本, 而配置表会过期。
// 这个模块只做两件事:
//
//   1. 提供反推结果的**交叉校验**(如 review_gold)
//   2. 提供抓包**拿不到**的静态数据(如栖息地、术语定义)
//
// ## 数据来源
//
// `rockworld-dataset-v1.0` (BWIKI s5-2026-11-19 + 客户端配置快照 2026-07-16)
// 由 `navdata/ref_data.json` 承载。
//
// ## 版本限制
//
// BWIKI 侧到 2026-11-19(S5), 客户端侧只到 2026-07-16(S3 中后期)。
// 所以 S4/S5 的精灵数值只能靠 wiki 侧, 客户端配置没有。

// RefData 参考数据。
type RefData struct {
	Generated string `json:"generated"`
	Source    string `json:"source"`
	// ReviewGoldRule 是 starlight -> review_gold 的换算规则。
	// 2026-12-09 验证: 9 档全部吻合 review_gold = starlight x 50。
	ReviewGoldRule ReviewGoldRule `json:"review_gold_rule"`
	// Terms 战斗术语定义(54 条), 可用于回答「某个机制是什么」。
	Terms []TermDef `json:"terms"`
	// Habitats 精灵栖息地(468 只), 抓包里拿不到。
	Habitats map[string]Habitat `json:"habitats"`
	// Items 物品(1550 条), 含技能石配方/果实/蛋。
	Items []ItemDef `json:"items"`
}

// ReviewGoldRule 回顾价值换算规则。
type ReviewGoldRule struct {
	Formula  string       `json:"formula"`
	Verified bool         `json:"verified"`
	Pairs    []GoldSample `json:"pairs"`
}

// GoldSample 一对实测样本。
type GoldSample struct {
	Starlight  int `json:"starlight"`
	ReviewGold int `json:"review_gold"`
}

// TermDef 战斗术语。
type TermDef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Desc string `json:"desc"`
}

// Habitat 精灵栖息地。
type Habitat struct {
	Habitat string `json:"habitat"`
	Areas   string `json:"areas"`
}

// ItemDef 物品。
type ItemDef struct {
	Name      string `json:"name"`
	Category  string `json:"category"`
	Desc      string `json:"desc"`
	SkillDesc string `json:"skill_desc"`
}

var (
	refOnce sync.Once
	refData *RefData
	refErr  error
)

// refDataPath 返回参考数据路径。
func refDataPath() string {
	if p := os.Getenv("ROCOM_REFDATA"); p != "" {
		return p
	}
	dir := os.Getenv("ROCOM_NAVGEOM_DIR")
	if dir == "" {
		dir = "/opt/rocom/navgeom"
	}
	return filepath.Join(dir, "ref_data.json")
}

// LoadRefData 加载参考数据。
func LoadRefData() (*RefData, error) {
	refOnce.Do(func() {
		path := refDataPath()
		data, err := os.ReadFile(path)
		if err != nil {
			refErr = fmt.Errorf("读参考数据 %s: %w", path, err)
			return
		}
		var r RefData
		if err := json.Unmarshal(data, &r); err != nil {
			refErr = fmt.Errorf("解析参考数据: %w", err)
			return
		}
		refData = &r
	})
	return refData, refErr
}

// ExpectedReviewGold 按星光值算期望的回顾基准值。
//
// 规则: review_gold = starlight x 50(2026-12-09 验证 9 档全吻合)。
//
// **用途**: 与抓包反推出的 base_coin 对比。不一致时说明:
//   - 版本调整了(以抓包为准)
//   - 或反推公式有 bug
func ExpectedReviewGold(starlight int) int {
	return starlight * 50
}

// CheckReviewGold 校验一个反推值是否符合换算规则。
//
// 返回 (是否一致, 期望值)。
func CheckReviewGold(starlight int, observed int) (bool, int) {
	expect := ExpectedReviewGold(starlight)
	return observed == expect, expect
}

// LookupTerm 按名称查战斗术语。
func (r *RefData) LookupTerm(name string) (TermDef, bool) {
	if r == nil {
		return TermDef{}, false
	}
	for _, t := range r.Terms {
		if t.Name == name {
			return t, true
		}
	}
	return TermDef{}, false
}

// HabitatOf 查精灵栖息地。
func (r *RefData) HabitatOf(petName string) (Habitat, bool) {
	if r == nil {
		return Habitat{}, false
	}
	h, ok := r.Habitats[petName]
	return h, ok
}

// ItemsByCategory 按分类取物品。
func (r *RefData) ItemsByCategory(category string) []ItemDef {
	if r == nil {
		return nil
	}
	var out []ItemDef
	for _, it := range r.Items {
		if it.Category == category {
			out = append(out, it)
		}
	}
	return out
}