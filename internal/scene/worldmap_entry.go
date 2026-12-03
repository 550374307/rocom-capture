package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 世界地图入口（二开）：抓玩家打开地图时服务器下发的完整入口列表。
//
// 协议：
//   0x01df ZONE_SCENE_WORLD_MAP_ENTRY_INFO_INCR_NTY   服务端下发入口增量
//     entries -> WorldMapEntry[]  每条的 entry_type 区分类型：
//       1 MySelf / 2 BText / 4 Npc / 8 Area / 16 SceneEvent / 32 Mark
//     Npc 条目（WorldMapEntry_Npc）：
//       world_map_cfg_id       地图配置 id
//       world_map_npc_infos[]  该入口下的 NPC 明细
//       pos                    Position（x/y/z 厘米）★ 坐标在这
//       add_npc_logic_id       进入条件 id（非 0 表示已解锁）
//       remove_npc_logic_id    移除条件 id（非 0 表示已排除）
//     Area 条目：
//       world_map_cfg_id + have_explored（是否已探索）
//
// 用途：建立**传送网络**。玩家打开一次地图，就能拿到全部已解锁的
// 魔力之源/炼金釜/守护地坐标，用于「先传送到最近的点，再走过去采集」。

// WorldMapEntry 是一条地图入口。
type WorldMapEntry struct {
	Type    int32    // 1 Myself / 2 BText / 4 Npc / 8 Area / 16 SceneEvent / 32 Mark
	CfgID   int32    // world_map_cfg_id
	Pos     Position // 坐标（Npc 条目才有）
	HasPos  bool
	Unlocked bool    // add_npc_logic_id != 0 且 remove_npc_logic_id == 0
	Explored bool    // Area 条目的 have_explored
	NpcCount int     // world_map_npc_infos 数量
}

// ParseWorldMapEntries 解析 0x01df 的 AppBody。
func ParseWorldMapEntries(body []byte) []WorldMapEntry {
	var out []WorldMapEntry

	// 外层：entries (field 3) -> WorldMapEntries{ entry_infos(1) repeated }
	scanFields(body, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
		if num != 3 || typ != protowire.BytesType {
			return
		}
		// 解 WorldMapEntries
		scanFields(val, func(n2 protowire.Number, t2 protowire.Type, v2 []byte, _ uint64) {
			if n2 != 1 || t2 != protowire.BytesType {
				return
			}
			if e, ok := parseWorldMapEntry(v2); ok {
				out = append(out, e)
			}
		})
	})
	return out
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
				case 2: // world_map_npc_infos (repeated)
					if t2 == protowire.BytesType {
						e.NpcCount++
					}
				case 4: // pos
					if t2 == protowire.BytesType {
						if p, ok := parsePosition(v2); ok {
							e.Pos = p
							e.HasPos = true
						}
					}
				case 5: // add_npc_logic_id
					if t2 == protowire.VarintType && v3 != 0 {
						e.Unlocked = true
					}
				case 6: // remove_npc_logic_id
					if t2 == protowire.VarintType && v3 != 0 {
						e.Unlocked = false
					}
				}
			})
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

// TeleportEntry 是一个可用的传送点。
type TeleportEntry struct {
	CfgID int32
	X, Y  int32 // 世界坐标（厘米）
	Z     int32
}

// CollectTeleports 从入口列表里挑出「有坐标且已解锁」的 Npc 条目。
func CollectTeleports(entries []WorldMapEntry) []TeleportEntry {
	var out []TeleportEntry
	seen := map[int32]bool{}
	for _, e := range entries {
		if e.Type != 4 || !e.HasPos || !e.Unlocked { // 4 = Npc
			continue
		}
		if seen[e.CfgID] {
			continue
		}
		seen[e.CfgID] = true
		out = append(out, TeleportEntry{
			CfgID: e.CfgID,
			X:     e.Pos.X, Y: e.Pos.Y, Z: e.Pos.Z,
		})
	}
	return out
}
