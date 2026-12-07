package main

// 用新判据逐包分类, 输出各 (mode,ride,speed) 组合被判成什么。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

var wire = map[protowire.Number]protowire.Type{
	1: protowire.VarintType, 2: protowire.BytesType, 3: protowire.BytesType,
	4: protowire.BytesType, 5: protowire.BytesType, 6: protowire.VarintType,
	7: protowire.VarintType, 8: protowire.VarintType, 12: protowire.BytesType,
	14: protowire.VarintType, 15: protowire.BytesType, 17: protowire.VarintType,
	18: protowire.VarintType, 19: protowire.BytesType, 20: protowire.VarintType,
}

func parsePos(b []byte) (x, y, z int32) {
	rest := b
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { return }
		rest = rest[k:]
		if typ != protowire.VarintType {
			m := protowire.ConsumeFieldValue(n, typ, rest)
			if m < 0 { return }
			rest = rest[m:]
			continue
		}
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 { return }
		switch n { case 1: x = int32(v); case 2: y = int32(v); case 3: z = int32(v) }
		rest = rest[m:]
	}
	return
}

type rec struct{ mode, ride int32; spd float64 }

func decode(b []byte) (rec, int, bool) {
	var r rec
	rest := b
	consumed := 0
	has := false
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		want, known := wire[n]
		if !known || want != typ { break }
		next := rest[k:]
		switch n {
		case 4:
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 { return r, consumed, has }
			x, y, z := parsePos(sub)
			r.spd = math.Sqrt(float64(x)*float64(x) + float64(y)*float64(y) + float64(z)*float64(z))
			has = true
			next = next[m:]
		case 6:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.mode = int32(v)
			next = next[m:]
		case 18:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.ride = int32(v)
			next = next[m:]
		default:
			m := protowire.ConsumeFieldValue(n, typ, next)
			if m < 0 { return r, consumed, has }
			next = next[m:]
		}
		consumed += len(rest) - len(next)
		rest = next
	}
	return r, consumed, has
}

// 复刻新判据
func classify(mode int32, riding bool, spd float64) (int32, string) {
	staticByMode := mode == 1 || mode == 9 || mode == 0
	moving := spd > 30
	eff := mode
	switch {
	case riding:
		if staticByMode && moving { eff = 2 }
	case mode == 3:
		eff = 3
	case mode == 6 || mode == 7 || mode == 8 || mode == 9:
		if mode == 9 && moving { eff = 8 }
	case mode >= 16 && mode <= 19:
		eff = mode
	case mode >= 11 && mode <= 13:
		eff = mode
	default:
		switch {
		case !moving: eff = 1
		case spd <= 250: eff = 2
		case spd <= 530: eff = 5
		default: eff = 3
		}
	}
	label := ""
	if riding {
		switch eff {
		case 6, 7, 8, 9: label = "乘骑·飞行"
		case 11, 12, 13: label = "乘骑·游泳"
		case 16, 17, 18, 19: label = "乘骑·攀爬"
		case 3: label = "乘骑·冲刺"
		case 5: label = "乘骑·奔跑"
		default: label = "乘骑"
		}
	} else {
		switch eff {
		case 1: label = "静止"
		case 2: label = "步行"
		case 3: label = "冲刺"
		case 5: label = "跑步"
		case 6, 7, 8, 9: label = "飞行"
		case 11, 12, 13: label = "游泳"
		case 16, 17, 18, 19: label = "攀爬"
		default: label = "未知"
		}
	}
	return eff, label
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	counts := map[string]int{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	total := 0
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0133" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		var best rec
		bc := -1
		ok := false
		for s := 0; s <= len(body) && s <= 16; s++ {
			r, c, h := decode(body[s:])
			if h && c > bc { best, bc, ok = r, c, true }
		}
		if !ok { continue }
		total++
		_, label := classify(best.mode, best.ride == 1, best.spd)
		counts[label]++
	}
	fmt.Println("总包:", total)
	fmt.Println()
	fmt.Println("=== 新判据的分类分布 ===")
	type kv struct{ k string; v int }
	var arr []kv
	for k, v := range counts { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for _, e := range arr {
		fmt.Printf("  %-12s %5d  (%.1f%%)\n", e.k, e.v, float64(e.v)*100/float64(total))
	}
}
