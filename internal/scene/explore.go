package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 地名探索进度（二开）。
//
// 来源：0x015c ZONE_SCENE_TELEPORT_NOTIFY 的
//   world_map_info.layered_world_map_explore_info（repeated）
// 每行 {npc_id, belong_camp, got, total}。
//
// 用途：地图上按区域显示探索完成率。

// ExploreProgress 是一条地名进度。
type ExploreProgress struct {
	NPCID int64 // npc_id（统计项 id）
	Camp  int32 // belong_camp（地名/营地区划）
	Got   int32
	Total int32
}

// ParseExploreProgress 从传送通知 body 里解出探索进度列表。
//
// 做法：遍历所有嵌套的 BytesType 字段，凡是能解成
// 「3~4 个连续 varint，且 camp>0 且 total>0」的子消息，就当作一条进度。
// 这是在字段号未完全确认时的稳妥策略（宁可漏几条，不误报）。
func ParseExploreProgress(body []byte) []ExploreProgress {
	var out []ExploreProgress
	var walk func(b []byte, depth int)

	walk = func(b []byte, depth int) {
		if depth > 3 {
			return
		}
		rest := b
		for len(rest) > 0 {
			num, typ, n := protowire.ConsumeTag(rest)
			if n < 0 {
				return
			}
			rest = rest[n:]
			_ = num
			switch typ {
			case protowire.VarintType:
				_, m := protowire.ConsumeVarint(rest)
				if m < 0 {
					return
				}
				rest = rest[m:]
			case protowire.BytesType:
				sub, m := protowire.ConsumeBytes(rest)
				if m < 0 {
					return
				}
				rest = rest[m:]
				if e, ok := tryExplore(sub); ok {
					out = append(out, e)
				} else {
					walk(sub, depth+1)
				}
			case protowire.Fixed32Type:
				rest = rest[4:]
			case protowire.Fixed64Type:
				rest = rest[8:]
			default:
				return
			}
		}
	}
	walk(body, 0)
	return out
}

// tryExplore 尝试把一个子消息解成进度记录。
func tryExplore(b []byte) (ExploreProgress, bool) {
	var e ExploreProgress
	var vals []uint64
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 || typ != protowire.VarintType {
			return ExploreProgress{}, false
		}
		rest = rest[n:]
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			return ExploreProgress{}, false
		}
		rest = rest[m:]
		if num > 8 {
			return ExploreProgress{}, false
		}
		vals = append(vals, v)
	}
	// 需要 4 个值：npc_id, camp, got, total
	if len(vals) != 4 {
		return ExploreProgress{}, false
	}
	e.NPCID = int64(vals[0])
	e.Camp = int32(vals[1])
	e.Got = int32(vals[2])
	e.Total = int32(vals[3])
	if e.Camp <= 0 || e.Total <= 0 || e.Total > 1000 {
		return ExploreProgress{}, false
	}
	return e, true
}
