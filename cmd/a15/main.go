package main

// 解析 target 野怪命中的 act field 15/16/12 内容, 找坐标。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func dumpAll(b []byte, depth int) string {
	var sb strings.Builder
	rest := b
	for len(rest) > 0 && depth < 3 {
		num, typ, k := protowire.ConsumeTag(rest)
		if k < 0 {
			break
		}
		rest = rest[k:]
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return sb.String()
			}
			sb.WriteString(fmt.Sprintf("f%d=%d ", num, v))
			rest = rest[m:]
		case protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return sb.String()
			}
			inner := dumpAll(sub, depth+1)
			sb.WriteString(fmt.Sprintf("f%d{b%d:%s} ", num, len(sub), inner))
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return sb.String()
			}
			rest = rest[m:]
		}
	}
	return sb.String()
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	target := uint64(9275247476029259941)
	for _, want := range []int{15, 16, 12} {
		f.Seek(0, 0)
		sc = bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<26)
		cnt := 0
		fmt.Printf("=== act field %d ===\n", want)
		for sc.Scan() && cnt < 2 {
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
					var sub []byte
					var mm int
					if t2 == protowire.BytesType {
						sub, mm = protowire.ConsumeBytes(are)
					} else {
						mm = protowire.ConsumeFieldValue(n2, t2, are)
					}
					if mm < 0 {
						break
					}
					if int(n2) == want && len(sub) > 0 {
						_, _, kk := protowire.ConsumeTag(sub)
						if kk > 0 {
							v, m4 := protowire.ConsumeVarint(sub[kk:])
							if m4 > 0 && v == target {
								fmt.Printf("  %s\n", dumpAll(sub, 0))
								cnt++
							}
						}
					}
					are = are[mm:]
				}
				rest = rest[m:]
			}
		}
	}
}
