package pet

// 大世界「当前出战精灵」解析。
//
// 2026-12-09。用户问「能抓包判断到当前选中的出战精灵是序号几吗」。
//
// 协议只给 gid，不给序号：
//
//	message ZoneSelectMainTeamPetReq { int32 gid = 1; }
//	message ZoneSelectMainTeamPetRsp { RetInfo ret_info = 1; }
//
// 序号要靠 store 侧的 slots 数组反查（gid → slots.index）。
//
// 实测载荷（24 字节，2026-12-09 抓包）：
//
//	000000000000 08 b28401 153b4b41dcbf6c 74736634670e
//	^^^^^^^^^^^^ ^^ ^^^^^^ ^^^^^^^^^^^^^^ ^^^^^^^^^^^^
//	7 字节前缀   tag varint  填充/签名     尾部固定 6 字节
//
// b2 84 01 = 50 | (4<<7) | (1<<14) = 16946  <- slots[0]
// 40       = 64                             <- slots[2]
//
// **不能从 offset 0 开始按 protobuf 解析**：前 7 字节是 0x00，
// tag=0 是无效字段，会让 wire.Walk 和 readFieldVarint 直接错位。
// 正确做法是扫到 0x08 再读 varint，并做值域校验。

import (
	"github.com/whoisnian/rocom-capture/internal/wire"
)

const (
	// OpSelectMainTeamPetReq 切换大世界出战精灵(请求)。ZONE_SELECT_MAIN_TEAM_PET_REQ
	OpSelectMainTeamPetReq = 0x18ba
	// OpSelectMainTeamPetRsp 切换大世界出战精灵(响应)。ZONE_SELECT_MAIN_TEAM_PET_RSP
	OpSelectMainTeamPetRsp = 0x18bb
)

// ParseSelectMainTeamPet 从请求体里取 gid。
//
// 优先走 wire.Walk（标准 protobuf 嵌套），失败则扫描 0x08 tag。
// 两条路都做 gid 值域校验：>0 且 < 2^31。
func ParseSelectMainTeamPet(body []byte) (uint32, bool) {
	if len(body) == 0 {
		return 0, false
	}

	// 1) 标准路径：遍历嵌套消息，找 field 1 的 varint
	var gid uint32
	found := false
	wire.Walk(body, func(v []byte) bool {
		if g, ok := readFieldVarint(v, 1); ok && validGid(g) {
			gid = uint32(g)
			found = true
			return false
		}
		return true
	})
	if found {
		return gid, true
	}

	// 2) 兜底：扫描 0x08 tag。
	// 实测载荷前 7 字节是 0x00 填充，从 offset 0 解析会错位，
	// 所以直接找 tag 位置。尾部 6 字节是固定签名，不含 0x08。
	for i := 0; i+1 < len(body); i++ {
		if body[i] != 0x08 {
			continue
		}
		g, n := readVarint(body, i+1)
		if n > 0 && validGid(g) {
			return uint32(g), true
		}
	}
	return 0, false
}

// validGid 校验 gid 值域。精灵 gid 是正整数且远小于 2^31。
func validGid(g uint64) bool {
	return g > 0 && g < 1<<31
}

// readFieldVarint 从 protobuf 消息体里读指定 field 编号的 varint 值。
func readFieldVarint(b []byte, want int) (uint64, bool) {
	i := 0
	for i < len(b) {
		tag, n := readVarint(b, i)
		if n <= 0 {
			return 0, false
		}
		i += n
		field := int(tag >> 3)
		wt := int(tag & 7)
		switch wt {
		case 0: // varint
			v, n2 := readVarint(b, i)
			if n2 <= 0 {
				return 0, false
			}
			i += n2
			if field == want {
				return v, true
			}
		case 1: // fixed64
			i += 8
		case 2: // length-delimited
			ln, n2 := readVarint(b, i)
			if n2 <= 0 {
				return 0, false
			}
			i += n2 + int(ln)
		case 5: // fixed32
			i += 4
		default:
			return 0, false
		}
	}
	return 0, false
}

func readVarint(b []byte, i int) (uint64, int) {
	var v uint64
	var shift uint
	n := 0
	for i+n < len(b) {
		x := b[i+n]
		n++
		v |= uint64(x&0x7f) << shift
		if x&0x80 == 0 {
			return v, n
		}
		shift += 7
		if shift > 63 {
			return 0, -1
		}
	}
	return 0, -1
}
