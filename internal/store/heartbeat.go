package store

import (
	"sync"
	"time"
)

// 心跳记录（纯内存，不落盘）。
//
// 为什么需要：客户端在**静止时根本不发 ZONE_SCENE_MOVE_REQ**，
// 所以「最近位置包时间」不能作为在线判据 —— 站着不动的玩家会被误判为离线。
// 实测：静止 237 秒期间位置包为 0，但 op 425/426 心跳仍以 0.4/s 稳定收发。
//
// 判据：位置新鲜 OR 心跳新鲜 = 在线。
var (
	hbMu   sync.Mutex
	hbLast = map[string]time.Time{}
)

// NoteHeartbeat 记录一次心跳（op 425/426）。
func NoteHeartbeat(account string) {
	if account == "" {
		return
	}
	hbMu.Lock()
	hbLast[account] = time.Now()
	hbMu.Unlock()
}

// HeartbeatAge 返回距上次心跳的时长；无记录时返回 0。
func HeartbeatAge(account string) time.Duration {
	hbMu.Lock()
	t, ok := hbLast[account]
	hbMu.Unlock()
	if !ok {
		return 0
	}
	return time.Since(t)
}

// IsHeartbeatAlive 判断心跳是否在阈值内。
func IsHeartbeatAlive(account string, stale time.Duration) bool {
	a := HeartbeatAge(account)
	return a > 0 && a <= stale
}
