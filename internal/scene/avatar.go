package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 同世界其他玩家(avatar)解析 —— 二开新增。
//
// 玩家在好友世界里同行时,服务器会把**好友的实体状态**下发到本机客户端
// (要画出他的角色、他丢出的精灵、他的战斗动画)。这些数据一直在包里,
// 但此前只解析 npc(11),avatar(12) 从未处理,所以「好友在哪、在抓什么」全丢了。
//
// ActorInfo -> avatar(12) = ActorInfo_Avatar(44 字段),这里取观察所需的部分:
//   base(1)               actor_id(2) owner_id(6) lv(11) name(12) pt(8)
//   avatar_base(47)       open_id(1)
//   throwed_pet_infos(9)  丢出的精灵 gid(1) npcId(2)      <-- 他丢球/放宠
//   catch_record_info(37) 捕捉记录 -> catch_info(1)        <-- 他抓到了什么
//   inner_battle(33)      在战斗中 -> info(1)
//   relation_interact(35) 牵手/互动 type(1) status(3) uin1p(5) uin2p(6)
//   move_info(29)         移动模式(1)
//   scene_pet_info(17)    身边场景宠 -> pet_infos(1)

// PlayAvatar 是同世界另一个玩家的可见状态。
type PlayAvatar struct {
	ActorID uint64
	Uin     uint64 // base.owner_id:玩家 uin(与账号 UID:xxx 同源)
	Name    string
	Level   int32
	Pos     Position
	Heading int32

	OpenID string

	ThrowedPets []PlayThrowedPet  // 他丢出的精灵
	CatchRecord []PlayCatchRecord // 他的捕捉记录
	InBattle    bool
	BattleState int32 // PlayerBattleState: 0=IDLE 1=IN_BATTLE 2=SETTLE 3=OBSERVING
	BattleID    uint64

	RelType   int32 // relation_interact.type
	RelStatus int32 // relation_interact.status
	RelUin1   uint64
	RelUin2   uint64

	MoveMode int32
	ScenePets []PlayScenePet
}

// PlayThrowedPet 是好友丢出的精灵。
//
// 同时带上从 npc_base 解出的展示字段:血脉(id 23=污染 24=奇异)、变异位、
// 性格。这些在**捕捉之前**就在 AOI 实体里下发,所以能看到「他会什么奇异技能」。
type PlayThrowedPet struct {
	Gid   uint64
	NpcID uint32
	Level int32  // npc_base 里的 lv(没有则 0)

	BloodID  uint32 // npc_base.blood_id(或 blood_mix_skill_dam_type 映射)
	NatureID uint32 // npc_base.nature
	Mutation uint32 // npc_base.mutation_type(位标志)
	GlassType   int32
	GlassValue  int32
}

// PlayCatchRecord 是好友的捕捉记录(Raw 保留原字节供解包数据对照)。
type PlayCatchRecord struct {
	CfgID int32
	Gid   uint64
	Raw   []byte
}

// PlayScenePet 是好友身边的场景宠。
type PlayScenePet struct {
	ActorID uint64
	CfgID   int32
	Raw     []byte
}

// ParseAvatars 从一条周边实体消息(0x014a / 0x0414 / 0x0413)抽出全部 avatar。
//
// 三种入口都试:0x014a 的 other_actors(7);0x0414 的 acts(1)->actor_enter(1)->actors(1);
// 0x0413 的批量结构。逐层往下钻两到三层即可覆盖,不必按 opcode 分流。
func ParseAvatars(body []byte) []PlayAvatar {
	var out []PlayAvatar
	seen := map[uint64]bool{}
	add := func(b []byte) {
		if a, ok := parseAvatar(b); ok && !seen[a.ActorID] {
			seen[a.ActorID] = true
			out = append(out, a)
		}
	}
	var dive func(b []byte, depth int)
	dive = func(b []byte, depth int) {
		if depth <= 0 {
			return
		}
		scanFields(b, func(num protowire.Number, typ protowire.Type, val []byte, _ uint64) {
			if typ != protowire.BytesType {
				return
			}
			// 先当作 ActorInfo 试
			add(val)
			// 再往下钻一层(批次包)
			dive(val, depth-1)
		})
	}
	// 先试 body 本身就是 ActorInfo 的情况(进场快照的单条实体、测试构造)。
	// 只遍历字段会让这种输入永远解析不出来 —— 曾因此导致联机页永久空。
	add(body)
	dive(body, 6)
	return out
}

