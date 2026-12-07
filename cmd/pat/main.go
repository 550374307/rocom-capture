package main

// 分析 ride 翻转模式: 是否与 f8(stop_move) 相关, 或与连续包序号相关。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

type rec struct {
	ts   uint64
	f6   int32
	f8   int32
	ride bool
	ok   bool
}

func parse(b []byte) (rec, int) {
	var r rec
	rest := b
	consumed := 0
	hasSpeed := false
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		if n < 1 || n > 21 { break }
		next := rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { break }
			switch n {
			case 1: r.ts = v
			case 6: r.f6 = int32(v)
			case 8: r.f8 = int32(v)
			case 18: r.ride = v != 0
			}
			next = next[m:]
		} else if typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 { break }
			if n == 4 { hasSpeed = true }
			_ = sub
			next = next[m:]
		} else {
			m := protowire.ConsumeFieldValue(n, typ, next)
			if m < 0 { break }
			next = next[m:]
		}
		consumed += len(rest) - len(next)
		rest = next
	}
	r.ok = hasSpeed
	return r, consumed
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
			r, c := parse(body[s:])
			if r.ok && c > bc { best, bc, ok = r, c, true }
		}
		if ok { all = append(all, best) }
	}
	fmt.Printf("总包 %d\n\n", len(all))

	// 连续翻转段的长度分布
	runs := map[int]int{}
	cur := false
	n := 0
	for _, r := range all {
		if r.ride == cur {
			n++
		} else {
			if n > 0 { runs[n]++ }
			cur = r.ride
			n = 1
		}
	}
	if n > 0 { runs[n]++ }
	fmt.Println("=== 连续段长度分布 ===")
	for l := 1; l <= 10; l++ {
		if c := runs[l]; c > 0 {
			bar := ""
			for i := 0; i < c && i < 50; i++ { bar += "#" }
			fmt.Printf("  长度 %-2d: %-4d %s\n", l, c, bar)
		}
	}

	// ride 与 f8(stop) 的交叉表
	var rideStop, rideMove, noRideStop, noRideMove int
	for _, r := range all {
		isStop := r.f8 != 0
		if r.ride {
			if isStop { rideStop++ } else { rideMove++ }
		} else {
			if isStop { noRideStop++ } else { noRideMove++ }
		}
	}
	fmt.Println()
	fmt.Println("=== ride × stop 交叉表 ===")
	fmt.Printf("           stop=1   stop=0\n")
	fmt.Printf("ride=1     %-8d %-8d\n", rideStop, rideMove)
	fmt.Printf("ride=0     %-8d %-8d\n", noRideStop, noRideMove)

	// 按 ts 排序后看 ride 序列是否与 ts 单调相关
	fmt.Println()
	fmt.Println("=== 前 60 包的 ride 序列 (按出现顺序) ===")
	s := ""
	for i, r := range all {
		if i >= 60 { break }
		if r.ride { s += "1" } else { s += "0" }
	}
	fmt.Println(" ", s)
}
