package gamedata

import (
	_ "embed"
	"encoding/json"
	"log"
	"strconv"
)

// 地名详情聚合所需的两张映射表(由 rocom-parse 解包数据导出的精简版,见 docs/map.md)。
// camp_names: 营地 id → 地名(CAMP_CONF.camp_name)。
// explore_types: 探索统计 npc_id → 类型名(WORLD_EXPLORING_STATISTIC_CONF.display_name)。

//go:embed data/skill_full.json
var skillFullRaw []byte

//go:embed data/pet_fruits.json
var petFruitsRaw []byte

//go:embed data/gather_npcs.json
var gatherNpcsRaw []byte

//go:embed data/bag_items.json
var bagItemsRaw []byte

//go:embed data/bag_types.json
var bagTypesRaw []byte

//go:embed data/buff_full.json
var buffFullRaw []byte

//go:embed data/buff_types.json
var buffTypesRaw []byte

//go:embed data/pet_blood.json
var petBloodRaw []byte

//go:embed data/pet_nature.json
var petNatureRaw []byte

//go:embed data/type_chart.json
var typeChartRaw []byte

//go:embed data/camp_names.json
var campNamesRaw []byte

//go:embed data/explore_types.json
var exploreTypesRaw []byte

// CampName 返回营地 id 对应的地名。
func (db *DB) CampName(camp uint32) string {
	return db.campNames[camp]
}

// ExploreTypeName 返回探索统计 npc_id 对应的类型名。
func (db *DB) ExploreTypeName(npcID uint32) string {
	return db.exploreTypes[npcID]
}

// BagItemInfo 是背包物品的展示信息(BAG_ITEM_CONF 精简)。
type BagItemInfo struct {
	Name string
	Icon string
}

// BagItem 返回物品的展示信息(名称/图标图标文件名)。
func (db *DB) BagItem(itemID uint32) (BagItemInfo, bool) {
	v, ok := db.bagItems[itemID]
	return v, ok
}

// BagTypeName 返回物品大类中文名。
func (db *DB) BagTypeName(t int32) string { return db.bagTypes[t] }

// loadBagItems 从 embed 的 bag_items.json 读物品 id → 名称/图标。
func loadBagItems() map[uint32]BagItemInfo {
	var raw map[string]struct {
		Name string `json:"n"`
		Icon string `json:"f"`
	}
	if err := json.Unmarshal(bagItemsRaw, &raw); err != nil {
		// 静默吞掉会让整张表变空，下游（如探索进度过滤）会把数据全丢掉，且日志无提示。
		log.Printf("配置表解析失败 bagItemsRaw: %v", err)
	}
	out := make(map[uint32]BagItemInfo, len(raw))
	for k, v := range raw {
		if id, err := strconv.ParseUint(k, 10, 32); err == nil {
			out[uint32(id)] = BagItemInfo{Name: v.Name, Icon: v.Icon}
		}
	}
	return out
}

// loadBagTypes 从 embed 的 bag_types.json 读大类枚举 → 中文名。
func loadBagTypes() map[int32]string {
	var raw map[string]string
	if err := json.Unmarshal(bagTypesRaw, &raw); err != nil {
		// 静默吞掉会让整张表变空，下游（如探索进度过滤）会把数据全丢掉，且日志无提示。
		log.Printf("配置表解析失败 bagTypesRaw: %v", err)
	}
	out := make(map[int32]string, len(raw))
	for k, v := range raw {
		if id, err := strconv.ParseInt(k, 10, 32); err == nil {
			out[int32(id)] = v
		}
	}
	return out
}

// GatherNpc 是野外可采集物(矿物/果树/魔法石等)的展示信息。
type GatherNpc struct {
	Name     string // NPC 名(如「普通灵石」)
	ItemName string // 产出物品名
	Quality  int32  // 品质 0/2/3/4/5
	Kind     string // gather=采集物 / teleport=传送与功能点(魔力之源/传送石屋/副本口)
}

// GatherNpcInfo 返回可采集物信息;ok=false 表示不是采集物。
func (db *DB) GatherNpcInfo(npcCfgID int32) (GatherNpc, bool) {
	v, ok := db.gatherNpcs[npcCfgID]
	return v, ok
}

// loadGatherNpcs 从 embed 的 gather_npcs.json 读可采集 NPC 表。
func loadGatherNpcs() map[int32]GatherNpc {
	var raw map[string]struct {
		Name    string `json:"n"`
		Item    string `json:"i"`
		Quality int32  `json:"q"`
		Kind    string `json:"k"`
	}
	if err := json.Unmarshal(gatherNpcsRaw, &raw); err != nil {
		// 静默吞掉会让整张表变空，下游（如探索进度过滤）会把数据全丢掉，且日志无提示。
		log.Printf("配置表解析失败 gatherNpcsRaw: %v", err)
	}
	out := make(map[int32]GatherNpc, len(raw))
	for k, v := range raw {
		if id, err := strconv.ParseInt(k, 10, 32); err == nil {
			out[int32(id)] = GatherNpc{Name: v.Name, ItemName: v.Item, Quality: v.Quality, Kind: v.Kind}
		}
	}
	return out
}

// PetFruit 是精灵果实的展示信息:能吸引哪些精灵(OWL_PET_FRUIT_CONF)。
type PetFruit struct {
	Pets []string // 能吸引的精灵名
	Icon string   // 图标文件名
}

// PetFruitInfo 返回果实对应的精灵列表;ok=false 表示不是果实或未配置。
func (db *DB) PetFruitInfo(itemID uint32) (PetFruit, bool) {
	v, ok := db.petFruits[itemID]
	return v, ok
}

// loadPetFruits 从 embed 的 pet_fruits.json 读果实 → 吸引的精灵。
func loadPetFruits() map[uint32]PetFruit {
	var raw map[string]struct {
		Pets []string `json:"pets"`
		Icon string   `json:"f"`
	}
	if err := json.Unmarshal(petFruitsRaw, &raw); err != nil {
		// 静默吞掉会让整张表变空，下游（如探索进度过滤）会把数据全丢掉，且日志无提示。
		log.Printf("配置表解析失败 petFruitsRaw: %v", err)
	}
	out := make(map[uint32]PetFruit, len(raw))
	for k, v := range raw {
		if id, err := strconv.ParseUint(k, 10, 32); err == nil {
			out[uint32(id)] = PetFruit{Pets: v.Pets, Icon: v.Icon}
		}
	}
	return out
}
