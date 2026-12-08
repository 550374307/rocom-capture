package scene

import "google.golang.org/protobuf/encoding/protowire"

// 角色魔力值(血量)解析 —— 2026-12-09 用真实摔死事件校准。
//
// ## 协议
//
//   ZONE_SUB_ROLE_HP_REQ = 520 = 0x0208  客户端上报魔力值变化
//   ZONE_SUB_ROLE_HP_RSP = 521 = 0x0209  服务器确认(只有 ret_info)
//   ZONE_SCENE_REVIVE_TELEPORT_NOTIFY = 1045 = 0x0415  复活传送
//
// ## 字段(all.pb + 实测双验证)
//
//   f1 sub_val        变化量
//   f2 sub_reason     原因(实测恒为 1)
//   f3 has_half_injure 半伤标志
//
// ## 实测规律(50 条 0x0208 + 9 条 0x0415)
//
//   有复活包(8 条): sub_val=6 出现 6 次
//   无复活包(42 条): sub_val 全是 0/1/3/4/5
//
//   => **sub_val=6 且 3 秒内有 0x0415 = 摔死**
//      这是确定性判据, 实测 6/6 命中
//
//   sub_val 语义:
//     0  = 心跳/无变化(23 条, half=1)
//     1  = 小额扣血(13 条, 落地轻伤)
//     3/4/5 = 中等扣血(6 条)
//     6  = **摔死**(6 条, 全部伴随复活传送)
//     316089 = 异常值(登录/重连导致, 忽略)
//
// ## 重要限制
//
// 协议只报「变化量」, **不含当前血量**。要算当前值必须:
//   1. 找一个已知基准(如「刚在魔力之源回满」)
//   2. 之后累加每一条 0x0208
//
// 魔力恢复来源(用户实测):
//   **魔力之花** -> 恢复 1 点
//   **魔力之源** -> 回满

// 摔死判定窗口: 0x0208 与 0x0415 的时间差。
// 实测 6 次摔死全部在 1 秒内成对出现, 3 秒足够宽容。
const reviveMatchWindowMs = 3000

// 摔死时的固定扣血量(实测)。
const SubRoleHpDeathCost = 6

// SubRoleHp 是一次魔力值变化。
type SubRoleHp struct {
	// SubVal 变化量。实测 6=摔死, 1=轻伤, 0=心跳。
	SubVal int64
	// SubReason 原因枚举(实测恒为 1)。
	SubReason int32
	// HasHalfInjure 半伤标志。
	HasHalfInjure bool
}

// ParseSubRoleHpReq 解析 0x0208。
func ParseSubRoleHpReq(body []byte) (SubRoleHp, bool) {
	var r SubRoleHp
	got := false
	rest := body
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			break
		}
		rest = rest[n:]
		if typ != protowire.VarintType {
			m := protowire.ConsumeFieldValue(num, typ, rest)
			if m < 0 {
				break
			}
			rest = rest[m:]
			continue
		}
		v, m := protowire.ConsumeVarint(rest)
		if m < 0 {
			break
		}
		rest = rest[m:]
		switch num {
		case 1:
			r.SubVal = int64(v)
			got = true
		case 2:
			r.SubReason = int32(v)
		case 3:
			r.HasHalfInjure = v != 0
		}
	}
	return r, got
}

// IsHeartbeat 是否心跳包(变化量为 0, 没有实际扣血)。
func (r SubRoleHp) IsHeartbeat() bool {
	return r.SubVal == 0
}

// IsDeath 是否摔死。按实测: 扣 6 点。
//
// 注意: 单看这个不够 —— 还要确认 3 秒内有 0x0415 复活传送。
// 用 DeathTracker 组合判断才可靠。
func (r SubRoleHp) IsDeath() bool {
	return r.SubVal == SubRoleHpDeathCost
}

// SubRoleHpReasonName 原因名。实测恒为 1, 语义待补。
func SubRoleHpReasonName(r int32) string {
	switch r {
	case 1:
		return "通用"
	case 2:
		return "战斗"
	case 3:
		return "环境"
	}
	return "未知"
}