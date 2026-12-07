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
	var minTS, maxTS uint64
	cnt := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		line := sc.Text()
		p := strings.SplitN(line, " ", 4)
		if len(p) < 4 { continue }
		if p[0] != "0x0133" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		// 从任意起点找 field1 varint(时间戳)
		var best uint64
		for s := 0; s <= len(body) && s <= 16; s++ {
			rest := body[s:]
			for len(rest) > 0 {
				n, typ, k := protowire.ConsumeTag(rest)
				if k < 0 { break }
				if n < 1 || n > 21 { break }
				rest = rest[k:]
				if typ == protowire.VarintType {
					v, m := protowire.ConsumeVarint(rest)
					if m < 0 { break }
					if n == 1 && v > 1700000000000 && v < 2000000000000 {
						best = v
						break
					}
					rest = rest[m:]
				} else {
					m := protowire.ConsumeFieldValue(n, typ, rest)
					if m < 0 { break }
					rest = rest[m:]
				}
			}
			if best > 0 { break }
		}
		if best == 0 { continue }
		if minTS == 0 || best < minTS { minTS = best }
		if best > maxTS { maxTS = best }
		cnt++
	}
	fmt.Printf("行数扫描完成, 有效包 %d\n", cnt)
	if cnt == 0 {
		fmt.Println("未找到时间戳, 检查字段号")
		return
	}
	fmt.Printf("最早 %d = %s\n", minTS, time.UnixMilli(int64(minTS)).Format("01-02 15:04:05.000"))
	fmt.Printf("最晚 %d = %s\n", maxTS, time.UnixMilli(int64(maxTS)).Format("01-02 15:04:05.000"))
	fmt.Printf("跨度 %.1f 秒\n", float64(maxTS-minTS)/1000)
}
