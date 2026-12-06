package scene

// 投掷（丢球）协议解析。
//
// ## 协议（来自 all.pb 的 ZoneSceneBeginThrowReq 定义 + 实测校验）
//
//   c2s 0x0200 BEGIN_THROW_REQ   len=40
//   s2c 0x0201 BEGIN_THROW_RSP   len=22  ret_code=0 表示成功
//   c2s 0x0202 END_THROW_REQ     len=88  含落点/目标参数
//   s2c 0x0203 END_THROW_RSP     len=22
//
//   选球：c2s 0x0204 CHANGE_SELECTED_THROW_ITEM_REQ  len=24
//         field1 { field1=2, field2=<item_conf_id> }
//         field2 = <剩余数量>
//
// ## 字段编号的确认过程
//
// all.pb 里字段声明顺序是
//   throw_type, gid, throw_id, item_conf_id, change_team, throw_action_type, charge_stage
// 实测包（2026-12-06，Pal 骑乘静止连丢）解出来是
//   field1=1          (常量)     -> throw_type
//   field2=741        (常量)     -> gid
//   field3=2013,2014… (单调递增) -> throw_id
//   field4=100274     (球种)     -> item_conf_id
//   field5=(空 bytes)            -> change_team
//   field7=0                     -> charge_stage
// 两者完全自洽，故按声明顺序编号。
//
// **注意**：客户端不按字段号升序序列化（实测顺序 7,4,5,2,1,3），
// 所以解析必须做成顺序无关的 tag 循环，不能假定顺序。

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 投掷相关 opcode（ZoneSvrCmd）。
const (
	OpBeginThrowReq      = 0x0200 // ZONE_SCENE_BEGIN_THROW_REQ, c2s
	OpBeginThrowRsp      = 0x0201 // ZONE_SCENE_BEGIN_THROW_RSP, s2c
	OpEndThrowReq        = 0x0202 // ZONE_SCENE_END_THROW_REQ, c2s
	OpEndThrowRsp        = 0x0203 // ZONE_SCENE_END_THROW_RSP, s2c
	OpChangeThrowItemReq = 0x0204 // ZONE_CHANGE_SELECTED_THROW_ITEM_REQ, c2s
	OpChangeThrowItemRsp = 0x0205 // ZONE_CHANGE_SELECTED_THROW_ITEM_RSP, s2c
	OpThrowItemNotify    = 0x028c

	// 以下为命中/捕捉链路(2026-12-06 补): 只在真正命中精灵时出现。
	OpProcessThrowReq     = 0x0206 // ZONE_SCENE_PROCESS_THROW_REQ, c2s(带目标坐标/精灵)
	OpProcessThrowRsp     = 0x0207 // ZONE_SCENE_PROCESS_THROW_RSP, s2c
	OpThrowCatchFinishReq = 0x1982 // ZONE_SCENE_THROW_CATCH_FINISH_REQ, c2s
	OpThrowCatchFinishRsp = 0x1983 // ZONE_SCENE_THROW_CATCH_FINISH_RSP, s2c // ZONE_CHANGE_SELECTED_THROW_ITEM_NOTIFY, s2c
)

// ThrowReq 是一次丢球的请求参数。
type ThrowReq struct {
	ThrowType   int32  // field 1
	Gid         int32  // field 2
	ThrowID     int32  // field 3，同一会话内单调递增
	ItemConfID  int32  // field 4，球种（BAG_ITEM_CONF 的 id，如 100274=调温球）
	ChangeTeam  []byte // field 5
	ActionType  int32  // field 6
	ChargeStage int32  // field 7
}

// throwReqWire 是各字段期望的 wire type，用于校验起点。
var throwReqWire = map[protowire.Number]protowire.Type{
	1: protowire.VarintType,
	2: protowire.VarintType,
	3: protowire.VarintType,
	4: protowire.VarintType,
	5: protowire.BytesType,
	6: protowire.VarintType,
	7: protowire.VarintType,
}

