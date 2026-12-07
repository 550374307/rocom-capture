package main

// 关键: 区分「乘骑期间的 false 段」与「未乘骑期间的 false 段」。
// 前者决定窗口下限(会被误判为未乘骑), 后者是真实的未乘骑(无所谓)。
// 判据: 一个 false 段若前后都是 true 段, 则是乘骑期间的翻转;
//       若前后有长的 false 段包围, 则是真实下坐骑。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

type rec struct {
	ts   uint64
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
	r.ok = hasSpeed && r.ts > 1700000000000 && r.ts < 2000000000000
	return r, consumed
}

type run struct {
	ride  bool
	start uint64
	end   uint64
}

func (r run) dur() float64 { return float64(r.end-r.start) / 1000 }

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
	sort.Slice(all, func(i, j int) bool { return all[i].ts < all[j].ts })
	var clean []rec
	clean = append(clean, all[0])
	for i := 1; i < len(all); i++ {
		if all[i].ts-all[i-1].ts > 5000 { continue }
		clean = append(clean, all[i])
	}

	// 构造 run 序列
	var runs []run
	cur := run{ride: clean[0].ride, start: clean[0].ts}
	for i := 1; i < len(clean); i++ {
		if clean[i].ride != cur.ride {
			cur.end = clean[i].ts
			runs = append(runs, cur)
			cur = run{ride: clean[i].ride, start: clean[i].ts}
		}
	}
	cur.end = clean[len(clean)-1].ts
	runs = append(runs, cur)

	fmt.Printf("清扫后 %d 包, %d 个连续段\n\n", len(clean), len(runs))

	fmt.Println("=== 判定「乘骑期间翻转」的 false 段 ===")
	fmt.Println("(判据: 前后都是 true 段, 且时长 < 3s)")
	var flicker []float64
	for i := 1; i < len(runs)-1; i++ {
		if runs[i].ride { continue }
		if runs[i-1].ride && runs[i+1].ride && runs[i].dur() < 3.0 {
			flicker = append(flicker, runs[i].dur())
		}
	}
	if len(flicker) == 0 {
		fmt.Println("  (无)")
	} else {
		sort.Float64s(flicker)
		n := len(flicker)
		fmt.Printf("  n=%d  min=%.3f  p50=%.3f  p90=%.3f  max=%.3f 秒\n",
			n, flicker[0], flicker[n/2], flicker[n*9/10], flicker[n-1])
		fmt.Println()
		fmt.Println("  === 这些翻转段能否被 0.2s 窗口覆盖 ===")
		for _, w := range []float64{0.2, 0.3, 0.5, 1.0} {
			cover := 0
			for _, d := range flicker {
				if d <= w { cover++ }
			}
			fmt.Printf("    窗口 %.1fs: %d/%d 被覆盖 (%.0f%%)\n", w, cover, len(flicker), float64(cover)*100/float64(len(flicker)))
		}
	}

	fmt.Println()
	fmt.Println("=== 完整 run 序列(前 30 个) ===")
	fmt.Println("  #  ride   起始(s)   时长(s)")
	base := runs[0].start
	for i, r := range runs {
		if i >= 30 { break }
		fmt.Printf("  %-2d %-6v %-9.3f %-8.3f\n", i, r.ride, float64(r.start-base)/1000, r.dur())
	}

	// true 段内部有多少次翻转
	innerFlicker := 0
	for i := 1; i < len(runs)-1; i++ {
		if !runs[i].ride && runs[i-1].ride && runs[i+1].ride { innerFlicker++ }
	}
	fmt.Printf("\n乘骑期间内部翻转次数: %d\n", innerFlicker)
}
