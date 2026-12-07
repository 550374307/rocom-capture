package main

// 从 dump 提取指定时间窗口内的 0x0133 移动包, 解析 ctrl_rot(相机朝向)。

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strconv"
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
	if len(os.Args) < 4 {
		fmt.Println("用法: <dump> <起始ms> <结束ms>")
		return
	}
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	t0, _ := strconv.ParseInt(os.Args[2], 10, 64)
	t1, _ := strconv.ParseInt(os.Args[3], 10, 64)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	n := 0
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 5 || parts[0] != "0x0133" {
			continue
		}
		// 找时间戳字段 t= 或 m=
		var ts int64
		for _, p := range parts[4:] {
			if strings.HasPrefix(p, "t=") {
				ts, _ = strconv.ParseInt(p[2:], 10, 64)
			}
		}
		if ts == 0 {
			// 尝试从 body 的 field1 拿
			if len(parts) >= 4 {
				body, e := hex.DecodeString(parts[3])
				if e == nil {
					for len(body) > 0 && body[0] == 0 {
						body = body[1:]
					}
					num, typ, k := protowire.ConsumeTag(body)
					if k >= 0 && num == 1 && typ == protowire.VarintType {
						v, m := protowire.ConsumeVarint(body[k:])
						if m >= 0 {
							ts = int64(v)
						}
					}
				}
			}
		}
		if ts < t0 || ts > t1 {
			continue
		}
		n++
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		for len(body) > 0 && body[0] == 0 {
			body = body[1:]
		}
		var cyaw, cpitch int32
		rest := body
		for len(rest) > 0 {
			num, typ, k := protowire.ConsumeTag(rest)
			if k < 0 {
				break
			}
			rest = rest[k:]
			if num == 15 && typ == protowire.BytesType {
				sub, m := protowire.ConsumeBytes(rest)
				if m >= 0 {
					if _, y, z, ok := parsePos(sub); ok {
						cpitch, cyaw = y, z
					}
					rest = rest[m:]
					continue
				}
			}
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				break
			}
			rest = rest[m:]
		}
		fmt.Printf("t=%d camYaw=%.1f camPitch=%.1f\n", ts, float64(cyaw)/10, float64(cpitch)/10)
	}
	fmt.Printf("共 %d 个移动包\n", n)
}