// subHeaderLen 是 AppBody 前的固定子头长度（实测 6 字节：4 字节 0 + 2 字节序号）。
const throwSubHeader = 6

// ParseBeginThrowReq 解析丢球请求。
//
// 第二个返回值表示是否解出了 item_conf_id —— 只有它能让统计有意义，
// 所以缺它就算解析失败（起点错位时很容易只解出几个 varint 就停）。
func ParseBeginThrowReq(body []byte) (ThrowReq, bool) {
	var r ThrowReq
	if len(body) <= throwSubHeader {
		return r, false
	}
	rest := body[throwSubHeader:]
	gotItem := false
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		want, known := throwReqWire[num]
		if !known || want != typ {
			break // 越界字段 / wire type 不符：到了 trailer
		}
		rest = rest[n:]
		switch num {
		case 1, 2, 3, 4, 6, 7:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return r, gotItem
			}
			iv := int32(v)
			switch num {
			case 1:
				r.ThrowType = iv
			case 2:
				r.Gid = iv
			case 3:
				r.ThrowID = iv
			case 4:
				r.ItemConfID = iv
				gotItem = true
			case 6:
				r.ActionType = iv
			case 7:
				r.ChargeStage = iv
			}
			rest = rest[m:]
		case 5:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return r, gotItem
			}
			r.ChangeTeam = append([]byte(nil), sub...)
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return r, gotItem
			}
			rest = rest[m:]
		}
	}
	return r, gotItem
}

// ThrowItemChange 是「切换选中投掷物」的请求（0x0204）。
type ThrowItemChange struct {
	// 0x0204 的 field1 内层: field1=类型(1=球), field2=物品实例 gid(不是配置ID)
	ItemType  int32 // field1 内层的 field1
	ItemGID   int32 // field1 内层的 field2 —— bag_item.gid
	ItemConfID int32 // 兼容旧字段名(=ItemGID)
	Count      int32 // field2，剩余数量
}

// ParseChangeThrowItemReq 解析选球请求。实测长度 24：
//
//	0000000015ab 0a06080210b28401 1025 7a2f 7473663467 08
//	子头6B       field1(内嵌)      field2  trailer   tsf4g
func ParseChangeThrowItemReq(body []byte) (ThrowItemChange, bool) {
	var c ThrowItemChange
	if len(body) <= throwSubHeader {
		return c, false
	}
	rest := body[throwSubHeader:]
	got := false
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		rest = rest[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return c, got
			}
			rest = rest[m:]
			// 内层：field1=类型(2), field2=item_conf_id
			inner := sub
			for len(inner) > 0 {
				fn, ft, nn := protowire.ConsumeTag(inner)
				if nn < 0 {
					break
				}
				inner = inner[nn:]
				if ft != protowire.VarintType {
					m2 := protowire.ConsumeFieldValue(fn, ft, inner)
					if m2 < 0 {
						break
					}
					inner = inner[m2:]
					continue
				}
				v, m2 := protowire.ConsumeVarint(inner)
				if m2 < 0 {
					break
				}
				if fn == 1 {
					c.ItemType = int32(v)
					got = true
				}
				if fn == 2 {
					c.ItemGID = int32(v)
					c.ItemConfID = c.ItemGID
					got = true
				}
				inner = inner[m2:]
			}
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return c, got
			}
			c.Count = int32(v)
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return c, got
			}
			rest = rest[m:]
		}
	}
	return c, got
}

