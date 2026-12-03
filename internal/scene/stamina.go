package scene

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// 体力系统（二开新增）。
//
// 协议：
//   0x035f ZONE_SCENE_SYNC_STAMINA_RSP   同步体力（c2s 上报，s2c 回权威值）
//   0x1426 ZONE_SCENE_GET_STAMINA_INFO_RSP  查询体力
//   0x142f ZONE_SCENE_STAMINA_CHANGE_NOTIFY 体力变化通知
//
// 字段（Rsp 结构相同）：
//   1 ret_info
//   2 server_stamina      当前体力
//   3 server_stamina_max  体力上限
//   4 stamina_state       体力状态枚举
//
// 变化通知：
//   1 change_reason  变化原因枚举
//   2 stamina_change 变化量（可负）
//   3 ban_stamina    是否被禁止消耗
//
// 用途：飞行依赖体力，耗尽会强制下落且无法免伤。自动跑图必须监控它，
// 在低电量时主动落地休息，否则会摔死。

// Stamina 是一份体力快照。
type Stamina struct {
	Cur   int64 // server_stamina
	Max   int64 // server_stamina_max
	State int32 // stamina_state
}

// Ratio 返回体力占比 0~1。
func (s Stamina) Ratio() float64 {
	if s.Max <= 0 {
		return 1
	}
	return float64(s.Cur) / float64(s.Max)
}

// ParseStamina 解析 0x035f / 0x1426 的 AppBody。
func ParseStamina(body []byte) (Stamina, bool) {
	var st Stamina
	ok := false
	scanFields(body, func(num protowire.Number, typ protowire.Type, _ []byte, v uint64) {
		if typ != protowire.VarintType {
			return
		}
		switch num {
		case 2:
			st.Cur = int64(v)
			ok = true
		case 3:
			st.Max = int64(v)
		case 4:
			st.State = int32(v)
		}
	})
	return st, ok
}

// StaminaChange 是一次体力变化。
type StaminaChange struct {
	Reason int32 // change_reason
	Delta  int64 // stamina_change（可负）
	Ban    bool  // ban_stamina
}

// ParseStaminaChange 解析 0x142f。
func ParseStaminaChange(body []byte) (StaminaChange, bool) {
	var c StaminaChange
	ok := false
	scanFields(body, func(num protowire.Number, typ protowire.Type, _ []byte, v uint64) {
		if typ != protowire.VarintType {
			return
		}
		switch num {
		case 1:
			c.Reason = int32(v)
		case 2:
			c.Delta = int64(int32(v)) // 可负，按 int32 解释
			ok = true
		case 3:
			c.Ban = v != 0
		}
	})
	return c, ok
}
