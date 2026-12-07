package main

// mode x ride 联合分布, 看飞行族在乘骑与非乘骑下的真实含义。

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

type rec struct {
	mode, ride int32
	sx, sy, sz int32
}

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
			r.sx, r.sy, r.sz = parsePos(sub)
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

var names = map[int32]string{
	0:  "NONE",
	1:  "GROUND_STATIC",
	2:  "GROUND_MOVE",
	3:  "GROUND_SPURT",
	4:  "FLY_UP",
	5:  "FLY_DOWN",
	6:  "FLY_GLIDING",
	7:  "FLY_STATIC",
	8:  "SWIM_MOVE",
	9:  "SWIM_SPURT",
	10: "SWIM_STATIC",
	11: "CLIMB_STATIC",
	12: "CLIMB_MOVE",
	13: "CLIMB_JUMP",
	14: "CLIMB_WATER_JUMP",
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	var all []rec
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
			r, c, h := decode(body[s:])
			if h && c > bc { best, bc, ok = r, c, true }
		}
		if ok { all = append(all, best) }
	}
	fmt.Println("总包:", len(all))
	fmt.Println()
	fmt.Println("mode 名称            ride  次数  z中位  总速中位  升/平/降")
	type key struct{ mode, ride int32 }
	type g struct{ n, up, flat, dn int; zs []int32; sp []float64 }
	m := map[key]*g{}
	for _, r := range all {
		k := key{r.mode, r.ride}
		b := m[k]
		if b == nil { b = &g{}; m[k] = b }
		b.n++
		b.zs = append(b.zs, r.sz)
		b.sp = append(b.sp, math.Sqrt(float64(r.sx)*float64(r.sx)+float64(r.sy)*float64(r.sy)+float64(r.sz)*float64(r.sz)))
		if r.sz > 30 { b.up++ } else if r.sz < -30 { b.dn++ } else { b.flat++ }
	}
	var arr []struct{ k key; v *g }
	for k, v := range m { arr = append(arr, struct{ k key; v *g }{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v.n > arr[j].v.n })
	for _, e := range arr {
		sort.Slice(e.v.zs, func(i, j int) bool { return e.v.zs[i] < e.v.zs[j] })
		sort.Float64s(e.v.sp)
		n := e.v.n
		nm := names[e.k.mode]
		if nm == "" { nm = "?" }
		fmt.Printf("%-4d %-16s %-4d %-5d %-6d %-9.0f %d/%d/%d\n",
			e.k.mode, nm, e.k.ride, n, e.v.zs[n/2], e.v.sp[n/2], e.v.up, e.v.flat, e.v.dn)
	}
}
