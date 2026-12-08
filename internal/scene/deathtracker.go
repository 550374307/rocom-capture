package scene

import "time"

// DeathTracker 联合 0x0208 与 0x0415 判定摔死。
//
// 实测依据(2026-12-09, 50 条 0x0208 + 9 条 0x0415):
//
//   有复活包的 8 条 0x0208: sub_val=6 出现 6 次, 另有 1 条 0 和 1 条异常值
//   无复活包的 42 条:      sub_val 全是 0/1/3/4/5
//
// 所以判据是「扣 6 点 + 3 秒内有复活传送」, 单看任一个都不够:
//   - 只有 0x0208 sub_val=6: 可能还没收到复活包(顺序不保证)
//   - 只有 0x0415: 可能不是摔死(比如主动复活)
//
// 用法:
//   tr := NewDeathTracker()
//   // 收到 0x0208 时
//   tr.OnHpChange(hp, nowMs)
//   // 收到 0x0415 时
//   if tr.OnReviveTeleport(nowMs) { ...摔死确认... }
type DeathTracker struct {
	lastHpVal  int64
	lastHpMs   int64
	hpPending  bool
	deathCount int
}

// NewDeathTracker 创建跟踪器。
func NewDeathTracker() *DeathTracker {
	return &DeathTracker{}
}

// OnHpChange 吃一条 0x0208。返回是否「疑似摔死」(扣 6 点, 等复活包确认)。
func (t *DeathTracker) OnHpChange(hp SubRoleHp, nowMs int64) bool {
	t.lastHpVal = hp.SubVal
	t.lastHpMs = nowMs
	t.hpPending = hp.IsDeath()
	return t.hpPending
}

// OnReviveTeleport 吃一条 0x0415。返回是否确认为摔死。
func (t *DeathTracker) OnReviveTeleport(nowMs int64) bool {
	if !t.hpPending {
		return false
	}
	if nowMs-t.lastHpMs > reviveMatchWindowMs {
		t.hpPending = false
		return false
	}
	t.hpPending = false
	t.deathCount++
	return true
}

// DeathCount 本次会话累计摔死次数。
func (t *DeathTracker) DeathCount() int {
	return t.deathCount
}

// ---- 魔力值推算 ----

// HpAccumulator 靠已知基准点累加推算当前魔力值。
//
// 协议只报变化量, 不含当前值。所以要有一个「已知满值」的锚点:
//   魔力之源回满 -> 调用 MarkFull()
//   之后每条 0x0208 -> 调用 Apply()
type HpAccumulator struct {
	cur      int64
	max      int64
	anchored bool
}

// NewHpAccumulator 创建。maxHearts 是满值(用户 6 颗心的具体数值待实测)。
func NewHpAccumulator(max int64) *HpAccumulator {
	return &HpAccumulator{max: max}
}

// MarkFull 标记「刚在魔力之源回满」。
func (a *HpAccumulator) MarkFull() {
	a.cur = a.max
	a.anchored = true
}

// Apply 应用一次变化。返回当前值(未锚定时返回 -1)。
//
// 注意: 实测里 sub_val 全是正数, 无法从符号区分扣血/恢复。
// 恢复只能靠「魔力之花 +1」「魔力之源回满」两个外部事件识别,
// 所以 Apply 只处理扣血(用户确认的语义)。
func (a *HpAccumulator) Apply(hp SubRoleHp) int64 {
	if !a.anchored {
		return -1
	}
	if hp.SubVal > 0 {
		a.cur -= hp.SubVal
		if a.cur < 0 {
			a.cur = 0
		}
	}
	return a.cur
}

// Current 当前魔力值(未锚定返回 -1)。
func (a *HpAccumulator) Current() int64 {
	if !a.anchored {
		return -1
	}
	return a.cur
}

// Hearts 折算成心数(6 颗心满)。
func (a *HpAccumulator) Hearts() float64 {
	if !a.anchored || a.max <= 0 {
		return -1
	}
	return float64(a.cur) / float64(a.max) * 6.0
}

var _ = time.Now // 保留 import(后续接入时间戳时用)