// ParseBeginThrowRspRetCode 取丢球响应的 ret_code（field1 内层 field1）。
//
// **s2c 包没有那 6 字节子头**——实测 0x0201 的 body 直接以 0a020800 开头
// （0a=field1 len2, 内层 08 00 = field1 varint 0），前面没有 00000000xxxx。
// 这点和 c2s 不同，写解析时容易顺手套用 c2s 的偏移而解不出来。
func ParseBeginThrowRspRetCode(body []byte) (int32, bool) {
	if len(body) == 0 {
		return 0, false
	}
	rest := body
	num, typ, n := protowire.ConsumeTag(rest)
	if n < 0 || num != 1 || typ != protowire.BytesType {
		return 0, false
	}
	sub, m := protowire.ConsumeBytes(rest[n:])
	if m < 0 {
		return 0, false
	}
	inner := sub
	fn, ft, nn := protowire.ConsumeTag(inner)
	if nn < 0 || fn != 1 || ft != protowire.VarintType {
		return 0, false
	}
	v, m2 := protowire.ConsumeVarint(inner[nn:])
	if m2 < 0 {
		return 0, false
	}
	return int32(v), true
}

// ParseBeginThrowRspThrowID 取响应里的 throw_id。
//
// 实测 0x0201 body: 0a020800 10 dd0f ...
//
//	field1(len2){field1=0}   = ret_info{ret_code}
//	field2 = dd0f(varint)    = throw_id，与对应请求的 field3 一致
func ParseBeginThrowRspThrowID(body []byte) (int32, bool) {
	if len(body) == 0 {
		return 0, false
	}
	rest := body
	var id int32
	gotID := false
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		rest = rest[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			_, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return id, gotID
			}
			rest = rest[m:]
		case num == 2 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return id, gotID
			}
			id, gotID = int32(v), true
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return id, gotID
			}
			rest = rest[m:]
		}
	}
	return id, gotID
}

// ThrowTargetNpcInfo 是一发球命中的目标。来源 all.pb 的 ThrowTargetNpcInfo(off=517302)。
//
// is_back_stab 是最有价值的字段: 背后命中对捕捉率有显著加成,
// 自动化若能与 npc_pos 和角色朝向配合做到背刺, 是提升效率的关键。
type ThrowTargetNpcInfo struct {
	NpcID          int64
	NpcConfID      int32 // 精灵配置 id, 可查 species/等级
	OptionID       int32
	NpcAIStatus    int32
	NpcAIBehavior  int32
	Pos            Position // npc_pos: 目标坐标
	HasPos         bool
	WeaknessPos    string // 弱点部位名
	GainExposePos  string
	IsBackStab     bool // 是否背刺
	NpcLogicID     int64
	NpcRefreshType int32
	EnvType        int32
}

// ProcessThrowReq 是一发球命中精灵时的请求(0x0206)。
// 实测: 空投不会产生这个包, 只有真的命中目标才有。
type ProcessThrowReq struct {
	ThrowType  int32
	ThrowID    int64
	ItemConfID int32
	Targets    []ThrowTargetNpcInfo
}

// ParseProcessThrowReq 解析 ZoneSceneProcessThrowReq。
func ParseProcessThrowReq(body []byte) (ProcessThrowReq, bool) {
	var r ProcessThrowReq
	got := false
	rest := body
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		next := rest[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 {
				return r, false
			}
			r.ThrowType = int32(v)
			next = next[m:]
		case num == 2 && typ == protowire.BytesType:
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 {
				return r, false
			}
			if ti, ok := parseThrowTarget(sub); ok {
				r.Targets = append(r.Targets, ti)
				got = true
			}
			next = next[m:]
		case num == 3 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 {
				return r, false
			}
			r.ThrowID = int64(v)
			got = true
			next = next[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 {
				return r, false
			}
			r.ItemConfID = int32(v)
			next = next[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, next)
			if m < 0 {
				return r, false
			}
			next = next[m:]
		}
		rest = next
	}
	return r, got
}

