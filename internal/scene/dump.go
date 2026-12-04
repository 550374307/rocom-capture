package scene

import (
	"encoding/hex"
	"google.golang.org/protobuf/encoding/protowire"
)

// DumpTopFields 把 body 的**顶层字段号与类型**列出来（诊断用）。
//
// 目的：确认 0x015c 里 self_info 到底是字段号 21 还是别的。
// 只看顶层，不进子消息，输出形如 "11:bytes 14:bytes 21:bytes"。
func DumpTopFields(body []byte) string {
	out := ""
	rest := body
	n := 0
	for len(rest) > 0 && n < 40 {
		num, typ, k := protowire.ConsumeTag(rest)
		if k < 0 {
			break
		}
		rest = rest[k:]
		switch typ {
		case protowire.VarintType:
			if len(out) > 0 {
				out += " "
			}
			out += itoa(int(num)) + ":varint"
			_, m := protowire.ConsumeVarint(rest)
			if m < 0 {
				return out
			}
			rest = rest[m:]
		case protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return out
			}
			if len(out) > 0 {
				out += " "
			}
			out += itoa(int(num)) + ":bytes(" + itoa(len(sub)) + ")"
			rest = rest[m:]
		case protowire.Fixed32Type:
			if len(rest) < 4 {
				return out
			}
			if len(out) > 0 {
				out += " "
			}
			out += itoa(int(num)) + ":f32"
			rest = rest[4:]
		case protowire.Fixed64Type:
			if len(rest) < 8 {
				return out
			}
			if len(out) > 0 {
				out += " "
			}
			out += itoa(int(num)) + ":f64"
			rest = rest[8:]
		default:
			return out
		}
		n++
	}
	return out
}

// DumpHex 返回十六进制（截断）。
func DumpHex(b []byte, max int) string {
	if len(b) > max {
		b = b[:max]
	}
	return hex.EncodeToString(b)
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
