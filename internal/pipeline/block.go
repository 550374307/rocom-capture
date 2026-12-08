package pipeline

import (
	"log"
	"math"
)

// 阻挡检测(2026-12-06 接入, 2026-12-09 增强)。
//
// 用途: 判断角色周围是否存在屏障(墙/围栏/崖壁/桥洞/码头平台)。
//
// ## 判据一: 位置完全不变(原始)
//
// 客户端持续上报移动包(0x0133)。被挡住时, 摇杆还在推 ⇒ speed 持续非零,
// 但 to_pos 不再变化 ⇒ 位置连续多包完全相同。
//
// 与「主动停下」的区别在 stop_move:
//   stop_move=1  speed=0    主动停下(客户端明确上报了停止)
//   stop_move=0  speed≠0    被挡住(想走但走不动)
//
// ## 判据二: 位移效率低(2026-12-09 新增)
//
// 用户实测反馈: 「水里游泳到桥底下以后, 就卡住桥洞里面, 或者卡在码头突出的
// 那个延长的台子下面出不来了, 就在里面对着墙壁一直前进」
//
// 这种情况判据一抓不到 —— 角色沿着圆弧面/斜墙**贴着磨**, 位置一直在变,
// 但实际前进距离远小于速度应有的距离。
//
// 所以加第二判据: 一段时间内
//     实际位移 / (平均速度 x 时长) < EFFICIENCY_MIN
// 就判定为被挡(在磨墙, 不是在走路)。
//
// 实测依据(2026-12-09 dump): 正常跑图时效率普遍 >0.8;
// 磨墙时通常 <0.3。取 0.35 作阈值。

// blockTracker 跟踪最近的位置与速度, 判定是否被挡住。
type blockTracker struct {
	// lastPos 是上一次移动包的 to_pos。
	lastPos [3]int32
	// lastSpeed 是上一次移动包的速度向量(水平分量, cm/s)。
	lastSpeed float64
	// lastMs 是上一包时刻。
	lastMs int64

	// stuckSince 是「位置开始不变」的时刻(毫秒);0=未在阻挡中。
	stuckSince int64
	// stuckPos 是阻挡位置的坐标。
	stuckPos [3]int32

	// ── 位移效率窗口 ──
	// winStartMs 是本次统计窗口的起始时刻。
	winStartMs int64
	// winStartPos 是窗口起点的位置。
	winStartPos [3]int32
	// winPathCm 是窗口内累计的「逐包位移之和」(真实走的路)。
	winPathCm float64
	// winSpeedSum 是窗口内速度的累加(用于算平均速度)。
	winSpeedSum float64
	// winSamples 是窗口内的包数。
	winSamples int

	// blockedAt 是已确认的阻挡点集合(世界坐标 -> 首次发现时间)。
	// 只记成功撞上的, 供跑图绕开。
	blockedAt map[[2]int32]int64
}

// blockMinSpeed 是判定「仍在推摇杆」的速度下限(cm/s)。低于此值视为已松手。
const blockMinSpeed = 30.0

// blockStuckMs 是「位置连续不变」超过多久才认定为被挡住(毫秒)。
const blockStuckMs = 500

// blockRadiusCm 是「位置算作相同」的半径(厘米)。
const blockRadiusCm = 5

// ── 位移效率判据参数 ──

// effWindowMs 是效率统计窗口长度(毫秒)。
// 取 1500ms: 太短会被单包的抖动干扰, 太长反应慢(跑图时 1.5 秒已经磨了 3 米)。
const effWindowMs = 1500

// effMin 是位移效率下限。低于它判定为「在磨墙」。
// 实测正常跑图 >0.8, 磨墙 <0.3, 取 0.35 留余量。
const effMin = 0.35

// effMinPathCm 是触发效率判据所需的最小累计路径(厘米)。
// 防止原地打转(路径短)被误判 —— 必须真的走了点路才算磨墙。
const effMinPathCm = 60

// effMinSpeed 是触发效率判据所需的最小平均速度(cm/s)。
const effMinSpeed = 40

