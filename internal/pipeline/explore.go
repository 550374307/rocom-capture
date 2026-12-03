package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// recordWorldMapExplore 从传送通知（0x015c）里取地名探索进度并落库。
//
// 注意：这里的解析必须与 scene.ParseZoneProgress 同一套字段语义。
// 早前用「3~4 个连续 varint」的启发式扫描，会把任意二进制子串误判成进度记录，
// 导致 camp/got 解出天文数字（如 camp=1120160308），把 worldmap_explore 表写坏。
// 现在只走 ParseZoneProgress 已确认的路径。
func (p *Pipeline) recordWorldMapExplore(acc string, m capture.Message) {
	if acc == "" {
		return
	}
	rows := scene.ParseExploreFromTeleport(m.AppBody)
	if len(rows) == 0 {
		return
	}
	out := make([]store.WorldMapExploreRow, 0, len(rows))
	for _, r := range rows {
		if r.Camp <= 0 || r.NPCID <= 0 || r.Total < 0 || r.Total > 10000 {
			continue
		}
		out = append(out, store.WorldMapExploreRow{
			NPCID: uint32(r.NPCID),
			Camp:  uint32(r.Camp),
			Got:   r.Got,
			Total: r.Total,
		})
	}
	if len(out) == 0 {
		return
	}
	_ = p.st.SetWorldMapExplore(acc, out)
}