func parseThrowTarget(b []byte) (ThrowTargetNpcInfo, bool) {
	var r ThrowTargetNpcInfo
	got := false
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		next := rest[n:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(next)
			if m < 0 {
				return r, false
			}
			switch num {
			case 1:
				r.NpcID = int64(v)
				got = true
			case 2:
				r.NpcConfID = int32(v)
			case 3:
				r.OptionID = int32(v)
			case 4:
				r.NpcAIStatus = int32(v)
			case 5:
				r.NpcAIBehavior = int32(v)
			case 9:
				r.IsBackStab = v != 0
			case 10:
				r.NpcLogicID = int64(v)
			case 11:
				r.NpcRefreshType = int32(v)
			case 12:
				r.EnvType = int32(v)
			}
			next = next[m:]
		} else if typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 {
				return r, false
			}
			switch num {
			case 6:
				if p, ok := parsePosition(sub); ok {
					r.Pos = p
					r.HasPos = true
				}
			case 7:
				r.WeaknessPos = string(sub)
			case 8:
				r.GainExposePos = string(sub)
			}
			next = next[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, next)
			if m < 0 {
				return r, false
			}
			next = next[m:]
		}
		rest = next
	}
	return r, got
}

// ParseCatchFinishReq 取 0x1982 里的 throw_id, 用于对上哪一发捕捉成功。
// CatchFinish 是 0x1982 捕捉完成的内容。
//
// 实测 body 前面有 6 个 0x00 填充, 结构为:
//   000000000000 | 08ee13 | 18f753
//   [6字节填充]    f1       f3
//   f1 = throw_id (对上 0x0200 同名发的 f3)
//   f3 = 被捕捉精灵的 npc_id(实体 id, 与 gid 不同)
type CatchFinish struct {
	ThrowID int64
	NpcID   int64 // 被捕捉的精灵实体 id; 0 表示包里没带
}

// ParseCatchFinishReq 解析 0x1982。返回 ThrowID 必有值, NpcID 可能为 0。
func ParseCatchFinishReq(body []byte) (CatchFinish, bool) {
	var r CatchFinish
	got := false
	// 实测 body 前面有 6 个 0x00 填充: 000000000000 08ee13 ...
	// 直接从头解会撞上 tag=0 而失败, 先跳过前导零(与 0x0133 同样的处理)。
	for len(body) > 0 && body[0] == 0 {
		body = body[1:]
	}
	rest := body
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		next := rest[n:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(next)
			if m < 0 {
				break
			}
			switch num {
			case 1:
				r.ThrowID = int64(v)
				got = true
			case 3:
				r.NpcID = int64(v)
			}
			next = next[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, next)
			if m < 0 {
				break
			}
			next = next[m:]
		}
		rest = next
	}
	return r, got
}

