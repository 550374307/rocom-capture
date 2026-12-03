package scene

// CollectTeleports 从入口列表里挑出「Npc 类型且有坐标」的条目。
func CollectTeleports(entries []WorldMapEntry) []TeleportEntry {
	var out []TeleportEntry
	seen := map[int32]bool{}
	for _, e := range entries {
		if e.Type != 4 || !e.HasPos || e.CfgID == 0 {
			continue
		}
		if seen[e.CfgID] {
			continue
		}
		seen[e.CfgID] = true
		out = append(out, TeleportEntry{
			CfgID: e.CfgID, NpcID: e.NpcID,
			X: e.Pos.X, Y: e.Pos.Y, Z: e.Pos.Z,
		})
	}
	return out
}
