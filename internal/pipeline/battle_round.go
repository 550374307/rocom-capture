package pipeline

import (
	"log"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// recordBattleRound 把一条 0x131a 回合消息的原始字节落到 battle_round。
//
// 只存原文不解析:回合消息里既有双方队伍快照也有 perform_cmd(实际伤害),
// 字段布局还在逆向中,先保证不丢信息。解析由 battle-research 的离线工具做。
// battleID 与 round 从消息里尽力取(wire 级),取不到就记 0 —— 不影响原文完整性。
func (p *Pipeline) recordBattleRound(acc string, battleRow int64, m capture.Message) {
	if len(m.AppBody) == 0 {
		return
	}
	bid, round, stateType := peekRoundHeader(m.AppBody)
	if m.Opcode == scene.OpBattlePerformStart {
		// 0x1324 没有 state_info:perform_cmd(1).round(3) 才是回合号,state_type 记 0。
		round, stateType = peekPerformRound(m.AppBody), 0
	}
	if err := p.st.For(acc).AddBattleRound(battleRow, bid, round, stateType,
		append([]byte(nil), m.AppBody...), m.Time.Unix()); err != nil {
		log.Printf("战斗回合落库失败: %v", err)
	}
}

// peekRoundHeader 用 wire 级扫描取 ZoneBattleRoundStartNotify 的三个头字段:
// state_type(1, varint) / state_info(2).battle_id(1) 与 .round(2)。
// 不整体 Unmarshal:消息尾部带 tsf4g 尾,且部分帧被录制截断,整体解会失败。
func peekRoundHeader(body []byte) (battleID string, round, stateType int32) {
	body = stripF4GTail(body)
	o := 0
	for o < len(body) {
		k, n := readUvarint(body, o)
		if n == 0 {
			break
		}
		o = n
		f := k >> 3
		wt := k & 7
		switch wt {
		case 0:
			v, nn := readUvarint(body, o)
			if nn == 0 {
				return
			}
			o = nn
			if f == 1 {
				stateType = int32(v)
			}
		case 2:
			ln, nn := readUvarint(body, o)
			if nn == 0 || nn+int(ln) > len(body) {
				return
			}
			if f == 2 {
				sub := body[nn : nn+int(ln)]
				battleID, round = peekStateInfo(sub)
			}
			o = nn + int(ln)
		case 5:
			o += 4
		case 1:
			o += 8
		default:
			return
		}
	}
	return
}

// peekStateInfo 从 BattleStateInfo 里取 battle_id(1, uint64) 与 round(2, int32)。
func peekStateInfo(b []byte) (string, int32) {
	var bid string
	var round int32
	o := 0
	for o < len(b) {
		k, n := readUvarint(b, o)
		if n == 0 {
			break
		}
		o = n
		f := k >> 3
		wt := k & 7
		switch wt {
		case 0:
			v, nn := readUvarint(b, o)
			if nn == 0 {
				return bid, round
			}
			o = nn
			switch f {
			case 1:
				bid = uitoa(v)
			case 2:
				round = int32(v)
			}
		case 2:
			ln, nn := readUvarint(b, o)
			if nn == 0 || nn+int(ln) > len(b) {
				return bid, round
			}
			o = nn + int(ln)
		case 5:
			o += 4
		case 1:
			o += 8
		default:
			return bid, round
		}
	}
	return bid, round
}

// stripF4GTail 剥掉 tsf4g 尾部标记及其后的校验字节。
func stripF4GTail(b []byte) []byte {
	for i := len(b) - 5; i >= 0; i-- {
		if b[i] == 't' && b[i+1] == 's' && b[i+2] == 'f' && b[i+3] == '4' && b[i+4] == 'g' {
			return b[:i]
		}
	}
	return b
}

func readUvarint(b []byte, o int) (uint64, int) {
	var r uint64
	var s uint
	for o < len(b) {
		x := b[o]
		o++
		r |= uint64(x&0x7f) << s
		s += 7
		if x&0x80 == 0 {
			return r, o
		}
		if s >= 64 {
			return r, o
		}
	}
	return r, 0
}

func uitoa(v uint64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

var _ = store.BattleRound{}


// peekPerformRound 从 0x1324 (ZoneBattlePerformStartNotify) 的 perform_cmd(1).round(3) 取回合号。
func peekPerformRound(body []byte) int32 {
	body = stripF4GTail(body)
	o := 0
	for o < len(body) {
		k, n := readUvarint(body, o)
		if n == 0 {
			break
		}
		o = n
		f := k >> 3
		wt := k & 7
		switch wt {
		case 0:
			_, nn := readUvarint(body, o)
			if nn == 0 {
				return 0
			}
			o = nn
		case 2:
			ln, nn := readUvarint(body, o)
			if nn == 0 || nn+int(ln) > len(body) {
				return 0
			}
			if f == 1 {
				// perform_cmd 子消息里取 round(3, varint)
				sub := body[nn : nn+int(ln)]
				return peekPerformCmdRound(sub)
			}
			o = nn + int(ln)
		case 5:
			o += 4
		case 1:
			o += 8
		default:
			return 0
		}
	}
	return 0
}

// peekPerformCmdRound 从 BattlePerformCmd 里取 round(3)。
func peekPerformCmdRound(b []byte) int32 {
	var round int32
	o := 0
	for o < len(b) {
		k, n := readUvarint(b, o)
		if n == 0 {
			break
		}
		o = n
		f := k >> 3
		wt := k & 7
		switch wt {
		case 0:
			v, nn := readUvarint(b, o)
			if nn == 0 {
				return round
			}
			o = nn
			if f == 3 {
				round = int32(v)
			}
		case 2:
			ln, nn := readUvarint(b, o)
			if nn == 0 || nn+int(ln) > len(b) {
				return round
			}
			o = nn + int(ln)
		case 5:
			o += 4
		case 1:
			o += 8
		default:
			return round
		}
	}
	return round
}
