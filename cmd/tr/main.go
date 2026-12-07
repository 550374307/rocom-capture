package main

// 追踪 9275247476029259941 在 dump 里的每次出现, 找出它的坐标更新通道。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	target := uint64(9275247476029259941)
	fmt.Println("扫描 0x0414 中 target id 的 act 类型分布")
	dist := map[int]int{}
	n := 0
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0414" {
			continue
		}
		n++
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		rest := body
		for len(rest) > 0 {
			num, typ, k := protowire.ConsumeTag(rest)
			if k < 0 || num != 1 {
				break
			}
			rest = rest[k:]
			if typ != protowire.BytesType {
				break
			}
			acts, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				break
			}
			are := acts
			for len(are) > 0 {
				n2, t2, k2 := protowire.ConsumeTag(are)
				if k2 < 0 {
					break
				}
				are = are[k2:]
				// 检查这个 act 的内容是否包含 target id
				var mm int
				if t2 == protowire.BytesType {
					sub, mmm := protowire.ConsumeBytes(are)
					mm = mmm
					// 快速检查子消息第一个 varint 是否等于 target
					if len(sub) > 0 {
						_, _, kk := protowire.ConsumeTag(sub)
						if kk > 0 {
							v, m4 := protowire.ConsumeVarint(sub[kk:])
							if m4 > 0 && v == target {
								dist[int(n2)]++
							}
						}
					}
				} else {
					mm = protowire.ConsumeFieldValue(n2, t2, are)
				}
				if mm < 0 {
					break
				}
				are = are[mm:]
			}
			rest = rest[m:]
		}
	}
	fmt.Printf("0x0414 总数 %d, target 命中的 act 分布:\n", n)
	for k, v := range dist {
		fmt.Printf("  act field %-4d %d 次\n", k, v)
	}
}
