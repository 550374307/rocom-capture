package main

// 解析 acts.field103(最高频) 的内容, 看是不是精灵位置更新。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func dumpVarints(b []byte) string {
	var parts []string
	rest := b
	for len(rest) > 0 {
		num, typ, k := protowire.ConsumeTag(rest)
		if k < 0 {
			break
		}
		rest = rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				break
			}
			parts = append(parts, fmt.Sprintf("f%d=%d", num, v))
			rest = rest[m:]
		} else if typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				break
			}
			parts = append(parts, fmt.Sprintf("f%d=b%d", num, len(sub)))
			rest = rest[m:]
		} else {
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				break
			}
			rest = rest[m:]
		}
	}
	return strings.Join(parts, " ")
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for _, target := range []int{103, 102, 35} {
		f.Seek(0, 0)
		sc = bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		cnt := 0
		fmt.Printf("=== field %d 样本 ===\n", target)
		for sc.Scan() && cnt < 4 {
			parts := strings.Fields(sc.Text())
			if len(parts) < 4 || parts[0] != "0x0414" {
				continue
			}
			body, e := hex.DecodeString(parts[3])
			if e != nil {
				continue
			}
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
				for len(are) > 0 {
					n2, t2, k2 := protowire.ConsumeTag(are)
					if k2 < 0 {
						break
					}
					are = are[k2:]
					if int(n2) == target {
						sub := are
						if t2 == protowire.BytesType {
							sub, _ = protowire.ConsumeBytes(are)
						}
						fmt.Printf("  %s\n", dumpVarints(sub))
						cnt++
					}
					mm := protowire.ConsumeFieldValue(n2, t2, are)
					if mm < 0 {
						break
					}
					are = are[mm:]
				}
				rest = rest[m:]
			}
		}
	}
}
