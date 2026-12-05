package pipeline

// 采集事件记录(二开新增)。
//
// 抓包实证(YG 2026-12-05 实测一次黄石榴石采集):
//   0x15b7 c2s len=24  000000000d5008d395b260e9b610f2e6ed1f74736634670d
//   0x15b8 s2c len=22  0a03088a1306d9235945d0bf25594af0747366346711
// 采集请求/响应成对出现, 一次采集 = 1 对。
// 采集后 0x0414 立刻出现大量实体变更(采集物被移出 AOI)。

import (
	"strconv"
	"sync"
	"time"

	"github.com/whoisnian/rocom-capture/internal/server"
	"github.com/whoisnian/rocom-parse/capture"
)

// GatherEvent 是一次采集动作的记录。
type GatherEvent struct {
	Account string `json:"account"`
	Opcode  uint32 `json:"opcode"`
	Dir     string `json:"dir"` // c2s / s2c
	BodyLen int    `json:"bodyLen"`
	Hex     string `json:"hex,omitempty"`
	AtMs    int64  `json:"atMs"`
}

type gatherSeen struct {
	mu   sync.Mutex
	last map[string][]GatherEvent // 账号 -> 最近 N 条
}

func newGatherSeen() *gatherSeen {
	return &gatherSeen{last: make(map[string][]GatherEvent)}
}

const gatherKeep = 20

func (g *gatherSeen) note(acc string, m capture.Message, dir string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ev := GatherEvent{
		Account: acc, Opcode: uint32(m.Opcode), Dir: dir,
		BodyLen: len(m.AppBody), Hex: truncHex(m.AppBody, 64),
		AtMs: time.Now().UnixMilli(),
	}
	list := append(g.last[acc], ev)
	if len(list) > gatherKeep {
		list = list[len(list)-gatherKeep:]
	}
	g.last[acc] = list
}

func (g *gatherSeen) get(acc string) []GatherEvent {
	g.mu.Lock()
	defer g.mu.Unlock()
	src := g.last[acc]
	out := make([]GatherEvent, len(src))
	copy(out, src)
	return out
}

func truncHex(b []byte, n int) string {
	if len(b) <= n {
		return hexString(b)
	}
	return hexString(b[:n])
}

func hexString(b []byte) string {
	const hx = "0123456789abcdef"
	out := make([]byte, len(b)*2)
	for i, c := range b {
		out[i*2] = hx[c>>4]
		out[i*2+1] = hx[c&0x0f]
	}
	return string(out)
}

var _ = strconv.Itoa

// pushGatherEvents 把采集事件推到 server 快照(供 /api/script/gather_events 读取)。
func (p *Pipeline) pushGatherEvents(acc string) {
	if p == nil || p.srv == nil || p.ge == nil {
		return
	}
	evs := p.ge.get(acc)
	out := make([]server.GatherEventView, 0, len(evs))
	for _, e := range evs {
		out = append(out, server.GatherEventView{
			Opcode: e.Opcode, Dir: e.Dir, BodyLen: e.BodyLen, Hex: e.Hex, AtMs: e.AtMs,
		})
	}
	p.srv.SetGatherEvents(acc, out)
}
