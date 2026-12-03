package pipeline

import (
	"fmt"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/server"
	"github.com/whoisnian/rocom-parse/capture"
)

// dumpExploreRaw 把 0x0152 里 explore 的每个字段原样记录下来（诊断用）。
func (p *Pipeline) dumpExploreRaw(body []byte) {
	rows := scene.DumpExploreFields(body)
	if len(rows) == 0 {
		return
	}
	lines := make([]string, 0, len(rows))
	for _, r := range rows {
		lines = append(lines, fmt.Sprintf("npc=%d camp=%d got=%d total=%d", r[0], r[1], r[2], r[3]))
	}
	server.NoteExploreRaw(lines)
}

var _ = capture.Message{}
