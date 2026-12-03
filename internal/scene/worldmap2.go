package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 世界地图入口（二开）——传送网络的真正数据源。
//
// 之前误以为走 0x01df(ZONE_SCENE_WORLD_MAP_ENTRY_INFO_INCR_NTY)，
// 实测 6 次传送全程 0x01df 一次都没出现。真正的来源是：
//
//	0x0152 ZoneEnterSceneRsp 的
//	  self_info(11) → avatar(12) → world_map_info(19) = ActorInfo_WorldMap
//
// ActorInfo_WorldMap 结构：
//	 1 entries                            WorldMapEntries  ← 全部地图入口
//	 2 unlocked_world_map_block_cfg_ids[]                  ← 已解锁区块
//	 3 main_scene_pt                                       ← 主场景点
//	 4 layered_world_map_explore_info                      ← 探索进度（已在用）
//	 5 send_in_batches / 6 total_entry_batches             ← 分页标记
//
// entries 里每条 WorldMapEntry：
//	 1 entry_type  1=MySelf 2=BText 4=Npc 8=Area 16=SceneEvent 32=Mark
//	 8 npc_entry_info -> WorldMapEntry_Npc
//	     1 world_map_cfg_id
//	     4 pos (x/y/z 厘米)         ★ 传送点坐标就在这
//	     5 add_npc_logic_id         非 0 = 已解锁
//	     6 remove_npc_logic_id      非 0 = 已排除
//	 9 area_entry_info -> { 1 world_map_cfg_id, 2 have_explored }
//
// 这是**打开地图/进场景就全量下发**的，不需要单独请求。

// WorldMapEntry 是一条地图入口。
type WorldMapEntry struct {
	Type     int32 // 1 Myself / 2 BText / 4 Npc / 8 Area / 16 SceneEvent / 32 Mark
	CfgID    int32
	Pos      Position
	HasPos   bool
	Unlocked bool // add_npc_logic_id != 0 且 remove_npc_logic_id == 0
	Explored bool
	NpcCount int
}

// ParseWorldMapFromEnterScene 从 0x0152 的 body 取 entries 与已解锁区块。
//
// 复用 ParseZoneProgress 已确认的那条路径：self_info(11)→avatar(12)→world_map_info(19)。
func ParseWorldMapFromEnterScene(body []byte) (entries []WorldMapEntry, blocks []int32) {
	wm := subMsg(subMsg(subMsg(body, 11), 12), 19)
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
			addLogic, rmLogic := uint64(0), uint64(0)
			scanFields(val, func(n2 protowire.Number, t2 protowire.Type, v2 []byte, v3 uint64) {
				switch n2 {
				case 1: // world_map_cfg_id
					if t2 == protowire.VarintType {
						e.CfgID = int32(v3)
					}
				case 2: // world_map_npc_infos 重复
					if t2 == protowire.BytesType {
						e.NpcCount++
					}
				case 4: // pos
					if t2 == protowire.BytesType {
						if p, ok := parsePosition(v2); ok {
							e.Pos, e.HasPos = p, true
						}
					}
				case 5:
					if t2 == protowire.VarintType {
						addLogic = v3
					}
				case 6:
					if t2 == protowire.VarintType {
						rmLogic = v3
					}
				}
			})
			e.Unlocked = addLogic != 0 && rmLogic == 0
		case 9: // area_entry_info
			if typ != protowire.BytesType {
				return
			}
			scanFields(val, func(n2 protowire.Number, t2 protowire.Type, _ []byte, v3 uint64) {
				if n2 == 1 && t2 == protowire.VarintType {
					e.CfgID = int32(v3)
				}
				if n2 == 2 && t2 == protowire.VarintType {
					e.Explored = v3 != 0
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
	CfgID    int32
	X, Y, Z  int32
	LayerID  int32
	Unlocked bool
}
