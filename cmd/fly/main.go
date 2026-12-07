package main

// 分析 mode 6/7/8/9(飞行族) 的分布与 z 轴速度, 判断能否区分上升/下降/滑翔/坠落。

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
	mode, ride, mate int32
	sx, sy, sz       int32
	hasSpeed         bool
	customMode       int32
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
			r.hasSpeed = true
			has = true
			next = next[m:]
		case 6:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.mode = int32(v)
			next = next[m:]
		case 7:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.customMode = int32(v)
			next = next[m:]
		case 18:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.ride = int32(v)
			next = next[m:]
		case 20:
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { return r, consumed, has }
			r.mate = int32(v)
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

	// 1) 全 mode 分布
	fmt.Println()
	fmt.Println("=== 全部 mode 分布 ===")
	mc := map[int32]int{}
	for _, r := range all { mc[r.mode]++ }
	var mk []int32
	for k := range mc { mk = append(mk, k) }
	sort.Slice(mk, func(i, j int) bool { return mc[mk[i]] > mc[mk[j]] })
	for _, k := range mk {
		fmt.Printf("  mode=%-2d %5d\n", k, mc[k])
	}

	// 2) 飞行族(6/7/8/9) 的 z 速度分布
	fmt.Println()
	fmt.Println("=== 飞行族(mode 6/7/8/9)的 z 轴速度 ===")
	for _, m := range []int32{6, 7, 8, 9} {
		var zs []int32
		for _, r := range all {
			if r.mode == m { zs = append(zs, r.sz) }
		}
		if len(zs) == 0 {
			fmt.Printf("  mode=%d  出现 0 次\n", m)
			continue
		}
		sort.Slice(zs, func(i, j int) bool { return zs[i] < zs[j] })
		n := len(zs)
		fmt.Printf("  mode=%d  %5d 次  z: min=%-6d 中位=%-6d max=%-6d\n", m, n, zs[0], zs[n/2], zs[n-1])
	}

	// 3) 按 z 正负细分飞行族
	fmt.Println()
	fmt.Println("=== 飞行族按 z 正负/大小细分 ===")
	type kk struct{ mode int32; up, flat, down, fastDown int }
	km := map[int32]*kk{}
	for _, r := range all {
		if r.mode < 6 || r.mode > 9 { continue }
		k := km[r.mode]
		if k == nil { k = &kk{mode: r.mode}; km[r.mode] = k }
		switch {
		case r.sz > 50:  k.up++
		case r.sz < -50: k.down++
		default:         k.flat++
		}
		if r.sz < -800 { k.fastDown++ }
	}
	var ks []*kk
	for _, v := range km { ks = append(ks, v) }
	sort.Slice(ks, func(i, j int) bool { return ks[i].mode < ks[j].mode })
	fmt.Println("  mode  上升(z>50)  平飞  下降(z<-50)  急降(z<-800)")
	for _, k := range ks {
		fmt.Printf("  %-4d  %-10d %-5d %-12d %d\n", k.mode, k.up, k.flat, k.down, k.fastDown)
	}

	// 4) custom_mode(field 7) 分布
	fmt.Println()
	fmt.Println("=== custom_mode(field 7) 分布 ===")
	cc := map[int32]int{}
	for _, r := range all { cc[r.customMode]++ }
	var ck []int32
	for k := range cc { ck = append(ck, k) }
	sort.Slice(ck, func(i, j int) bool { return cc[ck[i]] > cc[ck[j]] })
	for _, k := range ck {
		fmt.Printf("  custom_mode=%-3d %5d\n", k, cc[k])
		sum := 0.0
		cnt := 0
		for _, r := range all {
			if r.customMode == k {
				sum += math.Hypot(math.Hypot(float64(r.sx), float64(r.sy)), float64(r.sz))
				cnt++
			}
		}
		if cnt > 0 { fmt.Printf("      平均速度 %.0f\n", sum/float64(cnt)) }
	}
}
