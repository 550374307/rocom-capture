package pipeline

import (
	"log"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// observeMapMark 处理地图自定义标记(0x0277)。
//
// 玩家在地图上标点(如「143 米外的矿」)时,服务器回带完整 mark_entry,
// 含世界坐标与是否追踪。抓到就直接落库,自动跑图可拿它当目标点。
func (p *Pipeline) observeMapMark(m capture.Message, acc string) {
	mk, ok := scene.ParseMapMark(m.AppBody)
	if !ok {
		return
	}
	row := store.MapMarkRow{
		MarkID:     mk.MarkID,
		Name:       mk.Name,
		Type:       mk.Type,
		IsTrack:    mk.IsTrack,
		X:          mk.Pos.X,
		Y:          mk.Pos.Y,
		Z:          mk.Pos.Z,
		LayerID:    mk.LayerID,
		SceneResID: mk.SceneResID,
	}
	if err := p.st.UpsertMapMark(acc, row); err != nil {
		log.Printf("地图标记落库失败: %v", err)
		return
	}
	p.srv.Hub().Broadcast("mapmark", acc, row)
}
