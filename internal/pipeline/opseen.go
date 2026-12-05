package pipeline

// opseen.go 记录每个 opcode 的最后到达时间(毫秒级)。
//
// 用途(YG 2026-12-05 要求): 脚本要判断当前处于哪个界面,
// 而背包/精灵编队等界面一打开, 服务器会下发专属响应包
// (OpBagItemInfoByPageRsp / OpGetPetInfoByPageRsp / pet.CarriesTeam 系列)。
// 这些包到达时间就是界面状态的权威信号 -- 比截图识图可靠得多。
//
// 设计约束: 只增不改、无副作用、读多写少。
// 每个 opcode 只留最后一次时间, 内存 = opcode 数(数百), 可忽略。

import (
	"sync"
	"time"
)

type opSeen struct {
	mu   sync.RWMutex
	last map[uint32]int64
}

func newOpSeen() *opSeen {
	return &opSeen{last: make(map[uint32]int64, 256)}
}

// note 记一次 opcode 到达。热路径, 只 O(1) 写锁。
func (o *opSeen) note(opcode uint32) {
	now := time.Now().UnixMilli()
	o.mu.Lock()
	o.last[opcode] = now
	o.mu.Unlock()
}

// ageMs 返回该 opcode 距最后一次到达的毫秒数; 从未见过返回 -1。
func (o *opSeen) ageMs(opcode uint32) int64 {
	o.mu.RLock()
	t, ok := o.last[opcode]
	o.mu.RUnlock()
	if !ok {
		return -1
	}
	return time.Now().UnixMilli() - t
}

func (o *opSeen) snapshot() map[uint32]int64 {
	now := time.Now().UnixMilli()
	o.mu.RLock()
	defer o.mu.RUnlock()
	out := make(map[uint32]int64, len(o.last))
	for k, v := range o.last {
		out[k] = now - v
	}
	return out
}
