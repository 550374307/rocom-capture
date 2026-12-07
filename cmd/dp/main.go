package main

// 深挖 acts.field103 / field102 的嵌套 bytes, 找是否含坐标子消息。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func dumpAll(b []byte, depth int) {
	rest := b
	for len(rest) > 0 && depth < 4 {
		num, typ, k := protowire.ConsumeTag(rest)
		if k < 0 {
			return
		}
		rest = rest[k:]
		pad := strings.Repeat("  ", depth)
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return
			}
			fmt.Printf("%sf%d=%d\n", pad, num, v)
			rest = rest[m:]
		case protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return
			}
			fmt.Printf("%sf%d=bytes(%d)\n", pad, num, len(sub))
			if depth < 3 {
				dumpAll(sub, depth+1)
			}
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return
			}
			rest = rest[m:]
		}
	}
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	count := 0
	for sc.Scan() && count < 3 {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0414" {
			continue
		}
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		// 找 acts 里的 field 103
		rest := body
		for len(rest) > 0 {
			num, typ, k := protowire.ConsumeTag(rest)
			if k < 0 || num != 1 {
				break
			}
			rest = rest[k:]
			if typ != protowire.BytesType {
				break
			}
			acts, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				break
			}
			are := acts
			found := false
			for len(are) > 0 {
				n2, t2, k2 := protowire.ConsumeTag(are)
				if k2 < 0 {
					break
				}
				are = are[k2:]
				if int(n2) == 103 {
					fmt.Println("=== field103 完整嵌套 ===")
					if t2 == protowire.BytesType {
						sub, mm := protowire.ConsumeBytes(are)
						if mm >= 0 {
							dumpAll(sub, 0)
						}
					}
					found = true
					count++
				}
				mm := protowire.ConsumeFieldValue(n2, t2, are)
				if mm < 0 {
					break
				}
				are = are[mm:]
			}
			if found {
				break
			}
			rest = rest[m:]
		}
	}
}
