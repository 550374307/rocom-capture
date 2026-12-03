package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// recordWorldMapExplore 从传送通知（0x015c）里取地名探索进度并落库。
//
// 传送包带 world_map_info.layered_world_map_explore_info（全量列表），
// 每行 {npc_id, belong_camp, got, total}。玩家每传送一次就更新一次。
// 这是「探索进度」唯一的数据来源（地图上按区域显示完成率靠它）。
func (p *Pipeline) recordWorldMapExplore(acc string, m capture.Message) {
	if acc == "" {
		return
	}
	rows := scene.ParseExploreProgress(m.AppBody)
	if len(rows) == 0 {
		return
	}
	out := make([]store.WorldMapExploreRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, store.WorldMapExploreRow{
			NPCID: uint32(r.NPCID),
			Camp:  uint32(r.Camp),
			Got:   r.Got,
			Total: r.Total,
		})
	}
	// 传送时下发的是全量列表，用覆盖语义
	_ = p.st.SetWorldMapExplore(acc, out)
}
