package main

// 统计: 每个包里 f6 出现次数、各 f6 值、f7 值, 找出重复字段的规律。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

type info struct {
	f6s   []int32
	f7    int32
	f8    int32
	f18   int32
	hasF7 bool
}

func parseAll(b []byte) info {
	var r info
	rest := b
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		rest = rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 { break }
			switch n {
			case 6:
				r.f6s = append(r.f6s, int32(v))
			case 7:
				r.f7 = int32(v)
				r.hasF7 = true
			case 8:
				r.f8 = int32(v)
			case 18:
				r.f18 = int32(v)
			}
			rest = rest[m:]
			continue
		}
		m := protowire.ConsumeFieldValue(n, typ, rest)
		if m < 0 { break }
		rest = rest[m:]
	}
	return r
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	// key: f6 出现次数 + 值组合 -> 样本数
	dup := map[int]int{}
	f7dist := map[int32]int{}
	combo := map[string]int{}
	total := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0133" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		// 多起点: 找有 f6 且 consumed 最大
		var best info
		bc := -1
		for s := 0; s <= len(body) && s <= 16; s++ {
			r := parseAll(body[s:])
			if len(r.f6s) > 0 {
				c := len(body) - s
				if c > bc { best, bc = r, c }
			}
		}
		if bc < 0 { continue }
		total++
		dup[len(best.f6s)]++
		if best.hasF7 { f7dist[best.f7]++ }
		key := fmt.Sprintf("f6count=%d", len(best.f6s))
		if len(best.f6s) >= 2 {
			key += fmt.Sprintf(" f6=[%d,%d]", best.f6s[0], best.f6s[1])
		}
		combo[key]++
	}
	fmt.Println("总包:", total)
	fmt.Println()
	fmt.Println("=== f6 出现次数分布 ===")
	var ks []int
	for k := range dup { ks = append(ks, k) }
	sort.Ints(ks)
	for _, k := range ks { fmt.Printf("  f6 出现 %d 次: %d 包\n", k, dup[k]) }
	fmt.Println()
	fmt.Println("=== f6 重复时的值组合(top 12) ===")
	type kv struct{ k string; v int }
	var arr []kv
	for k, v := range combo { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for i, e := range arr {
		if i >= 12 { break }
		fmt.Printf("  %-28s %d\n", e.k, e.v)
	}
	fmt.Println()
	fmt.Println("=== f7(custom_mode) 分布 ===")
	var k7 []int32
	for k := range f7dist { k7 = append(k7, k) }
	sort.Slice(k7, func(i, j int) bool { return f7dist[k7[i]] > f7dist[k7[j]] })
	for _, k := range k7 { fmt.Printf("  f7=%-3d %d\n", k, f7dist[k]) }
}