// newBlockTracker 建一个阻挡跟踪器。
func newBlockTracker() *blockTracker {
	return &blockTracker{blockedAt: map[[2]int32]int64{}}
}

// resetWindow 清空效率窗口(从当前位置重新开始统计)。
func (b *blockTracker) resetWindow(pos [3]int32, nowMs int64) {
	b.winStartMs = nowMs
	b.winStartPos = pos
	b.winPathCm = 0
	b.winSpeedSum = 0
	b.winSamples = 0
}

// update 吃一个移动包, 返回是否判定为「被挡住」。
func (b *blockTracker) update(pos [3]int32, speedXY float64, stopMove bool, nowMs int64) (blocked bool) {
	if b == nil {
		return false
	}
	defer func() {
		b.lastPos = pos
		b.lastSpeed = speedXY
		b.lastMs = nowMs
	}()

	// 主动停下: 明确上报 stop_move —— 不是被挡。
	if stopMove {
		b.stuckSince = 0
		b.resetWindow(pos, nowMs)
		return false
	}

	// 逐包位移(用于效率窗口的路径累加)。
	dx := float64(pos[0] - b.lastPos[0])
	dy := float64(pos[1] - b.lastPos[1])
	dz := float64(pos[2] - b.lastPos[2])
	dist := math.Sqrt(dx*dx + dy*dy + dz*dz)

	// ── 判据一: 位置几乎不变 ──
	// 边界: 慢走时每包位移可能正好 5cm, 不能算「不变」。
	// 所以除了绝对阈值 blockRadiusCm, 还要求位移远小于「速度应付出的位移」。
	// 实测: 正常移动时 dist 与 speed*dt 基本相等, 被卡时 dist 接近 0 而 speed 不降。
	expectedDx := speedXY * 0.1 // 按 100ms 一包估算
	if dist <= blockRadiusCm && speedXY >= blockMinSpeed && (expectedDx < 1 || dist < expectedDx*0.5) {
		if b.stuckSince == 0 {
			b.stuckSince = nowMs
			b.stuckPos = pos
		} else if nowMs-b.stuckSince >= blockStuckMs {
			b.recordBlocked(pos, nowMs, speedXY, "位置不变")
			return true
		}
	} else {
		b.stuckSince = 0
	}

	// ── 判据二: 位移效率低(磨墙) ──
	if b.winStartMs == 0 {
		b.resetWindow(pos, nowMs)
	} else {
		b.winPathCm += dist
		b.winSpeedSum += speedXY
		b.winSamples++

		elapsed := nowMs - b.winStartMs
		if elapsed >= effWindowMs && b.winSamples > 3 {
			avgSpeed := b.winSpeedSum / float64(b.winSamples)
			// 理论应走的距离 = 平均速度 x 时长
			expected := avgSpeed * (float64(elapsed) / 1000.0)
			if expected > 1 && b.winPathCm >= effMinPathCm && avgSpeed >= effMinSpeed {
				eff := b.winPathCm / expected
				if eff < effMin {
					if b.recordBlocked(pos, nowMs, avgSpeed, "磨墙") {
						log.Printf("[BLOCKED] 磨墙检测 效率=%.2f 路径=%.0fcm 期望=%.0fcm",
							eff, b.winPathCm, expected)
					}
					b.resetWindow(pos, nowMs)
					return true
				}
			}
			b.resetWindow(pos, nowMs)
		}
	}

	return false
}

// recordBlocked 记下阻挡点(只记第一次, 避免刷屏)。返回是否是新点。
func (b *blockTracker) recordBlocked(pos [3]int32, nowMs int64, speed float64, why string) bool {
	key := [2]int32{pos[0], pos[1]}
	if _, seen := b.blockedAt[key]; seen {
		return false
	}
	b.blockedAt[key] = nowMs
	log.Printf("[BLOCKED] %s x=%d y=%d z=%d speed=%.0f", why, pos[0], pos[1], pos[2], speed)
	return true
}

// blockedPoints 返回已知的阻挡点。
func (b *blockTracker) blockedPoints() map[[2]int32]int64 {
	if b == nil {
		return nil
	}
	return b.blockedAt
}