package main

// 按时间序列输出每个包的 (mode, ride, stop, speed, z), 找出 ride=1 出现的上下文。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

type rec struct {
	ts         uint64
	f6, f7, f8 int32
	ride       bool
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
			case 1: r.ts = v
			case 6: r.f6 = int32(v)
			case 7: r.f7 = int32(v)
			case 8: r.f8 = int32(v)
			case 18: r.ride = v != 0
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
	fmt.Println("#  ts(相对)  mode f7 f8 ride  stop  speed   z   状态变化")
	base := all[0].ts
	prevRide := false
	prevF6 := int32(-1)
	for i, r := range all {
		h := math.Sqrt(float64(r.sx)*float64(r.sx) + float64(r.sy)*float64(r.sy))
		mark := ""
		if r.ride != prevRide { mark += " [RIDE变化]" }
		if r.f6 != prevF6 { mark += " [mode变化]" }
		// 只打印 ride 变化点或每 15 个
		if mark != "" || i%15 == 0 {
			fmt.Printf("%-3d %-9d %-4d %-2d %-2d %-4v %-5d %-7.0f %-6d%s\n",
				i, (r.ts-base)/1000, r.f6, r.f7, r.f8, r.ride, r.f8, h, r.sz, mark)
		}
		prevRide = r.ride
		prevF6 = r.f6
	}
	// 统计 ride=1 的上下文
	var rideT, nonRideT int
	var rideStop, nonRideStop int
	for _, r := range all {
		if r.ride {
			rideT++
			if r.f8 != 0 { rideStop++ }
		} else {
			nonRideT++
			if r.f8 != 0 { nonRideStop++ }
		}
	}
	fmt.Printf("\nride=1: %d 包 (其中 stop=%d)\n", rideT, rideStop)
	fmt.Printf("ride=0: %d 包 (其中 stop=%d)\n", nonRideT, nonRideStop)
}
