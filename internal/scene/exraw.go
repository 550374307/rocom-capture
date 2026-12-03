package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// DumpExploreFields 原样导出 0x0152 里 explore_info 的所有 varint 字段（诊断用）。
//
// 不假设字段语义，只按出现顺序把每个 varint 记下来，
// 用于确认「精灵踪迹」等类型的真实 npc_id 编码。
func DumpExploreFields(body []byte) [][4]int64 {
	wm := subMsg(subMsg(subMsg(body, 11), 12), 19)
	if wm == nil {
		return nil
	}
	var out [][4]int64
	scanFields(subMsg(wm, 4), func(num protowire.Number, typ protowire.Type, one []byte, _ uint64) {
		if num != 1 || typ != protowire.BytesType {
			return
		}
		var vals []int64
		scanFields(one, func(n protowire.Number, t protowire.Type, _ []byte, v uint64) {
			if t == protowire.VarintType {
				vals = append(vals, int64(v))
			}
		})
		var row [4]int64
		for i := 0; i < len(vals) && i < 4; i++ {
			row[i] = vals[i]
		}
		out = append(out, row)
	})
	return out
}
