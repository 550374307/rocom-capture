package pipeline

// ridingActive 判断角色是否处于乘骑状态。
//
// 客户端是【事件驱动】: ride_move 只在乘骑状态变化时上报, 静止期间不发包。
// 受控实验(2026-12-06)证实: 单击乘骑后保持 35 秒不动, 只在乘骑瞬间收到一对
// ride=true 包, 之后完全静默; 长按取消时再收到一对 ride=false 包。
// 因此不需要长窗口 —— 长窗口只会给状态切换带来延迟。
//
// 短窗口的唯一作用: 吸收同一次操作产生的成对包(true+false 常在 5ms 内先后到达),
// 避免最后一条恰好是 false 时误判。取 200ms, 与前端默认轮询间隔(500ms)同量级。
//
// 历史教训: 最初 দেখ到的「1-2ms 高频翻转」是用户反复乘骑/取消造成的,
// 不是客户端每帧上报。据此设的 2 秒窗口是错误推断, 已纠正。

import "time"

// rideWindow 是乘骑状态的记忆窗口。
const rideWindow = 200 * time.Millisecond

func (p *Pipeline) ridingActive(acc string, rideNow bool, t time.Time) bool {
	if acc == "" {
		return rideNow
	}
	cs := p.acct(acc)
	nowMs := t.UnixMilli()
	if rideNow {
		cs.rideSeenAt = nowMs
		return true
	}
	if cs.rideSeenAt == 0 {
		return false
	}
	return nowMs-cs.rideSeenAt <= rideWindow.Milliseconds()
}