// ── 0x0202 END_THROW_REQ：命中目标的真正来源 ─────────────────
//
// **逆向依据**（CatchPetComponent:StartCatchPetInner，2026-12-06）：
//
//   local endThrowReq = ProtoMessage:newZoneSceneEndThrowReq()
//   endThrowReq.throw_type = ThrowType.THROW_BAGITEM
//   endThrowReq.gid = Session:GetGID()
//   endThrowReq.throw_id = Session:GetThrowID()
//   endThrowReq.fly_distance = round(sqrt(Session:GetFlyDistance()))
//   endThrowReq.end_throw_pos = ClientPos2ServerPos(CatchTarget位置)
//   endThrowReq.item_conf_id = Session:GetItemID()
//   if CatchTarget then
//     local actDir = CatchTarget位置 - 球位置
//     is_back_stab = SceneUtils.TriggerBackwardCatch(CatchTarget, actDir)
//   end
//   for _, Target in ipairs(AllCatchTargets) do
//     targetInfo.npc_id / npc_conf_id / npc_ai_status / npc_ai_behavior
//     targetInfo.is_back_stab / env_type / movement_mode / npc_logic_id
//     table.insert(endThrowReq.throw_target_npc_infos, targetInfo)
//   end
//   endThrowReq.throw_effect = ThrowEffect.CATCH
//   SendWithHandler(ZONE_SCENE_END_THROW_REQ, endThrowReq, ...)
//
// 所以**命中目标只在 0x0202 里**，与 0x0206 无关：
//   0x0206 只有 ThrowLightBallSession（魔法星光球揭示 NPC）会发，
//   普通丢球永远不走它（实测 161 发投掷里 0 次）。
//
// 长度差异可用于快速判断：
//   len=88  空投（没有 throw_target_npc_infos）
//   len=136 带 1 个目标
//
// 字段号（all.pb 声明顺序 + 实测校验，样本 2026-12-06）：
//   field 3  throw_id          = 2
//   field 4  throw_target_npc_infos[0]
//                f1  npc_id          = 9252649407629889117
//                f2  npc_conf_id     = 10843
//                f4  option_id       = 1
//                f5  npc_ai_status   = 0
//                f9  is_back_stab    = 1        ← 背刺
//                f12 npc_logic_id    = 1
//                f13 npc_refresh_type= 1
//   field 7  fly_distance      = 1545
//   field 16 item_conf_id      = 100274 (球种，与 0x0200 field4 相同)
//   field 1/2 throw_type/gid   = 1 / 741
//
// **注意 field 16 的 tag 是双字节 0x80 0x01**。用单字节方式读 tag 会把它当成
// 「field 16 + 值 1」，看起来像个布尔量 —— 排查时被这个坑过一次。
// 必须用 protowire.ConsumeTag（Python 手写脚本容易在这里出错）。

// EndThrowTarget 是 throw_target_npc_infos 的一项。
type EndThrowTarget struct {
	NpcID         uint64 `json:"npcId"`
	NpcConfID     int32  `json:"npcConfId"`
	OptionID      int32  `json:"optionId"`
	NpcAiStatus   int32  `json:"npcAiStatus"`
	NpcAiBehavior int32  `json:"npcAiBehavior"`
	IsBackStab    bool   `json:"isBackStab"`
	NpcLogicID    int64  `json:"npcLogicId"`
	NpcRefreshTyp int32  `json:"npcRefreshType"`
	EnvType       int32  `json:"envType"`
	MovementMode  int32  `json:"movementMode"`
}

// EndThrowReq 是一次丢球结束时的完整参数。
type EndThrowReq struct {
	ThrowID     int64            `json:"throwId"`
	FlyDistance int32            `json:"flyDistance"`
	// ItemConfID 是球种（BAG_ITEM_CONF 的 id）。实测与同一发的 0x0200 field4 一致，
	// 可用来交叉校验解析是否错位 —— 这两个包解出的 item_conf_id 必须相同。
	ItemConfID int32 `json:"itemConfId"`
	// EndThrowPos 是落点（field 6，PositionR）。世界坐标，单位 cm，不除 100。
	// 实测飞距 1300~1800 与「角色→落点」的直线距离吻合（差一个球出手点）。
	EndThrowPos [3]int64 `json:"endThrowPos"`
	HasPos      bool     `json:"hasPos"`
	Targets     []EndThrowTarget `json:"targets"`
}

