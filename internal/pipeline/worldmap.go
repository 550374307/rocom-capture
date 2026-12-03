package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
)

// observeWorldMap 处理世界地图入口下发（0x01df）。
//
// 玩家每打开一次地图，服务器把当前**已解锁**的地图入口（魔力之源/炼金釜/守护地等）
// 连同坐标一起下发。抓这一条就能建立传送网络，不用逐个走到。
func (p *Pipeline) observeWorldMap(acc string, body []byte) {
	entries := scene.ParseWorldMapEntries(body)
	if len(entries) == 0 {
		return
	}
	tps := scene.CollectTeleports(entries)
	if len(tps) > 0 {
		p.srv.SetTeleports(acc, tps)
	}
}
