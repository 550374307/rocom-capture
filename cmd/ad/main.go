package main

// 统计 0x0414 包内 acts 子消息的字段号分布, 找出除 actor_enter(1) 外的移动更新 act。

import (
	"sort"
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
		// body.field1 = acts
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
			// acts 里的字段
			are := acts
			for len(are) > 0 {
				n2, t2, k2 := protowire.ConsumeTag(are)
				if k2 < 0 {
					break
				}
				are = are[k2:]
				dist[int(n2)]++
				mm := protowire.ConsumeFieldValue(n2, t2, are)
				if mm < 0 {
					break
				}
				are = are[mm:]
			}
			rest = rest[m:]
		}
		if n > 4000 {
			break
		}
	}
	fmt.Printf("扫描 %d 个 0x0414 包\n", n)
	fmt.Println("acts 字段号分布:")
	type kv struct {
		k int
		v int
	}
	var arr []kv
	for k, v := range dist {
		arr = append(arr, kv{k, v})
	}
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for _, e := range arr {
		fmt.Printf("  field %-4d %d 次\n", e.k, e.v)
	}
}