// ParseEndThrowReq 解析 0x0202 END_THROW_REQ。
//
// 返回 (req, ok)。ok 为 false 只表示「连 throw_id 都没解出来」，
// 空投（Targets 为空）是合法结果，ok 仍为 true。
func ParseEndThrowReq(body []byte) (EndThrowReq, bool) {
	var r EndThrowReq
	if len(body) <= throwSubHeader {
		return r, false
	}
	rest := body[throwSubHeader:]
	gotID := false
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		rest = rest[n:]
		switch {
		case num == 5 && typ == protowire.VarintType:
			// **throw_id 在 field 5，不是 field 3**。
			// 用 0x0200 的 throw_id 集合做交叉校验：field 5 命中率 182/185(98%)，
			// 而 field 3 是 0/185 —— field 3 是另一个小整数(0/1/2)。
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return r, gotID
			}
			r.ThrowID, gotID = int64(v), true
			rest = rest[m:]
		case num == 7 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return r, gotID
			}
			r.FlyDistance = int32(v)
			rest = rest[m:]
		case num == 16 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return r, gotID
			}
			r.ItemConfID = int32(v)
			rest = rest[m:]
		case num == 6 && typ == protowire.BytesType:
			// PositionR{ pos = 内层 f1/f2/f3 }，客户端不按序序列化（实测 f2,f3,f1）。
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return r, gotID
			}
			if pos, ok := parsePositionR(sub); ok {
				r.EndThrowPos, r.HasPos = pos, true
			}
			rest = rest[m:]
		case num == 4 && typ == protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return r, gotID
			}
			if t, ok := parseEndThrowTarget(sub); ok {
				r.Targets = append(r.Targets, t)
			}
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return r, gotID
			}
			rest = rest[m:]
		}
	}
	return r, gotID
}

// parseEndThrowTarget 解析 ThrowTargetNpcInfo。
// 只要解出 npc_id 或 npc_conf_id 就认为有效（起点错位时会两个都没有）。
func parseEndThrowTarget(b []byte) (EndThrowTarget, bool) {
	var t EndThrowTarget
	got := false
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		rest = rest[n:]
		if typ != protowire.VarintType {
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				break
			}
			rest = rest[m:]
			continue
		}
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			break
		}
		rest = rest[m:]
		switch num {
		case 1:
			t.NpcID, got = v, true
		case 2:
			t.NpcConfID, got = int32(v), true
		case 4:
			t.OptionID = int32(v)
		case 5:
			t.NpcAiStatus = int32(v)
		case 6:
			t.NpcAiBehavior = int32(v)
		case 9:
			t.IsBackStab = v != 0
		case 12:
			t.NpcLogicID = int64(v)
		case 13:
			t.NpcRefreshTyp = int32(v)
		case 14:
			t.EnvType = int32(v)
		case 15:
			t.MovementMode = int32(v)
		}
	}
	return t, got
}

// parsePositionR 解落点坐标 → [x, y, z]。
//
// 实测 field 6 直接就是三个 varint（没有 PositionR 外层包装）：
//
//   10 acde2a  18 ae01  08 bad71a
//   f2=700204  f3=174   f1=437178   ← 客户端不按序序列化
//
// 数值就是世界坐标（cm），**不是 zigzag、不除 100**：
//   该发落点 (437178, 700204, 174)，同时刻角色在 (435893, 701639, -131) 附近，
//   相距约 1800cm，与该发 fly_distance=1878 吻合。
func parsePositionR(b []byte) ([3]int64, bool) {
	var pos [3]int64
	got := 0
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 || typ != protowire.VarintType {
			break
		}
		rest = rest[n:]
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			break
		}
		rest = rest[m:]
		switch num {
		case 1:
			pos[0], got = int64(v), got+1
		case 2:
			pos[1], got = int64(v), got+1
		case 3:
			pos[2], got = int64(v), got+1
		}
	}
	return pos, got >= 2 // 至少解出两个轴才算有效
}

