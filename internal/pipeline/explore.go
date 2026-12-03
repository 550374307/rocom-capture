package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/server"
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
	// 诊断：记录顶层字段结构，确认 self_info 的字段号
	server.NoteExploreRaw(scene.DumpPath(m.AppBody, []int{21}))
	if acc == "" {
		return
	}
	rows := scene.ParseExploreFromTeleport(m.AppBody)
	if len(rows) == 0 {
		return
	}
	out := make([]store.WorldMapExploreRow, 0, len(rows))
	for _, r := range rows {
		// 精灵踪迹的 npc_id 是 0（WORLD_EXPLORING_STATISTIC_CONF id=4），不能当非法值
		if r.Camp <= 0 || r.NPCID < 0 || r.Total < 0 || r.Total > 10000 {
			continue
		}
		// 关键：camp 必须是**有名字的地名**。
		// 客户端地图上点地名弹窗，靠 CampNames 拿中文名；
		// 查不到名字的 camp（如 5400476）是解包错位或非地图统计项，一律丢弃。
		if p.db.CampName(uint32(r.Camp)) == "" {
			continue
		}
		// npc 必须是**已知的探索统计项**（眠枭之星/露天对战/智慧树苗/精灵踪迹）。
		// ExploreTypeName 查不到就说明不是地图进度，丢掉。
		if r.NPCID != 0 && p.db.ExploreTypeName(uint32(r.NPCID)) == "" {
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
