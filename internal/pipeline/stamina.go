package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
)

// observeStamina 处理体力快照(0x035f / 0x1426)，写入内存供脚本查询。
func (p *Pipeline) observeStamina(acc string, body []byte) {
	st, ok := scene.ParseStamina(body)
	if !ok {
		return
	}
	p.srv.SetStamina(acc, st.Cur, st.Max, st.State)
}

// observeStaminaChange 处理体力变化通知(0x142f)，按增量调整。
func (p *Pipeline) observeStaminaChange(acc string, body []byte) {
	c, ok := scene.ParseStaminaChange(body)
	if !ok {
		return
	}
	p.srv.AddStaminaDelta(acc, c.Delta)
}
