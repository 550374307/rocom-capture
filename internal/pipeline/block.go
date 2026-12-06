package pipeline

import (
	"log"
	"math"
)

// 阻挡检测(2026-12-06 接入)。
//
// 用途: 判断角色周围是否存在屏障(墙/围栏/崖壁), 撞上了要知道「此路不通」。
//
// 原理: 客户端持续上报移动包(0x0133)。被挡住时, 摇杆还在推 ⇒ speed 持续非零,
// 但 to_pos 不再变化 ⇒ 位置连续多包完全相同。
//
// 与「主动停下」的区别在于 stop_move:
//   stop_move=1  speed=0    主动停下(客户端明确上报了停止)
//   stop_move=0  speed≠0    被挡住(想走但走不动)
// 实测(2026-12-06 dump 53240 个移动包):
//   连续同位置且 stop=0 而 speed>30 的有 156 段, 含 mode=3(游泳撞岸)、mode=6(飞行撞墙)。
// 而站着不动时客户端会持续发 stop=1 的心跳包, 不算阻挡。

// blockTracker 跟踪最近的位置与速度, 判定是否被挡住。
type blockTracker struct {
	// lastPos 是上一次移动包的 to_pos。
	lastPos [3]int32
	// lastSpeed 是上一次移动包的速度向量(水平分量, cm/s)。
	lastSpeed float64
	// stuckSince 是「位置开始不变」的时刻(毫秒);0=未在阻挡中。
	stuckSince int64
	// stuckPos 是阻挡位置的坐标。
	stuckPos [3]int32
	// blockedAt 是已确认的阻挡点集合(世界坐标 -> 首次发现时间)。
	// 只记成功撞上的, 供跑图绕开。
	blockedAt map[[2]int32]int64
}

// blockMinSpeed 是判定「仍在推摇杆」的速度下限(cm/s)。低于此值视为已松手。
const blockMinSpeed = 30.0

// blockStuckMs 是「位置连续不变」超过多久才认定为被挡住(毫秒)。
// 取 500ms: 客户端正常移动时每 0.07~0.1s 一包, 位置一直在变;
// 而站着不动会带 stop_move=1, 已被上一条排除。
const blockStuckMs = 500

// blockRadiusCm 是「位置算作相同」的半径(厘米)。
// 客户端上报的是实际位置, 被挡住时会有 1~3cm 的抖动。
const blockRadiusCm = 5

// newBlockTracker 建一个阻挡跟踪器。
func newBlockTracker() *blockTracker {
	return &blockTracker{blockedAt: map[[2]int32]int64{}}
}

// update 吃一个移动包, 返回是否判定为「被挡住」以及当前位置。
//
// pos 是 to_pos, speedXY 是速度的水平分量模长(cm/s), stopMove 是 stop_move 标志,
// nowMs 是服务器时刻(毫秒)。
func (b *blockTracker) update(pos [3]int32, speedXY float64, stopMove bool, nowMs int64) (blocked bool) {
	if b == nil {
		return false
	}
	defer func() {
		b.lastPos = pos
		b.lastSpeed = speedXY
	}()

	// 距离上次位置的变化。
	dx := float64(pos[0] - b.lastPos[0])
	dy := float64(pos[1] - b.lastPos[1])
	dz := float64(pos[2] - b.lastPos[2])
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)

	// 主动停下: 明确上报 stop_move 且速度归零 —— 这不是被挡。
	if stopMove {
		b.stuckSince = 0
		return false
	}

	// 位置在变 —— 没被挡。
	if dist > blockRadiusCm {
		b.stuckSince = 0
		return false
	}

	// 位置没变但速度也很小 —— 松手了, 不是被挡。
	if speedXY < blockMinSpeed {
		b.stuckSince = 0
		return false
	}

	// 位置不变 + 速度持续非零 —— 被挡住了。
	if b.stuckSince == 0 {
		b.stuckSince = nowMs
		b.stuckPos = pos
		return false
	}
	if nowMs-b.stuckSince < blockStuckMs {
		return false
	}

	// 确认被挡: 记下这个点(只记第一次, 避免刷屏)。
	key := [2]int32{pos[0], pos[1]}
	if _, seen := b.blockedAt[key]; !seen {
		b.blockedAt[key] = nowMs
		log.Printf("[BLOCKED] 位置被挡 x=%d y=%d z=%d speed=%.0f", pos[0], pos[1], pos[2], speedXY)
	}
	return true
}

// blockedPoints 返回已知的阻挡点。
func (b *blockTracker) blockedPoints() map[[2]int32]int64 {
	if b == nil {
		return nil
	}
	return b.blockedAt
}