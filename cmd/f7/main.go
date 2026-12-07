package main

// 交叉验证: f7 x f6 x z速度, 确认 f7=8 是否就是飞行。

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
	hasSpeed   bool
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

func parse(b []byte) (rec, int, bool) {
	var r rec
	rest := b
	consumed := 0
	ok := false
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		if n < 1 || n > 20 { break }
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
				r.hasSpeed = true
				ok = true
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
	return r, consumed, ok
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	type key struct{ f6, f7 int32 }
	type g struct{ n, up, flat, dn int; szs []int32; sps []float64 }
	m := map[key]*g{}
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
			r, c, o := parse(body[s:])
			if o && c > bc { best, bc, ok = r, c, true }
		}
		if !ok { continue }
		total++
		k := key{best.f6, best.f7}
		gg := m[k]
		if gg == nil { gg = &g{}; m[k] = gg }
		gg.n++
		gg.szs = append(gg.szs, best.sz)
		gg.sps = append(gg.sps, math.Sqrt(float64(best.sx)*float64(best.sx)+float64(best.sy)*float64(best.sy)+float64(best.sz)*float64(best.sz)))
		if best.sz > 30 { gg.up++ } else if best.sz < -30 { gg.dn++ } else { gg.flat++ }
	}
	fmt.Println("总包:", total)
	fmt.Println()
	fmt.Println("f6  f7   次数  z中位  总速中位  升/平/降")
	type kv struct{ k key; v *g }
	var arr []kv
	for k, v := range m { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v.n > arr[j].v.n })
	for _, e := range arr {
		sort.Slice(e.v.szs, func(i, j int) bool { return e.v.szs[i] < e.v.szs[j] })
		sort.Float64s(e.v.sps)
		n := e.v.n
		fmt.Printf("%-3d %-4d %-5d %-6d %-9.0f %d/%d/%d\n",
			e.k.f6, e.k.f7, n, e.v.szs[n/2], e.v.sps[n/2], e.v.up, e.v.flat, e.v.dn)
	}
}