// parseAvatar 解析单个 ActorInfo;不是 avatar(12) 类型返回 false。
func parseAvatar(b []byte) (PlayAvatar, bool) {
	av := subMsg(b, 12)
	if av == nil {
		return PlayAvatar{}, false
	}
	a := PlayAvatar{}

	if base := subMsg(av, 1); base != nil {
		scanFields(base, func(n protowire.Number, t protowire.Type, v []byte, gv uint64) {
			switch int(n) {
			case 2:
				a.ActorID = gv
			case 6:
				a.Uin = gv
			case 11:
				a.Level = int32(gv)
			case 12:
				a.Name = string(v)
			}
		})
		if pt := subMsg(base, 8); pt != nil {
			if pos := subMsg(pt, 1); pos != nil {
				scanFields(pos, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
					switch int(n) {
					case 1:
						a.Pos.X = int32(gv)
					case 2:
						a.Pos.Y = int32(gv)
					case 3:
						a.Pos.Z = int32(gv)
					}
				})
			}
			if dir := subMsg(pt, 2); dir != nil {
				if v, ok := wireVarint(dir, 3); ok {
					a.Heading = int32(v) / 100 // 与移动包 yaw 同标度(0.01 度)
				}
			}
		}
	}

	// owner_id: base(6) 在部分包里为 0, 用 relation_interact 的 uin 兜底(见下)。
	if ab := subMsg(av, 47); ab != nil {
		if oid, ok := wireBytes(ab, 1); ok {
			a.OpenID = string(oid)
		}
	}

	for _, item := range wireSubs(av, 9) {
		var tp PlayThrowedPet
		scanFields(item, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
			switch int(n) {
			case 1:
				tp.Gid = gv
			case 2:
				tp.NpcID = uint32(gv)
			}
		})
		if tp.NpcID != 0 || tp.Gid != 0 {
			a.ThrowedPets = append(a.ThrowedPets, tp)
		}
	}

	if cr := subMsg(av, 37); cr != nil {
		if ci := subMsg(cr, 1); ci != nil {
			rec := PlayCatchRecord{Raw: ci}
			scanFields(ci, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
				switch int(n) {
				case 1:
					rec.Gid = gv
				case 2:
					rec.CfgID = int32(gv)
				}
			})
			a.CatchRecord = append(a.CatchRecord, rec)
		}
	}

	// inner_battle(33) -> info(1) = InnerBattleInfo。
	// 注意: 服务器对**所有**玩家都下发这个空壳消息, 不能"有 info 就在战斗"。
	// 真判据是 battle_state(1) != IDLE, 或带了队伍(side_a_pets=3 / side_b_pets=4)。
	if ib := subMsg(av, 33); ib != nil {
		if info := subMsg(ib, 1); info != nil && len(info) > 0 {
			if st, ok := wireVarint(info, 1); ok {
				a.BattleState = int32(st)
				a.InBattle = int32(st) != 0 // PlayerBattleState: 0=IDLE, 1=IN_BATTLE, ...
			}
			if len(wireSubs(info, 3)) > 0 || len(wireSubs(info, 4)) > 0 {
				a.InBattle = true
			}
			if v, ok := wireVarint(info, 2); ok {
				a.BattleID = v
			}
		}
	}

	if ri := subMsg(av, 35); ri != nil {
		scanFields(ri, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
			switch int(n) {
			case 1:
				a.RelType = int32(gv)
			case 3:
				a.RelStatus = int32(gv)
			case 5:
				a.RelUin1 = gv
			case 6:
				a.RelUin2 = gv
			}
		})
	}

	if mi := subMsg(av, 29); mi != nil {
		if v, ok := wireVarint(mi, 1); ok {
			a.MoveMode = int32(v)
		}
	}

	if sp := subMsg(av, 17); sp != nil {
		for _, item := range wireSubs(sp, 1) {
			pet := PlayScenePet{Raw: item}
			scanFields(item, func(n protowire.Number, t protowire.Type, _ []byte, gv uint64) {
				switch int(n) {
				case 1:
					pet.ActorID = gv
				case 2:
					pet.CfgID = int32(gv)
				}
			})
			a.ScenePets = append(a.ScenePets, pet)
		}
	}

	return a, a.ActorID != 0
}
