package pipeline

import (
	"log"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
)

// 野外可采集物(矿物/果树/魔法石等)——二开新增。
//
// 机制与眠枭之星完全相同:采集物就是 NPC 实体(interact_type=2),
// 未采集的才由服务器在 AOI 范围内下发(0x014a 快照 / 0x0414 进入事件)。
// 所以「收到实体 ⇒ 该点还没被采走」;采走后服务器不再下发该实体。
//
// 判据不靠 interact_type(它涵盖 17007 个 NPC,含居民/商店/装饰),
// 而是用 BAG_ITEM_CONF.npcid 反查出的白名单(gamedata.GatherNpcInfo,69 个)。
// 结果通过 SSE "gather" 广播,前端按 POI 样式画在地图上。

// GatherActor 是一个采集物实体(供前端画点)。
type GatherActor struct {
	ActorID uint64  `json:"actorId"`
	CfgID   int32   `json:"cfgId"`
	Name    string  `json:"name"`
	Item    string  `json:"item"`
	Quality int32   `json:"quality"`
	Kind    string  `json:"kind,omitempty"`
	U       float64 `json:"u"`
	X       int32   `json:"x"`
	Y       int32   `json:"y"`
	Z       int32   `json:"z,omitempty"` // 底图归一化坐标(同 POI)
	V       float64 `json:"v"`
}

// observeGathers 从一条实体消息里挑出采集物并广播(只广播新增)。
//
// 前端按 actorId 维护集合,同一 actor 重复收到不会重复画。
func (p *Pipeline) observeGathers(m capture.Message, acc string, body []byte, snapshot bool) {
	// snapshot=true 来自进场景/传送后的周边快照(0x014a)，结构是顶层 field 7 的 actors；
	// snapshot=false 来自 AOI 增量(0x0413/0x0414)，结构是 acts.field1.actor_enter.field1。
	// **两条路都要走**：早前只接了快照，玩家走近矿物/果树时服务器补发的 actor_enter
	// 全部被丢弃，gather_point 表只会在"进场景那一刻恰好在 AOI 内"才写入。
	var actors []scene.NpcActor
	if snapshot {
		actors = scene.ParseSceneActors(body)
	} else {
		actors = scene.ParseActorEnter(body)
	}
	if len(actors) == 0 {
		return
	}
	var res int32
	if cs := p.conn(m.Session); cs != nil {
		res = cs.res
	}
	var added []GatherActor
	for _, a := range actors {
		info, ok := p.db.GatherNpcInfo(a.CfgID)
		if !ok {
			continue
		}
		// 投影成底图归一化坐标(与 POI/玩家位置同一套),前端不需要知道 ox/oy/side。
		u, v, ok2 := p.db.Project(uint32(res), a.Pos.X, a.Pos.Y)
		if !ok2 {
			continue
		}
		added = append(added, GatherActor{
			ActorID: a.ActorID, CfgID: a.CfgID,
			Name: info.Name, Item: info.ItemName, Quality: info.Quality, Kind: info.Kind,
			U: u, V: v,
			X: a.Pos.X, Y: a.Pos.Y, Z: a.Pos.Z,
		})
	}
	if len(added) == 0 {
		return
	}
	// 收到实体 => 该静态点未采集(见 gather_track.go 的状态推断)
	if ct := p.gatherTrack(m.Session); ct != nil {
		px, py := int32(0), int32(0)
		if cs := p.conn(m.Session); cs != nil {
			px, py = cs.pos.X, cs.pos.Y
		}
		for _, g := range added {
			ct.markSeen(g.X, g.Y, px, py)
		}
	}
	// 落库:采集点坐标累积成表,供自动采矿脚本查询(见 docs/SCRIPT_API.md)。
	pts := make([]store.GatherPoint, 0, len(added))
	for _, g := range added {
		pts = append(pts, store.GatherPoint{
			SceneResID: res, ActorID: g.ActorID, CfgID: g.CfgID,
			Name: g.Name, Item: g.Item, Quality: g.Quality, Kind: g.Kind,
			X: g.X, Y: g.Y, Z: g.Z,
		})
	}
	if err := p.st.UpsertGatherPoints(pts); err != nil {
		log.Printf("采集点落库失败: %v", err)
	}
	p.srv.Hub().Broadcast("gather", acc, map[string]any{
		"scene": res,
		"add":   added,
	})
}
