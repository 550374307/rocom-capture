package gamedata

import (
	"encoding/json"
	"log"
	"strconv"
)

// 系别克制表(二开新增)。
//
// 数据源 TYPE_DICTIONARY:每个系别一行,type_restraintN 表示「本系打 N 系」的克制类型。
// 缺失即 1.0 倍(中性)。克制类型到倍率的映射见 restraintMultiplier。
//
// 客户端战斗里算伤害时用的就是这套(BATTLE_GLOBAL_CONFIG 的克制系数),
// 抓包得到的伤害值与之吻合,可用于战斗模拟与「这一下能不能秒」的判断。

// TypeChart 是某系对全部目标的克制关系:目标系别 id → 克制类型。
type TypeChart struct {
	Name  string           `json:"name"`
	Short string           `json:"short"`
	Rst   map[string]int32 `json:"rst"` // 目标系别 id(字符串) → 克制类型
}

// nonBattleTypes 不是玩家可用的战斗系别, 统计/展示时应排除。
//
// 依据 TYPE_DICTIONARY: id1「无系别」、id7「岩系（废弃！）」、id21「空」、id90「Nonicon」。
// 排除后正好 18 个真实系别, 与游戏内一致。
var nonBattleTypes = map[uint32]bool{1: true, 7: true, 21: true, 90: true}

// IsBattleType 判断某系别 id 是否为玩家可用的战斗系别。
func IsBattleType(id uint32) bool { return !nonBattleTypes[id] }

func loadTypeChart() map[uint32]TypeChart {
	var raw map[string]TypeChart
	if err := json.Unmarshal(typeChartRaw, &raw); err != nil {
		// 静默吞掉会让整张表变空，下游（如探索进度过滤）会把数据全丢掉，且日志无提示。
		log.Printf("配置表解析失败 typeChartRaw: %v", err)
	}
	out := make(map[uint32]TypeChart, len(raw))
	for k, v := range raw {
	if id, err := parseUint32(k); err == nil {
		if !IsBattleType(id) {
			continue // 跳过 4 个非系别项(无系别/岩系废弃/空/Nonicon)
		}
		// 同时剔除指向非系别的克制边, 保证表内只有真实系别之间的关系
		if v.Rst != nil {
			for tid := range v.Rst {
				if t, e := parseUint32(tid); e == nil && !IsBattleType(t) {
					delete(v.Rst, tid)
				}
			}
		}
		out[id] = v
	}
	}
	return out
}

// TypeName 返回系别中文名。
func (db *DB) TypeName(id uint32) string {
	if t, ok := db.typeChart[id]; ok {
		return t.Name
	}
	return ""
}

// TypeShort 返回系别简称(火/水/草…)。
func (db *DB) TypeShort(id uint32) string {
	if t, ok := db.typeChart[id]; ok {
		return t.Short
	}
	return ""
}

// RestraintType 返回 attack 系打 defend 系的克制类型(0 表示中性)。
func (db *DB) RestraintType(attack, defend uint32) int32 {
	t, ok := db.typeChart[attack]
	if !ok {
		return 0
	}
	if v, ok := t.Rst[itoa(defend)]; ok {
		return v
	}
	return 0
}

// RestraintMultiplier 返回克制倍率。
//
// 与游戏 BATTLE_GLOBAL_CONFIG 一致:
//
//	0  无克制   ×1.00
//	1/2 克制    ×2.00
//	3  三克制   ×3.00
//	-1 被抵抗   ×0.50
//	-2 双抵抗   ×0.75
//	-3 三抵抗   ×0.99
func (db *DB) RestraintMultiplier(attack, defend uint32) float64 {
	return multiplierOf(db.RestraintType(attack, defend))
}

// TypeChartAll 返回整张克制表(前端渲染克制表用)。
func (db *DB) TypeChartAll() map[uint32]TypeChart { return db.typeChart }

// multiplierOf 把克制类型换算成伤害倍率(与游戏 BATTLE_GLOBAL_CONFIG 一致)。
func multiplierOf(t int32) float64 {
	switch t {
	case 1, 2:
		return 2.0
	case 3:
		return 3.0
	case -1:
		return 0.5
	case -2:
		return 0.75
	case -3:
		return 0.99
	}
	return 1.0
}

func itoa(v uint32) string {
	return strconv.FormatUint(uint64(v), 10)
}

func parseUint32(s string) (uint32, error) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint32(v), err
}
