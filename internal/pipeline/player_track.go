package pipeline

import (
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

// 玩家轨迹采集(2026-12-09 新增)。
//
// 数据来源: AOI 里的 server_move(12)/server_fly(18), 已由
//   internal/scene/aoi_move.go 的 ParseNpcMovePaths 解析好。
//   此前只被 wildpets.go 用来跟野怪 —— 那条路径只认 recentActors 里的野怪,
//   玩家 actor 进不去, 所以玩家的移动从来没被记录。
//
// 本文件做的事: 把所有 server_move 都落一份轨迹, 不管对方是野怪还是玩家。
//   区分方式在查询侧: 用 avatar 列表过滤出「是玩家的 actor」。
//   这样即使 AOI 顺序变化(先收到 move 后收到 actor_enter)也不丢数据。
//
// 为什么落玩家轨迹:
//   别的玩家走过的地方 = 可通行(实测, 比静态 navgeom 可靠)
//   停留点 = 可能有采集物/野怪/首领
//   z 剖面 = 能否飞行/有无落差
//   我们一个号跑图拿不到的区域, 靠路人白送。

// recordPlayerTracks 从一条 0x0414/0x0413 body 提取所有 server_move 并落库。
// 返回写入的点数。
func (p *Pipeline) recordPlayerTracks(acc string, body []byte) int {
	if acc == "" {
		return 0
	}
	paths := scene.ParseNpcMovePaths(body)
	if len(paths) == 0 {
		return 0
	}

	sc := p.st.For(acc)
	if sc == nil {
		return 0
	}

	total := 0
	for _, mp := range paths {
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
		n, err := sc.InsertPlayerTrack(pts)
		if err != nil {
			continue
		}
		total += n
	}
	return total
}
