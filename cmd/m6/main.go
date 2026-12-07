package main

// 统计 0x0133 的 field 6 (move_mode) 分布, 确认游泳时客户端发什么值。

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
	dist := map[int64]int{}
	n := 0
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0133" {
			continue
		}
		n++
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		for len(body) > 0 && body[0] == 0 {
			body = body[1:]
		}
		rest := body
		for len(rest) > 0 {
			num, typ, k := protowire.ConsumeTag(rest)
			if k < 0 {
				break
			}
			rest = rest[k:]
			if num == 6 && typ == protowire.VarintType {
				v, m := protowire.ConsumeVarint(rest)
				if m >= 0 {
					dist[int64(v)]++
					rest = rest[m:]
					continue
				}
			}
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				break
			}
			rest = rest[m:]
		}
	}
	fmt.Printf("0x0133 总数: %d\n", n)
	fmt.Println("move_mode 分布:")
	for k, v := range dist {
		fmt.Printf("  f6=%d  %d 次\n", k, v)
	}
}
