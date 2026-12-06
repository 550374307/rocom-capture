package scene

// aoi_move.go 解析 AOI 里的移动相关 act:
//   acts.field12 server_move: 服务器下发的移动路径(野怪自己走)
//   acts.field16 turn_to:     转身朝向(目标点)
//   acts.field18 server_fly:  飞行移动
//
// 实测(2026-12-06 牵手抓噼啪鸟全量 dump):
//   field12 样本: f1=野怪id f2=1 f3=ts f3=ts2
//                f4={pt(11):{f1=x f2=y f3=z}} ×2   ← 路径点: 当前 + 下一目标
//                f8=600 f10=60 f12=600             ← 速度参数
//   field16 样本: f1=野怪id f2={f1=x f2=y f3=z}     ← 目标点
//                f4=ts f6=1
//
// 为什么不用客户端自己预测: 服务器直接下发路径点, 瞄准下一个点即可,
// 预测误差为零(顶多有下发延迟)。

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// NpcMovePath 是一条服务器下发的野怪移动路径。
type NpcMovePath struct {
	ActorID uint64
	StartMs uint64
	EndMs   uint64
	Points  []Position // 路径点, 第一个是当前位置, 最后一个是最终目标
	Speed   int32      // f8, 速度参数(cm/s?)
}

// NpcTurnTo 是野怪的转身指令(下一步要去的方向)。
type NpcTurnTo struct {
	ActorID uint64
	Target  Position
	AtMs    uint64
}

// ParseNpcMovePaths 从 0x0414 body 解析所有 server_move(12)/server_fly(18) 路径。
func ParseNpcMovePaths(body []byte) []NpcMovePath {
	var out []NpcMovePath
	scanFields(body, func(num protowire.Number, typ protowire.Type, acts []byte, _ uint64) {
		if num != 1 || typ != protowire.BytesType {
			return
		}
		scanFields(acts, func(n2 protowire.Number, t2 protowire.Type, sub []byte, _ uint64) {
			if t2 != protowire.BytesType || (n2 != 12 && n2 != 18) {
				return
			}
			var p NpcMovePath
			ok := false
			scanFields(sub, func(n3 protowire.Number, t3 protowire.Type, val []byte, v uint64) {
				switch {
				case n3 == 1 && t3 == protowire.VarintType:
					p.ActorID = v
					ok = true
				case n3 == 3 && t3 == protowire.VarintType:
					if p.StartMs == 0 {
						p.StartMs = v
					} else if p.EndMs == 0 {
						p.EndMs = v
					}
				case n3 == 4 && t3 == protowire.BytesType:
					if pt, okp := parsePtPoint(val); okp {
						p.Points = append(p.Points, pt)
					}
				case n3 == 8 && t3 == protowire.VarintType:
					p.Speed = int32(v)
				}
			})
			if ok && len(p.Points) >= 2 {
				out = append(out, p)
			}
		})
	})
	return out
}

// ParseNpcTurnTos 从 0x0414 body 解析所有 turn_to(16)。
func ParseNpcTurnTos(body []byte) []NpcTurnTo {
	var out []NpcTurnTo
	scanFields(body, func(num protowire.Number, typ protowire.Type, acts []byte, _ uint64) {
		if num != 1 || typ != protowire.BytesType {
			return
		}
		scanFields(acts, func(n2 protowire.Number, t2 protowire.Type, sub []byte, _ uint64) {
			if n2 != 16 || t2 != protowire.BytesType {
				return
			}
			var t NpcTurnTo
			ok := false
			scanFields(sub, func(n3 protowire.Number, t3 protowire.Type, val []byte, v uint64) {
				switch {
				case n3 == 1 && t3 == protowire.VarintType:
					t.ActorID = v
					ok = true
				case n3 == 2 && t3 == protowire.BytesType:
					if pt, okp := parsePtPoint(val); okp {
						t.Target = pt
					}
				case n3 == 4 && t3 == protowire.VarintType:
					t.AtMs = v
				}
			})
			if ok {
				out = append(out, t)
			}
		})
	})
	return out
}

// parsePtPoint 解析 {pt(11): {f1=x f2=y f3=z}} 或直接的 {f1=x f2=y f3=z}。
func parsePtPoint(b []byte) (Position, bool) {
	var p Position
	ok := false
	scanFields(b, func(num protowire.Number, typ protowire.Type, val []byte, v uint64) {
		if typ == protowire.VarintType {
			switch num {
			case 1:
				p.X = int32(v)
				ok = true
			case 2:
				p.Y = int32(v)
			case 3:
				p.Z = int32(v)
			}
		} else if num == 11 && typ == protowire.BytesType {
			// {pt(11): {...}} 嵌套一层
			if inner, okp := parsePtPoint(val); okp {
				p = inner
				ok = true
			}
		}
	})
	return p, ok
}
