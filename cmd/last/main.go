package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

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
	fmt.Printf("共 %d 个时间戳\n", len(tss))
	n := len(tss)
	st := 0
	if n > 12 { st = n - 12 }
	for i := st; i < n; i++ {
		fmt.Printf("  [%d] %d = %s\n", i, tss[i], time.UnixMilli(int64(tss[i])).Format("15:04:05.000"))
	}
}
