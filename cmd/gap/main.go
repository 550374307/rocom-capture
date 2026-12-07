package main

// 统计相邻包间隔分布: 若大量间隔 >> 1ms, 说明是事件驱动而非每帧上报。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	var tss []uint64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0133" { continue }
		body, _ := hex.DecodeString(strings.TrimSpace(p[3]))
		var best uint64
		for s := 0; s <= len(body) && s <= 16; s++ {
			rest := body[s:]
			for len(rest) > 0 {
				n, typ, k := protowire.ConsumeTag(rest)
				if k < 0 || n < 1 || n > 21 { break }
				rest = rest[k:]
				if typ == protowire.VarintType {
					v, m := protowire.ConsumeVarint(rest)
					if m < 0 { break }
					if n == 1 && v > 1700000000000 && v < 2000000000000 { best = v; break }
					rest = rest[m:]
				} else {
					m := protowire.ConsumeFieldValue(n, typ, rest)
					if m < 0 { break }
					rest = rest[m:]
				}
			}
			if best > 0 { break }
		}
		if best > 0 { tss = append(tss, best) }
	}
	sort.Slice(tss, func(i, j int) bool { return tss[i] < tss[j] })
	fmt.Printf("包数 %d\n\n", len(tss))

	var gaps []float64
	for i := 1; i < len(tss); i++ {
		gaps = append(gaps, float64(tss[i]-tss[i-1]))
	}
	sort.Float64s(gaps)
	n := len(gaps)
	fmt.Println("=== 相邻包间隔(ms) ===")
	fmt.Printf("  min=%.0f  p10=%.0f  p50=%.0f  p90=%.0f  max=%.0f\n",
		gaps[0], gaps[n/10], gaps[n/2], gaps[n*9/10], gaps[n-1])
	fmt.Println()

	// 分桶
	buckets := map[string]int{
		"<5ms(每帧)":     0,
		"5-100ms":       0,
		"100ms-1s":      0,
		"1-10s":         0,
		">10s(静止)":    0,
	}
	for _, g := range gaps {
		switch {
		case g < 5: buckets["<5ms(每帧)"]++
		case g < 100: buckets["5-100ms"]++
		case g < 1000: buckets["100ms-1s"]++
		case g < 10000: buckets["1-10s"]++
		default: buckets[">10s(静止)"]++
		}
	}
	fmt.Println("=== 间隔分布 ===")
	for _, k := range []string{"<5ms(每帧)", "5-100ms", "100ms-1s", "1-10s", ">10s(静止)"} {
		v := buckets[k]
		pct := float64(v) * 100 / float64(len(gaps))
		bar := ""
		for i := 0; i < v*40/len(gaps); i++ { bar += "#" }
		fmt.Printf("  %-14s %-4d (%5.1f%%) %s\n", k, v, pct, bar)
	}
}
