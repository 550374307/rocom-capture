package pipeline

import (
	"time"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

// 魔力值(角色血量)落库(2026-12-09 接入)。
//
// 此前 internal/scene/subrolehp.go 和 deathtracker.go 都写好了、单测也过了，
// 但 **pipeline 里 0 处引用** —— 抓到了不落库、不告警。这次接上。
//
// 判定链路:
//   0x0208 -> 解析 SubRoleHp -> 落 magic_hp 表
//   0x0415 -> 回查最近 3 秒的 0x0208, 若 sub_val=6 则标记 death=1
//
// 实测规律(50 条 0x0208 + 9 条 0x0415):
//   sub_val=6 且 3 秒内有 0x0415 = 摔死(6/6 命中)
//   有复活包的 8 条里 sub_val=6 出现 6 次
//   无复活包的 42 条 sub_val 全是 0/1/3/4/5

// handleMagicHp 处理魔力值相关消息;返回是否已消费。
func (p *Pipeline) handleMagicHp(m capture.Message, acc string) bool {
	switch {
	case m.Opcode == scene.OpSubRoleHpReq:
		p.onSubRoleHp(m, acc)
		return true
	case m.Direction == gcp.S2C && m.Opcode == scene.OpReviveTeleport:
		p.onReviveTeleport(m, acc)
		return true
	}
	return false
}

// onSubRoleHp 落一条魔力值变化。
func (p *Pipeline) onSubRoleHp(m capture.Message, acc string) {
	hp, ok := scene.ParseSubRoleHpReq(m.AppBody)
	if !ok {
		return
	}
	atMs := m.Time.UnixMilli()
	if m.Time.IsZero() {
		atMs = time.Now().UnixMilli()
	}

	row := store.MagicHpRow{
		AtMs:       atMs,
		SubVal:     hp.SubVal,
		SubReason:  hp.SubReason,
		HalfInjure: hp.HasHalfInjure,
	}
	if err := p.st.AppendMagicHp(acc, atMs, row); err != nil {
		// 落库失败不影响实时功能
		return
	}

	// 疑似摔死先广播，等复活包确认后再标 death
	if hp.IsDeath() {
		p.srv.Hub().Broadcast("magichp", acc, map[string]any{
			"atMs": atMs, "subVal": hp.SubVal, "suspectDeath": true,
		})
	}
}

// onReviveTeleport 收到复活传送 —— 回查最近 3 秒的 0x0208，确认摔死。
func (p *Pipeline) onReviveTeleport(m capture.Message, acc string) {
	atMs := m.Time.UnixMilli()
	if m.Time.IsZero() {
		atMs = time.Now().UnixMilli()
	}
	// 3 秒窗口是 deathtracker.go 的实测值（reviveMatchWindowMs）
	n, err := p.st.MarkMagicHpDeath(acc, atMs-3000)
	if err != nil || n == 0 {
		return
	}
	p.srv.Hub().Broadcast("magichp", acc, map[string]any{
		"atMs": atMs, "death": true, "confirmed": true,
	})
}