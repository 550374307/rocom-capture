package main

// 验证 parsePosition 能解 ctrl_rot 的 7 字节样本 (0,83,3128)。

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
)

func parsePosition(b []byte) (x, y, z int32, ok bool) {
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 || typ != protowire.VarintType || num < 1 || num > 3 {
			return
		}
		rest = rest[n:]
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			return
		}
		switch num {
		case 1:
			x = int32(v)
		case 2:
			y = int32(v)
		case 3:
			z = int32(v)
			ok = true
		}
		rest = rest[m:]
	}
	return
}

func main() {
	// 构造 (0, 83, 3128)
	var b []byte
	b = protowire.AppendTag(b, 1, protowire.VarintType)
	b = protowire.AppendVarint(b, 0)
	b = protowire.AppendTag(b, 2, protowire.VarintType)
	b = protowire.AppendVarint(b, 83)
	b = protowire.AppendTag(b, 3, protowire.VarintType)
	b = protowire.AppendVarint(b, 3128)
	fmt.Printf("样本 bytes: %x\n", b)
	x, y, z, ok := parsePosition(b)
	fmt.Printf("解析: x=%d y=%d z=%d ok=%v\n", x, y, z, ok)
}
