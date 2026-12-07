package main

// 按时间顺序输出每包的状态, 看清「爬墙→飞行→体力耗尽下落→自动取消」的演变。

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
			r, c, o := parse(body[s:])
			if o && c > bc { best, bc, ok = r, c, true }
		}
		if ok { all = append(all, best) }
	}
	fmt.Println("总包:", len(all))
	fmt.Println()
	fmt.Println("#   f6 f7 f8  zspeed  horiz  变化")
	prevF6 := int32(-1)
	prevZ := int32(0)
	for i, r := range all {
		h := math.Sqrt(float64(r.sx)*float64(r.sx) + float64(r.sy)*float64(r.sy))
		mark := ""
		if r.f6 != prevF6 { mark += " [f6变]" }
		if prevZ > 30 && r.sz < -30 { mark += " [Z翻转↓]" }
		if prevZ < -30 && r.sz > 30 { mark += " [Z翻转↑]" }
		// 只打印状态变化点或有意义的行
		if r.f6 != prevF6 || mark != "" || i%10 == 0 {
			fmt.Printf("%-3d %-2d %-2d %-2d %-7d %-6.0f%s\n", i, r.f6, r.f7, r.f8, r.sz, h, mark)
		}
		prevF6 = r.f6
		if r.sz > 30 || r.sz < -30 { prevZ = r.sz }
	}
}
