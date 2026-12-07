package main

// dump 行格式(6字段): opcode dir len=N <hex> t=<wall_ms> m=<msg_ms>
// 用 t= 作为时间基准, 避免解 protobuf 起点。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

type rec struct {
	ts         uint64
	f6, f7     int32
	ride       bool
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

func parseBody(b []byte) (rec, int, bool) {
	var r rec
	rest := b
	consumed := 0
	ok := false
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		if n < 1 || n > 21 { break }
		next := rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(next)
			if m < 0 { break }
			switch n {
			case 6: r.f6 = int32(v); ok = true
			case 7: r.f7 = int32(v)
			case 18: r.ride = v != 0
			}
			next = next[m:]
		} else if typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(next)
			if m < 0 { break }
			if n == 4 { r.sx, r.sy, r.sz = parsePos(sub); r.hasSpeed = true; ok = true }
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
	var all []rec
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	lines := 0
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0133" { continue }
		lines++
		// t= 抓包时刻
		var wall uint64
		for _, p := range parts[4:] {
			if strings.HasPrefix(p, "t=") {
				v, _ := strconv.ParseUint(p[2:], 10, 64)
				wall = v
			}
		}
		if wall < 1700000000000 { continue }
		body, e := hex.DecodeString(parts[3])
		if e != nil { continue }
		var best rec
		bc := -1
		ok := false
		for s := 0; s <= len(body) && s <= 16; s++ {
			r, c, o := parseBody(body[s:])
			if o && c > bc { best, bc, ok = r, c, true }
		}
		if !ok { continue }
		best.ts = wall
		all = append(all, best)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts < all[j].ts })
	fmt.Printf("0x0133 行数: %d, 解析成功: %d\n", lines, len(all))
	if len(all) == 0 { return }
	fmt.Printf("时间: %s ~ %s\n\n",
		time.UnixMilli(int64(all[0].ts)).Format("15:04:05"),
		time.UnixMilli(int64(all[len(all)-1].ts)).Format("15:04:05"))

	fmt.Println("=== |speedZ| > 150 (跳跃候选) ===")
	fmt.Println("时刻           f6 f7 ride speedZ")
	cnt := 0
	for _, r := range all {
		if r.hasSpeed && (r.sz > 150 || r.sz < -150) {
			fmt.Printf("%-14s %-2d %-2d %-5v %-7d\n",
				time.UnixMilli(int64(r.ts)).Format("15:04:05.000"), r.f6, r.f7, r.ride, r.sz)
			cnt++
			if cnt > 25 { fmt.Println("  ..."); break }
		}
	}
	if cnt == 0 { fmt.Println("  (无)") }

	fmt.Println()
	fmt.Println("=== f6 分布 ===")
	dist := map[int32]int{}
	for _, r := range all { dist[r.f6]++ }
	type kv struct{ k int32; v int }
	var arr []kv
	for k, v := range dist { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for _, e := range arr { fmt.Printf("  f6=%-3d %d\n", e.k, e.v) }
}
