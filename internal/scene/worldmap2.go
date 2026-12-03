package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 世界地图入口 —— 传送网络的真正数据源（实测确认的字段布局）。
//
// 路径（0x015c TeleportNotify / 0x0152 EnterSceneRsp 都一样）：
//   self_info(21 或 11) → avatar(12) → world_map_info(19)
//
// world_map_info 结构（实测）：
//   1 entries                            WorldMapEntries  ← 390 条
//   2 unlocked_world_map_block_cfg_ids   repeated int32   ← 5 个区块
//   3 main_scene_pt
//   4 layered_world_map_explore_info     ← 探索进度 213 条
//
// entries 里每条 WorldMapEntry：
//   1 entry_type      1=MySelf 2=BText 4=Npc 8=Area 16=SceneEvent 32=Mark
//   8 npc_entry_info  WorldMapEntry_Npc
//       1 world_map_cfg_id
//       2 world_map_npc_infos  repeated WorldMapNpcInfo   ★ 坐标在这一层
//          1 npc_logic_id
//          2 npc_cfg_id
//          3 npc_refresh_id
//          4 npc_pos        Position(x/y/z 厘米)          ★ 坐标
//          6 npc_level
//          8 status
//
// 早前误以为 pos 直接在 npc_entry_info(4)，导致 365 个入口全部取不到坐标。

// WorldMapEntry 是一条地图入口。
type WorldMapEntry struct {
	Type   int32
	CfgID  int32
	NpcID  int32 // npc_cfg_id（区分魔力之源 60280 / 炼金釜 / 守护地…）
	Pos    Position
	HasPos bool
}

// ParseWorldMapFromEnterScene 从 0x0152 或 0x015c 取地图入口与已解锁区块。
func ParseWorldMapFromEnterScene(body []byte) (entries []WorldMapEntry, blocks []int32) {
	// 0x0152: self_info(11) / 0x015c: self_info(21)，两者都是 avatar(12) → world_map_info(19)
	wm := subMsg(subMsg(subMsg(body, 11), 12), 19)
	if wm == nil {
		wm = subMsg(subMsg(subMsg(body, 21), 12), 19)
	}
	if wm == nil {
		return nil, nil
	}
	// entries(1) -> WorldMapEntries{ entry_infos(1) repeated }
	scanFields(subMsg(wm, 1), func(num protowire.Number, typ protowire.Type, one []byte, _ uint64) {
		if num != 1 || typ != protowire.BytesType {
			return
		}
		if e, ok := parseWorldMapEntry(one); ok {
			entries = append(entries, e)
		}
	})
	// unlocked_world_map_block_cfg_ids(2) repeated int32
	scanFields(wm, func(num protowire.Number, typ protowire.Type, packed []byte, v uint64) {
		if num != 2 {
			return
		}
		if typ == protowire.VarintType {
			blocks = append(blocks, int32(v))
			return
		}
		if typ == protowire.BytesType {
			blocks = append(blocks, wirePackedVarints(packed)...)
		}
	})
	return entries, blocks
}

// parseWorldMapEntry 解一条 WorldMapEntry。
func parseWorldMapEntry(b []byte) (WorldMapEntry, bool) {
	var e WorldMapEntry
	got := false
	scanFields(b, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
		switch num {
		case 1: // entry_type
			if typ == protowire.VarintType {
				e.Type = int32(v)
				got = true
			}
		case 2: // entry_id
			if typ == protowire.VarintType {
				e.CfgID = int32(v)
			}
		case 8: // npc_entry_info
			if typ != protowire.BytesType {
				return
			}
			scanFields(val, func(n2 protowire.Number, t2 protowire.Type, v2 []byte, v3 uint64) {
				switch n2 {
				case 1: // world_map_cfg_id
					if t2 == protowire.VarintType {
						e.CfgID = int32(v3)
					}
				case 2: // world_map_npc_infos（repeated）—— 坐标在这一层
					if t2 != protowire.BytesType {
						return
					}
					scanFields(v2, func(n3 protowire.Number, t3 protowire.Type, v4 []byte, v5 uint64) {
						switch n3 {
						case 2: // npc_cfg_id
							if t3 == protowire.VarintType {
								e.NpcID = int32(v5)
							}
						case 4: // npc_pos
							if t3 == protowire.BytesType {
								if p, ok := parsePosition(v4); ok {
									e.Pos, e.HasPos = p, true
								}
							}
						}
					})
				}
			})
		}
	})
	return e, got
}

func wirePackedVarints(b []byte) []int32 {
	var out []int32
	rest := b
	for len(rest) > 0 {
		v, n := protowire.ConsumeVarint(rest)
		if n < 0 {
			break
		}
		out = append(out, int32(v))
		rest = rest[n:]
	}
	return out
}

// TeleportEntry 是一个可用的传送点。
type TeleportEntry struct {
	CfgID int32
	NpcID int32
	X, Y  int32
	Z     int32
}
