package gamedata

import (
	"encoding/json"
)

// 血脉与性格展示数据(二开新增)。
//
// 血脉(PET_BLOOD_CONF):24 种,id 24 =「奇异」,id 23 =「污染」。
// 每种血脉直接绑定 blood_skill;野生宠在 AOI 里就带 blood_id(见 docs/map.md),
// 所以**捕捉前**就能知道它是什么血脉、会什么血脉技能。
//
// 性格(NATURE_CONF):31 种,给出 +10%/-10% 的六维维度。

// Blood 是血脉展示信息。
type Blood struct {
	Name   string       `json:"name"`
	Type   int32        `json:"type,omitempty"`
	Skills []BloodSkill `json:"skills,omitempty"`
}

// BloodSkill 是血脉技能。
type BloodSkill struct {
	ID   uint32 `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon,omitempty"`
}

// NatureInfo 是性格展示信息。
type NatureInfo struct {
	Name    string `json:"name"`
	Pos     int32  `json:"pos,omitempty"`
	Neg     int32  `json:"neg,omitempty"`
	PosProp int32  `json:"posProp,omitempty"`
	NegProp int32  `json:"negProp,omitempty"`
	// PosGrow 是每升 1 星追加的增益比例(万分比, 200 = +2%/星); 减益不成长。
	PosGrow int32  `json:"posGrow,omitempty"`
}

// BloodInfo 返回血脉信息。
func (db *DB) BloodInfo(id uint32) (Blood, bool) {
	b, ok := db.bloods[id]
	return b, ok
}

// NatureInfoOf 返回性格完整信息(含六维增减)。
func (db *DB) NatureInfoOf(id uint32) (NatureInfo, bool) {
	n, ok := db.natures[id]
	return n, ok
}

func loadBloods() map[uint32]Blood {
	var raw map[string]Blood
	_ = json.Unmarshal(petBloodRaw, &raw)
	out := make(map[uint32]Blood, len(raw))
	for k, v := range raw {
		if id, err := parseUint32(k); err == nil {
			out[id] = v
		}
	}
	return out
}

func loadNatures() map[uint32]NatureInfo {
	var raw map[string]struct {
		Name    string `json:"name"`
		Pos     int32  `json:"pos"`
		Neg     int32  `json:"neg"`
		PosProp int32  `json:"posProp"`
		NegProp int32  `json:"negProp"`
	PosGrow int32  `json:"posGrow"`
	}
	_ = json.Unmarshal(petNatureRaw, &raw)
	out := make(map[uint32]NatureInfo, len(raw))
	for k, v := range raw {
		if id, err := parseUint32(k); err == nil {
			out[id] = NatureInfo{Name: v.Name, Pos: v.Pos, Neg: v.Neg, PosProp: v.PosProp, NegProp: v.NegProp, PosGrow: v.PosGrow}
		}
	}
	return out
}
