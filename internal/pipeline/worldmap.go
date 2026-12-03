package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
)

// observeEnterSceneWorldMap 从进场景响应（0x0152）里取地图入口与已解锁区块。
//
// 玩家每次进场景/传送落地，服务器都会把**当前已解锁**的地图入口
// （魔力之源/炼金釜/守护地等）连同坐标全量下发一次。
// 抓这一条就能建立传送网络，不需要玩家反复打开地图。
func (p *Pipeline) observeEnterSceneWorldMap(acc string, body []byte) {
	entries, blocks := scene.ParseWorldMapFromEnterScene(body)
	p.dumpExploreRaw(body)
	if len(entries) == 0 && len(blocks) == 0 {
		return
	}
	tps := scene.CollectTeleports(entries)
	if len(tps) > 0 {
		p.srv.SetTeleports(acc, tps)
	}
	if len(blocks) > 0 {
		p.srv.SetMapBlocks(acc, blocks)
	}
}