// ParseCatchFinishRsp 解析 0x1983 捕捉完成响应，取出被捕获的精灵与新获得的精灵。
//
// 实测结构(2026-12-06 len=102):
//   f1 = {
//     f1 = 0                     ret_code
//     f3 = {f1 = {f1:1, f2:100122, f3:2, f9:114, f17:<实体id>, f21:...}},
//         被捕获的精灵: f2=conf_id, f17=实体 id, f21=等级
//     f4 = {
//       f1 = {f1:1, f2:2, f3:19347, f5:100122, f11:114, f15:...},  新精灵 PetData
//       f2 = 363529,    新精灵 gid
//       f3 = 1439343}}  新精灵 conf_id
//
// 之前只解析 0x1982(捕捉完成的请求)，但它的 npc_id 在实测包里是 field 20
// 而不是 field 3，所以 NpcID 恒为 0 —— 捕获成功与否一直判不出来。
// 真正的判定依据在这个响应里。
type CatchFinishRsp struct {
	RetCode        int32 `json:"retCode"`
	TargetConfID   int32 `json:"targetConfId"`
	TargetEntityID int64 `json:"targetEntityId"`
	TargetLevel    int32 `json:"targetLevel"`
	NewGid         int64 `json:"newGid"`
	NewConfID      int32 `json:"newConfId"`
	NewLevel       int32 `json:"newLevel"`
	// NewPetConfID 新获得精灵的**精灵配置 id**(f4.f1.f5)。
	// 注意 f4.f3 是投掷物 id, 不是精灵 id, 拿它查名字会查不到。
	NewPetConfID   int32 `json:"newPetConfId"`
	// NewPetID 新获得精灵的精灵 id(f4.f1.f3)。
	NewPetID      int32 `json:"newPetId"`
}

// ParseCatchFinishRsp 解析 0x1983。
func ParseCatchFinishRsp(body []byte) (CatchFinishRsp, bool) {
	var r CatchFinishRsp
	// 顶层: f1 是嵌套
	for _, f := range pwFields(body) {
		if f.num != 1 || f.typ != protowire.BytesType {
			continue
		}
		for _, f2 := range pwFields(f.val) {
			switch {
			case f2.num == 1 && f2.typ == protowire.VarintType:
				r.RetCode = int32(f2.num2)
			case f2.num == 3 && f2.typ == protowire.BytesType:
				// f3.f1 = 被捕获精灵
				for _, f3 := range pwFields(f2.val) {
					if f3.num != 1 || f3.typ != protowire.BytesType {
						continue
					}
					for _, f4 := range pwFields(f3.val) {
						if f4.typ != protowire.VarintType {
							continue
						}
						switch f4.num {
						case 2:
							r.TargetConfID = int32(f4.num2)
						case 17:
							r.TargetEntityID = int64(f4.num2)
						case 21:
							r.TargetLevel = int32(f4.num2)
						}
					}
				}
			case f2.num == 4 && f2.typ == protowire.BytesType:
				for _, f3 := range pwFields(f2.val) {
					switch {
					case f3.typ == protowire.VarintType && f3.num == 2:
						r.NewGid = int64(f3.num2)
					case f3.typ == protowire.VarintType && f3.num == 3:
						r.NewConfID = int32(f3.num2)
					case f3.num == 1 && f3.typ == protowire.BytesType:
						// 新精灵的 PetData: f3=精灵id, f5=精灵conf_id, f11=等级, f15=实体id
						// (f4.f3 是投掷物 id, 不能拿来查名字)
						for _, f4 := range pwFields(f3.val) {
							if f4.typ != protowire.VarintType {
								continue
							}
							switch f4.num {
							case 3:
								r.NewPetID = int32(f4.num2)
							case 5:
								r.NewPetConfID = int32(f4.num2)
							case 11:
								r.NewLevel = int32(f4.num2)
							}
						}
					}
				}
			}
		}
	}
	got := r.NewGid != 0 || r.TargetConfID != 0
	return r, got
}

// pwField 是 protowire 解析出的一个字段。
type pwField struct {
	num  protowire.Number
	typ  protowire.Type
	num2 uint64        // varint 值
	val  []byte        // bytes 内容
}

// pwFields 把一段 protobuf 拆成字段列表。
func pwFields(b []byte) []pwField {
	var out []pwField
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		f := pwField{num: num, typ: typ}
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return out
			}
			f.num2 = v
			b = b[m:]
		case protowire.BytesType:
			sub, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return out
			}
			f.val = sub
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return out
			}
			b = b[m:]
		}
		out = append(out, f)
	}
	return out
}