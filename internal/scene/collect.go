package scene

// CollectTeleports 从入口列表里挑出「有坐标且已解锁」的 NPC 条目。
//
// 只有 Npc 类型（entry_type=4）带 pos；Unlocked 由 add/remove_npc_logic_id 判定。
func CollectTeleports(entries []WorldMapEntry) []TeleportEntry {
	var out []TeleportEntry
	seen := map[int32]bool{}
	for _, e := range entries {
		if e.Type != 4 || !e.HasPos {
			continue
		}
		if seen[e.CfgID] {
			continue
		}
		seen[e.CfgID] = true
		out = append(out, TeleportEntry{
			CfgID:    e.CfgID,
			X:        e.Pos.X,
			Y:        e.Pos.Y,
			Z:        e.Pos.Z,
			Unlocked: e.Unlocked,
		})
	}
	return out
}
