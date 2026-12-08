package scene

// client_move.go 解析 AOI 里 client_move(11) act —— 其他玩家的实时移动。
//
// ⚠ 2026-12-09 重大修正: 此前本文件按 **acts(264)** 解析, 完全错误。
//   实测 + 描述符双重确认:
//
//     pbdesc proto.desc.gz 的 SpaceActionCollection:
//       字段总数 239, 字段号范围 1~237
//       f11 = client_move      <- 正确字段号
//       f264 **不存在**
//
//   我最初用 actsscan 扫「264 出现 25 次」是**遍历错位**产生的假字段
//   (f264 的 tag 0xc2 0x10 在字段号 ≤237 的集合里不合法),
//   随后基于它写的解析器自然全错。
//
// 为什么重要: 源码原本只跟「自己」(0x0133 c2s), 别人的位置只从进入场景时
// 的 avatar.base.pt 拿一次, 之后完全不动。有了 client_move 就能:
//   · 避让: 知道别人在哪、往哪走
//   · 抢怪判断: ride_move + move_mode 能判「这人正在空中/滑翔」
//   · 别人走过的路 = 可通行(见 player_track.go 的轨迹聚合)
//
// ## 字段定义(描述符原文, 2026-12-09 从 proto.desc.gz 读出)
//
//   client_move:
//     f1  actor_id            uint64
//     f2  time_stamp          uint64
//     f3  to_pos              {x,y,z int32}   世界坐标
//     f4  to_rot              {x,y,z int32}
//     f5  speed               {x,y,z int32}   厘米/秒
//     f6  acceleration        {x,y,z int32}
//     f7  move_mode           int32
//     f8  custom_mode         int32
//     f12 stop_move           bool
//     f14 ctrl_rot            {x,y,z int32}
//     f16 ride_move           bool            是否骑乘移动
//     f17 mate_point          {pos, dir}      同行者位置
//     f18 mate_move_mode      int32

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// ClientMove 一条其他玩家的移动记录。
type ClientMove struct {
	ActorID    uint64
	TimeStamp  uint64
	ToPos      Position
	ToRot      Position
	Speed      Position
	Accel      Position
	MoveMode   int32
	CustomMode int32
	StopMove   bool
	RideMove   bool
	MateMode   int32
}

// scanMoveFields 遍历 protobuf 字段。
func scanMoveFields(b []byte, cb func(num protowire.Number, typ protowire.Type, sub []byte, v uint64)) {
	for len(b) > 0 {
		n, typ, ln := protowire.ConsumeTag(b)
		if ln < 0 {
			return
		}
		b = b[ln:]
		switch typ {
		case protowire.BytesType:
			v2, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return
			}
			b = b[m:]
			cb(n, typ, v2, 0)
		case protowire.VarintType:
			v2, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return
			}
			b = b[m:]
			cb(n, typ, nil, v2)
		default:
			m := protowire.ConsumeFieldValue(n, typ, b)
			if m < 0 {
				return
			}
			b = b[m:]
		}
	}
}

// parseTriple 从 {f1=x f2=y f3=z} 取三元组。
// 注意: 名字不能用 parseXYZ —— home.go 已有同名函数会 redeclared。
func parseTriple(b []byte) (Position, bool) {
	var p Position
	cnt := 0
	scanMoveFields(b, func(n protowire.Number, t protowire.Type, _ []byte, v uint64) {
		if t != protowire.VarintType {
			return
		}
		switch n {
		case 1:
			p.X = int32(int64(v))
			cnt++
		case 2:
			p.Y = int32(int64(v))
			cnt++
		case 3:
			p.Z = int32(int64(v))
			cnt++
		}
	})
	return p, cnt >= 2
}

// ParseClientMoves 从 0x0414/0x0413 body 解析所有 client_move(11)。
func ParseClientMoves(body []byte) []ClientMove {
	var out []ClientMove
	scanMoveFields(body, func(n1 protowire.Number, t1 protowire.Type, acts []byte, _ uint64) {
		if n1 != 1 || t1 != protowire.BytesType {
			return
		}
		scanMoveFields(acts, func(n2 protowire.Number, t2 protowire.Type, mv []byte, _ uint64) {
			if n2 != 11 || t2 != protowire.BytesType {
				return
			}
			var c ClientMove
			has := false
			scanMoveFields(mv, func(n3 protowire.Number, t3 protowire.Type, s3 []byte, v3 uint64) {
				switch {
				case n3 == 1 && t3 == protowire.VarintType:
					c.ActorID = v3
					has = true
				case n3 == 2 && t3 == protowire.VarintType:
					c.TimeStamp = v3
				case n3 == 3 && t3 == protowire.BytesType:
					if p, ok := parseTriple(s3); ok {
						c.ToPos = p
					}
				case n3 == 4 && t3 == protowire.BytesType:
					if p, ok := parseTriple(s3); ok {
						c.ToRot = p
					}
				case n3 == 5 && t3 == protowire.BytesType:
					if p, ok := parseTriple(s3); ok {
						c.Speed = p
					}
				case n3 == 6 && t3 == protowire.BytesType:
					if p, ok := parseTriple(s3); ok {
						c.Accel = p
					}
				case n3 == 7 && t3 == protowire.VarintType:
					c.MoveMode = int32(int64(v3))
				case n3 == 8 && t3 == protowire.VarintType:
					c.CustomMode = int32(int64(v3))
				case n3 == 12 && t3 == protowire.VarintType:
					c.StopMove = v3 != 0
				case n3 == 16 && t3 == protowire.VarintType:
					c.RideMove = v3 != 0
				case n3 == 18 && t3 == protowire.VarintType:
					c.MateMode = int32(int64(v3))
				}
			})
			if has && (c.ToPos.X != 0 || c.ToPos.Y != 0) {
				out = append(out, c)
			}
		})
	})
	return out
}
