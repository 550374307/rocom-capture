package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 地名探索进度（二开）。
//
// 来源：0x015c ZONE_SCENE_TELEPORT_NOTIFY 的
//   world_map_info.layered_world_map_explore_info
// 结构与进场景包 0x0152 完全相同（见 star.go ParseZoneProgress）：
//   explore_infos(1) repeated = { npc_id(1), belong_camp(2), explore_num(3), total_num(4) }
//
// 关键：**必须按字段号严格解析**，不能用「连续 varint」启发式——
// 那样会把任意二进制子串误判成记录，解出 camp=1120160308 这类垃圾值，
// 把 worldmap_explore 表写坏（已踩过）。

// ExploreProgress 是一条地名进度。
type ExploreProgress struct {
	NPCID int32
	Camp  int32
	Got   int32
	Total int32
}

// ParseExploreFromTeleport 从 0x015c 取探索进度。
//
// 传送通知里 world_map_info 的位置需要探测：先在顶层找能解出
// 「explore 列表」的子消息，再按严格字段号取。
func ParseExploreFromTeleport(body []byte) []ExploreProgress {
	// 尝试几种已知嵌套深度（0x015c 的 world_map_info 可能直接在顶层或 self_info 下）
	cands := [][]byte{
		// 0x0152: self_info(11) -> avatar(12) -> world_map_info(19)
		subMsg(subMsg(subMsg(body, 11), 12), 19),
		// 0x015c: self_info(21) -> avatar(12) -> world_map_info(19)
		subMsg(subMsg(subMsg(body, 21), 12), 19),
		subMsg(subMsg(body, 11), 19),
		subMsg(body, 19),
		// 注意：**不要**加 body 这个候选。
		// 文件头已经警告过"不能用启发式扫描"，拿整包去 subMsg(body,19) 找任意 field 19
		// 再当 explore 列表解，正是历史事故（解出 camp=1120160308 写坏表）的同类风险面。
		// 现在能挡住只靠 pipeline 侧的 CampName/ExploreTypeName 白名单，
		// 那是"事后过滤"不是"结构保证"，配置表一改就可能放行脏数据。
	}
	for _, wm := range cands {
		if wm == nil {
			continue
		}
		if out := parseExploreList(subMsg(wm, 4)); len(out) > 0 {
			return out
		}
	}
	return nil
}

// parseExploreList 严格解析 explore_infos 列表。
func parseExploreList(b []byte) []ExploreProgress {
	if b == nil {
		return nil
	}
	var out []ExploreProgress
	scanFields(b, func(num protowire.Number, typ protowire.Type, one []byte, _ uint64) {
		if num != 1 || typ != protowire.BytesType {
			return
		}
		var p ExploreProgress
		scanFields(one, func(n protowire.Number, t protowire.Type, _ []byte, v uint64) {
			if t != protowire.VarintType {
				return
			}
			switch n {
			case 1:
				p.NPCID = int32(v)
			case 2:
				p.Camp = int32(v)
			case 3:
				p.Got = int32(v)
			case 4:
				p.Total = int32(v)
			}
		})
		// 严格合理性检查：营地 id 在万级，总数不会超万
		if p.Camp > 1000 && p.Camp < 10000000 && p.Total >= 0 && p.Total <= 10000 && p.NPCID > 0 && p.NPCID < 100000000 {
			out = append(out, p)
		}
	})
	return out
}
