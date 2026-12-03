package scene

import "google.golang.org/protobuf/encoding/protowire"

// DumpPath 沿指定字段路径下钻，打印每一层的字段结构。
//
// 用法示例：DumpPath(body, []int{21, 12, 19})
// 输出形如：
//   L0 1:varint 2:varint ... 21:bytes(43282)
//   L1 1:bytes(30) 2:bytes(120) ...
//   L2 ...
func DumpPath(body []byte, path []int) []string {
	out := []string{"L0 " + DumpTopFields(body)}
	cur := body
	for i, want := range path {
		next := subMsg(cur, protowire.Number(want))
		if next == nil {
			out = append(out, "L"+itoa(i+1)+" <field "+itoa(want)+" 不存在或不是 bytes>")
			return out
		}
		out = append(out, "L"+itoa(i+1)+" (field "+itoa(want)+") "+DumpTopFields(next))
		cur = next
	}
	return out
}
