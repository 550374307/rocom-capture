package main

// 对比 0x0133 的 to_rot(3) 与 ctrl_rot(15) 的角度值。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func parsePos(b []byte) (x, y, z int32, ok bool) {
	rest := b
	for len(rest) > 0 {
		num, typ, k := protowire.ConsumeTag(rest)
		if k < 0 {
			return
		}
		rest = rest[k:]
		if typ != protowire.VarintType {
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				return
			}
			rest = rest[m:]
			continue
		}
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			return
		}
		switch num {
		case 1:
			x = int32(v)
		case 2:
			y = int32(v)
		case 3:
			z = int32(v)
			ok = true
		}
		rest = rest[m:]
	}
	return
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	shown := 0
	for sc.Scan() && shown < 20 {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0133" {
			continue
		}
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		for len(body) > 0 && body[0] == 0 {
			body = body[1:]
		}
		var r3, r15 []int32
		rest := body
		for len(rest) > 0 {
			num, typ, k := protowire.ConsumeTag(rest)
			if k < 0 {
				break
			}
			rest = rest[k:]
			if typ == protowire.BytesType {
				sub, m := protowire.ConsumeBytes(rest)
				if m < 0 {
					break
				}
				if num == 3 || num == 15 {
					x, y, z, ok := parsePos(sub)
					if ok {
						if num == 3 {
							r3 = []int32{x, y, z}
						} else {
							r15 = []int32{x, y, z}
						}
					}
				}
				rest = rest[m:]
			} else {
				m := protowire.ConsumeFieldValue(num, typ, rest)
				if m < 0 {
					break
				}
				rest = rest[m:]
			}
		}
		if len(r3) > 0 || len(r15) > 0 {
			shown++
			f3 := "无"
			if len(r3) > 0 {
				f3 = fmt.Sprintf("(%d,%d,%d)", r3[0], r3[1], r3[2])
			}
			f15 := "无"
			if len(r15) > 0 {
				f15 = fmt.Sprintf("(%d,%d,%d)", r15[0], r15[1], r15[2])
			}
			fmt.Printf("to_rot(3)=%s  ctrl_rot(15)=%s\n", f3, f15)
		}
	}
}
