package gamedata

import (
	_ "embed"
)

// 地名详情聚合所需的两张映射表(由 rocom-parse 解包数据导出的精简版,见 docs/map.md)。
// camp_names: 营地 id → 地名(CAMP_CONF.camp_name)。
// explore_types: 探索统计 npc_id → 类型名(WORLD_EXPLORING_STATISTIC_CONF.display_name)。



//go:embed data/skill_full.json
var skillFullRaw []byte

//go:embed data/buff_full.json
var buffFullRaw []byte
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
