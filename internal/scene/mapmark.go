package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 地图自定义标记（二开新增）。
//
// 协议：0x0276 ZONE_MAP_MARK_OPERATE_REQ（c2s，玩家操作）/
//       0x0277 ZONE_MAP_MARK_OPERATE_RSP（s2c，带回 mark_entry）
//
// 结构（WorldMapEntry_Mark）：
//   1 mark_id        5 varint
//   2 type           14 enum
//   3 world_map_cfg_id 5
//   4 name           9 string
//   5 is_track       8 bool（是否正在追踪这个点）
//   6 pos            11 Position（x/y/z 厘米）
//   7 layer_id       5
//   8 scene_id       5
//   9 scene_res_id   5
//
// 用途：玩家在地图上标了点（如「143 米外的矿」），抓包能拿到它的世界坐标，
// 自动跑图就能直接把玩家标记当作目标点，不必自己在界面里点。

// MapMark 是一个地图标记。
type MapMark struct {
	MarkID     int64    // mark_id
	Type       int32    // 标记类型（图标）
	Name       string   // 玩家起的名字
	IsTrack    bool     // 是否正在追踪
	Pos        Position // 世界坐标（厘米）
	LayerID    int32
	SceneID    int32
	SceneResID int32
}

// ParseMapMark 从 0x0277 的 AppBody 解析 mark_entry（field 2）。
// 也兼容 0x0276 的请求体（pos 在 field 6，没有 mark_entry 包一层）。
func ParseMapMark(body []byte) (*MapMark, bool) {
	// 优先按 Rsp（mark_entry 在最外层 field 2）
	if sub := subMsg(body, 2); sub != nil {
		if mk, ok := parseMarkEntry(sub); ok {
			return mk, true
		}
	}
	// 退化为 Req：字段直接在最外层。
	//
	// 注意运算符优先级：&& 高于 ||，写成
	//   ok && mk.Pos.X != 0 || mk.Pos.Y != 0
	// 会被解析成 (ok && mk.Pos.X != 0) || (mk.Pos.Y != 0) ——
	// 当 ok 为 false 时 mk 是 nil，右侧仍会求值 mk.Pos.Y，直接空指针 panic。
	// parseMarkEntry 在 !found 或坐标全零时正是返回 (nil, false)，
	// 所以任意一条「顶层 field 2 存在但解不出 mark」的 0x0277 回包都能触发。
	// pipeline 没有 recover，会带走整个抓包进程。必须加括号。
	if mk, ok := parseMarkEntry(body); ok && (mk.Pos.X != 0 || mk.Pos.Y != 0) {
		return mk, true
	}
	return nil, false
}

func parseMarkEntry(b []byte) (*MapMark, bool) {
	var mk MapMark
	found := false

	scanFields(b, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
		switch num {
		case 1: // mark_id
			if typ == protowire.VarintType {
				mk.MarkID = int64(v)
				found = true
			}
		case 2: // type
			if typ == protowire.VarintType {
				mk.Type = int32(v)
			}
		case 4: // name
			if typ == protowire.BytesType {
				mk.Name = string(val)
			}
		case 5: // is_track
			if typ == protowire.VarintType {
				mk.IsTrack = v != 0
			}
		case 6: // pos (Position)
			if typ == protowire.BytesType {
				if pos, ok := parsePosition(val); ok {
					mk.Pos = pos
				}
			}
		case 7:
			if typ == protowire.VarintType {
				mk.LayerID = int32(v)
			}
		case 8:
			if typ == protowire.VarintType {
				mk.SceneID = int32(v)
			}
		case 9:
			if typ == protowire.VarintType {
				mk.SceneResID = int32(v)
			}
		}
	})
	if !found || (mk.Pos.X == 0 && mk.Pos.Y == 0) {
		return nil, false
	}
	return &mk, true
}
