package main

// 复刻新判据(含 f7 与 z), 逐包分类, 输出分布与时间线。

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

type rec struct {
	f6, f7, f8 int32
	sx, sy, sz int32
	ok         bool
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

func parse(b []byte) (rec, int) {
	var r rec
	rest := b
	consumed := 0
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		if n < 1 || n > 21 { break }
		next := rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { break }
			switch n {
			case 6: r.f6 = int32(v)
			case 7: r.f7 = int32(v)
			case 8: r.f8 = int32(v)
			}
			next = next[m:]
		} else if typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 { break }
			if n == 4 {
				r.sx, r.sy, r.sz = parsePos(sub)
				r.ok = true
			}
			next = next[m:]
		} else {
			m := protowire.ConsumeFieldValue(n, typ, next)
			if m < 0 { break }
			next = next[m:]
		}
		consumed += len(rest) - len(next)
		rest = next
	}
	return r, consumed
}

// 新判据
func classify(mode, cm int32, speedZ, speedX, speedY float64, riding bool) string {
	zSpd := speedZ
	horiz := math.Hypot(speedX, speedY)
	mm := mode
	staticByMode := mm == 1 || mm == 9 || mm == 0
	movingBySpeed := math.Sqrt(horiz*horiz+zSpd*zSpd) > 30
	flySub := ""
	eff := mm
	switch {
	case riding:
		if staticByMode && movingBySpeed { eff = 2 }
	case mm == 6 || mm == 4 || mm == 5 || mm == 7:
		eff = mm
		switch {
		case zSpd > 200:  flySub = "飞行·急速上升"
		case zSpd < -200: flySub = "飞行·急速下坠"
		case cm == 6:     flySub = "飞行·下坠"
		case zSpd > 30:   flySub = "飞行·上升"
		case zSpd < -30:  flySub = "飞行·下降"
		case horiz > 200: flySub = "飞行·滑翔"
		default:          flySub = "飞行·悬停"
		}
	case mm == 3:
		eff = 3
		if zSpd < -200 { flySub = "坠落" }
	case mm >= 11 && mm <= 14:
		eff = mm
	case mm >= 8 && mm <= 10:
		eff = mm
	default:
		switch {
		case !movingBySpeed: eff = 1
		case horiz <= 250:   eff = 2
		case horiz <= 530:   eff = 100
		default:             eff = 3
		}
	}
	if flySub != "" {
		if riding { return "乘骑·" + flySub }
		return flySub
	}
	if riding {
		switch eff {
		case 3: return "乘骑·冲刺"
		case 100: return "乘骑·奔跑"
		default: return "乘骑"
		}
	}
	switch eff {
	case 1: return "静止"
	case 2: return "步行"
	case 3: return "冲刺"
	case 100: return "跑步"
	case 8, 9, 10: return "游泳"
	case 11, 12, 13, 14: return "攀爬"
	}
	return fmt.Sprintf("mode=%d", eff)
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	counts := map[string]int{}
	total := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0133" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		var best rec
		bc := -1
		ok := false
		for s := 0; s <= len(body) && s <= 16; s++ {
			r, c := parse(body[s:])
			if r.ok && c > bc { best, bc, ok = r, c, true }
		}
		if !ok { continue }
		total++
		lbl := classify(best.f6, best.f7, float64(best.sz), float64(best.sx), float64(best.sy), false)
		counts[lbl]++
	}
	fmt.Println("总包:", total)
	fmt.Println()
	fmt.Println("=== 新判据分类 ===")
	type kv struct{ k string; v int }
	var arr []kv
	for k, v := range counts { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for _, e := range arr {
		fmt.Printf("  %-16s %5d  (%.1f%%)\n", e.k, e.v, float64(e.v)*100/float64(total))
	}
}
