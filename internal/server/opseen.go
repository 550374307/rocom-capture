package server

// OpSeen 是 opcode 最后到达时间的只读快照,由 pipeline 定期注入。
//
// 设计动机(YG 2026-12-05): 脚本要判断当前在哪个界面,
// 背包/精灵编队等界面一打开服务器就下发专属响应包,
// 包到达时间才是权威信号 —— 比截图识图可靠得多。
type OpSeen struct {
	// Age 是 opcode -> 距最后一次到达的毫秒数。
	Age map[uint32]int64
}

// AgeMs 返回某 opcode 的 ageMs; 未见过返回 -1。
func (o *OpSeen) AgeMs(opcode uint32) int64 {
	if o == nil || o.Age == nil {
		return -1
	}
	if a, ok := o.Age[opcode]; ok {
		return a
	}
	return -1
}

// SetOpSeen 由 pipeline 注入最新快照。
func (s *Server) SetOpSeen(o *OpSeen) {
	s.posMu.Lock()
	s.ops = o
	s.posMu.Unlock()
}

// opAge 读取某 opcode 的 ageMs。
func (s *Server) opAge(opcode uint32) int64 {
	s.posMu.Lock()
	o := s.ops
	s.posMu.Unlock()
	return o.AgeMs(opcode)
}
