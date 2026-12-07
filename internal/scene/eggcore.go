package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 蛋的隐藏属性(PetEggCore) —— 二开新增(2026-12-07)。
//
// 关键发现: GoodsItem 里蛋有**两个**数据体:
//   egg_info(19) = PetEggBrief  —— 只有尺寸/孵化进度/来源, 之前只解析了这个
//   egg_core(20) = PetEggCore   —— **隐藏属性**: 血脉/性格/特长/六维/嗓音/性别
//
// 也就是说「蛋里到底有没有性格/特长/6维」的答案是: **有**。
// 之前看不到, 不是服务器没下发, 而是我们只读了 PetEggBrief 就停了。
//
// PetEggCore(17 字段):
//   1 blood_id          血脉(23=污染 24=奇异)
//   2 nature            性格 id
//   3 break_enhance_enum (repeated)
//   4 speciality_id     特长 id  <-- 蛋里就有!
//   5 egg_conf          蛋配置 id
//   6 mutation_type     变异位(异色/污染)
//   7 glass_info        炫彩
//   8 attr_list         六维(PetEggAttributeValue: attr_type + attr_value) <-- 蛋里就有!
//   9 voice             嗓音
//  10 pet_info_id
//  11 name / 12 gender / 13 nature_attr_id / 14 nature_attr_change_way
//  15 activity_partner_pet_data / 16 goods_second_reason / 17 name_src

// EggCore 是蛋壳里预置的个体属性。
type EggCore struct {
	BloodID    uint32           `json:"bloodId,omitempty"`
	Nature     uint32           `json:"nature,omitempty"`
	Speciality uint32           `json:"speciality,omitempty"`
	EggConf    uint32           `json:"eggConf,omitempty"`
	Mutation   uint32           `json:"mutation,omitempty"`
	GlassType  int32            `json:"glassType,omitempty"`
	GlassValue int32            `json:"glassValue,omitempty"`
	Attrs      []EggAttrValue   `json:"attrs,omitempty"`   // 六维
	Voice      int32            `json:"voice,omitempty"`
	PetInfoID  uint32           `json:"petInfoId,omitempty"`
	Name       string           `json:"name,omitempty"`
	Gender     uint32           `json:"gender,omitempty"`
	NatureAttrID uint32         `json:"natureAttrId,omitempty"`
}

// EggAttrValue 是一维属性(attr_type 1-6: 生命/物攻/魔攻/物防/魔防/速度)。
type EggAttrValue struct {
	Type  uint32 `json:"type"`
	Value int32  `json:"value"`
}

// ParseEggCore 精确按协议路径找 GoodsItem.egg_core。
//
// 实测结构(2026-12-07 核对描述符):
//   PlayerInfo(11).svr_data_info(11).goods_trans(88)
//     -> GoodsModifyTransAllInfo.goods_tran_msg_list(4)  (repeated)
//       -> GoodsModifyTransInfo.goods_modify_msg(4)
//         -> GoodsModifyMsg.goods_list(2)  (repeated GoodsItem)
//           -> GoodsItem.egg_info(19) / egg_core(20)
//
// 之前用「任意深度找 field 20」会大量误命中(别的消息的第 20 号字段),
// 必须按这条路径走, 且要求同一 GoodsItem 里有 egg_info(19)。
func ParseEggCore(body []byte) (EggCore, bool) {
	list := ParseEggCores(body)
	if len(list) == 0 {
		return EggCore{}, false
	}
	return list[0], true
}

// ParseEggCores 按协议路径找出全部蛋的 egg_core。
func ParseEggCores(body []byte) []EggCore {
	var out []EggCore

	// 1) PlayerInfo.svr_data_info(11).goods_trans(88)
	//    body 可能是 PlayerInfo 本身, 也可能外层还套着(登录包里 svr_data_info 在 11 号)。
	for _, sdi := range wireSubs(body, 11) {
		collectEggCores(sdi, &out)
	}
	// 也试把 body 当 svr_data_info 直接找(某些包只带这一段)
	collectEggCores(body, &out)
	return out
}

// collectEggCores 从 PlayerSvrDataInfo 里走 goods_trans(88) 收集蛋核心。
func collectEggCores(sdi []byte, out *[]EggCore) {
	gt := subMsg(sdi, 88) // goods_trans(GoodsModifyTransAllInfo)
	if gt == nil {
		return
	}
	// goods_tran_msg_list(4) repeated
	for _, trans := range wireSubs(gt, 4) {
		gm := subMsg(trans, 4) // GoodsModifyTransInfo.goods_modify_msg(4)
		if gm == nil {
			continue
		}
		for _, gi := range wireSubs(gm, 2) { // GoodsModifyMsg.goods_list(2) -> GoodsItem
			core := subMsg(gi, 20)
			if core == nil {
				continue
			}
			if subMsg(gi, 19) == nil { // 不是蛋(GoodsItem 必须带 egg_info)
				continue
			}
			if c, ok := parseEggCoreBody(core); ok {
				*out = append(*out, c)
			}
		}
	}
}


// parseEggCoreBody 解析 PetEggCore 本体。
func parseEggCoreBody(b []byte) (EggCore, bool) {
	var c EggCore
	found := false
	scanFields(b, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
		switch int(num) {
		case 1:
			c.BloodID = uint32(v)
			found = true
		case 2:
			c.Nature = uint32(v)
			found = true
		case 4:
			c.Speciality = uint32(v)
			found = true
		case 5:
			c.EggConf = uint32(v)
		case 6:
			c.Mutation = uint32(v)
			found = true
		case 7:
			if typ == protowire.BytesType {
				scanFields(val, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
					switch int(n) {
					case 1:
						c.GlassType = int32(gv)
					case 2:
						c.GlassValue = int32(gv)
					}
				})
			}
		case 8:
			if typ == protowire.BytesType {
				var av EggAttrValue
				scanFields(val, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
					switch int(n) {
					case 1:
						av.Type = uint32(gv)
					case 2:
						av.Value = int32(gv)
					}
				})
				if av.Type != 0 {
					c.Attrs = append(c.Attrs, av)
					found = true
				}
			}
		case 9:
			c.Voice = int32(v)
			found = true
		case 10:
			c.PetInfoID = uint32(v)
		case 11:
			c.Name = string(val)
		case 12:
			c.Gender = uint32(v)
		case 13:
			c.NatureAttrID = uint32(v)
		}
	})
	return c, found
}

// ParseEggCoreRaw 解一段已经是 PetEggCore 本体的字节(不找父级)。
// 供 BagItem.egg_core(16) 这种「已经拿到底层 bytes」的场景用。
func ParseEggCoreRaw(b []byte) (EggCore, bool) {
	return parseEggCoreBody(b)
}
