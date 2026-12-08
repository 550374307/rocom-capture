package pipeline

import (
	"math"

	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

// 玩家轨迹采集(2026-12-09 新增)。
//
// ## 数据来源: 两条通道, 都要收
//
//   server_move(12)  f1 actor_id / f3 to_time_list / f4 to_pos_list{uint32}
//                    服务器下发的移动路径(野怪/NPC 巡逻为主)
//                    已由 ParseNpcMovePaths 解析, 多点轨迹
//
//   client_move(11)  f1 actor_id / f3 to_pos / f5 speed / f7 move_mode / f16 ride_move
//                    **其他玩家的实时移动**(单个位置+速度)
//                    已由 ParseClientMoves 解析
//                    字段号 11 经 pbdesc 描述符确认(此前误用 264, 已修)
//
// 缺一不可: 只收 server_move 会丢掉玩家移动, 而玩家走过的路才是
// 「这条路实际通不通」的关键证据(野怪巡逻路线不代表玩家能走)。
//
// 为什么要落玩家轨迹:
//   别的玩家走过的地方 = 可通行(实测, 比静态 navgeom 可靠)
//   停留点 = 可能有采集物/野怪/首领
//   z 剖面 = 能否飞行/有无落差
//   我们一个号跑图拿不到的区域, 靠路人白送。

// recordPlayerTracks 从一条 0x0414/0x0413 body 提取所有移动并落库。
// 返回写入的点数。
func (p *Pipeline) recordPlayerTracks(acc string, body []byte) int {
	if acc == "" {
		return 0
	}
	sc := p.st.For(acc)
	if sc == nil {
		return 0
	}

	total := 0

	// ---- 通道 1: server_move(12), 多点路径 ----
	for _, mp := range scene.ParseNpcMovePaths(body) {
		if len(mp.Points) < 2 {
			continue // 单点不是轨迹
		}
		pts := make([]store.PlayerTrackPoint, 0, len(mp.Points))
		for i, pt := range mp.Points {
			pts = append(pts, store.PlayerTrackPoint{
				Account: acc,
				Actor:   mp.ActorID,
				StartMs: int64(mp.StartMs),
				EndMs:   int64(mp.EndMs),
				Speed:   mp.Speed,
				Seq:     i,
				X:       pt.X,
				Y:       pt.Y,
				Z:       pt.Z,
			})
		}
		if n, err := sc.InsertPlayerTrack(pts); err == nil {
			total += n
		}
	}

	// ---- 通道 2: client_move(11), 单点+速度 ----
	for _, cm := range scene.ParseClientMoves(body) {
		// 坐标全 0 表示这条记录没带位置(纯状态更新), 丢掉避免污染网格
		if cm.ToPos.X == 0 && cm.ToPos.Y == 0 {
			continue
		}
		// 速度取三分量模长(表里 speed 是 INTEGER)
		vx := float64(cm.Speed.X)
		vy := float64(cm.Speed.Y)
		vz := float64(cm.Speed.Z)
		sp := int(math.Sqrt(vx*vx + vy*vy + vz*vz))
		// seq=0 表示这是单点快照(不是路径的一部分)
		// 速度取三分量模长: client_move 的 speed 是 {x,y,z} 向量
		// fly 用 ride_move 标记(骑乘移动, 多半在空中/坐骑上)
		fly := 0
		if cm.RideMove {
			fly = 1
		}
		pt := []store.PlayerTrackPoint{{
			Account: acc,
			Actor:   cm.ActorID,
			StartMs: int64(cm.TimeStamp),
			EndMs:   0,
			Speed:   int32(sp),
			Seq:     0,
			X:       cm.ToPos.X,
			Y:       cm.ToPos.Y,
			Z:       cm.ToPos.Z,
			Fly:     fly != 0,
		}}
		if n, err := sc.InsertPlayerTrack(pt); err == nil {
			total += n
		}
	}

	return total
}
