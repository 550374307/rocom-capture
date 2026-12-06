package pipeline

// wildsextra.go 把「AOI 内全部可捕捉野生精灵」推给 Server 缓存,
// 供 /api/script/wilds 返回。
//
// 为什么不复用 pushWilds: 那个走 ts.pets, 是 wildMatch 过滤后的 —— 只有异色/闪光/
// 污染/嗓音极值这些「稀有」的才进去, 普通野生精灵(如成群的噼啪鸟)全被挡在外面。
// 自动捕捉需要的是「全部可捕捉目标」, 不分稀有度。
//
// 数据源是 cs.recentActors: observeWilds 对每个 a.IsWildPet() 都记一份,
// 带 cfgID/lv/坐标/轨迹, 并据此算出移动速度与 1 秒后的预测位置。

import (
	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"math"
	"time"
)

// PushWildsAll 把 recentActors 里仍在有效期内的实体推给 Server。
//
// 只在有变化时调用(observeWilds 末尾), 避免每个 AOI 包都推一遍。
func (p *Pipeline) PushWildsAll(conn, acc string, now time.Time) {
	cs := p.conns[conn]
	if cs == nil || len(cs.recentActors) == 0 {
		return
	}
	// 过期清理: 精灵早就走了不该一直留在列表里
	const ttl = 90 * time.Second
	for id, a := range cs.recentActors {
		if now.Sub(a.seenAt) > ttl {
			delete(cs.recentActors, id)
		}
	}
	out := make([]map[string]any, 0, len(cs.recentActors))
	for id, a := range cs.recentActors {
		// 移动估算: 用最近一个轨迹点算速度向量(直线外推)
		var vx, vy float64
		if n := len(a.trace); n >= 1 {
			last := a.trace[n-1]
			dt := a.seenAt.Sub(last.t).Seconds()
			if dt > 0.05 && dt < 30 {
				vx = float64(a.pos.X-last.x) / dt
				vy = float64(a.pos.Y-last.y) / dt
				_ = float64(a.pos.Z - last.z)
			}
		}
		speed := math.Hypot(vx, vy)
		heading := math.Atan2(vy, vx) * 180 / math.Pi
		// 服务器路径插值: 有 movePath 时按时间推算**当前**位置(比速度外推准)
		var liveX, liveY int32
		if n := len(a.movePath.Points); n >= 2 && a.movePath.EndMs > a.movePath.StartMs {
			nowMs := uint64(now.UnixMilli())
			if nowMs >= a.movePath.StartMs && nowMs <= a.movePath.EndMs {
				t0 := float64(a.movePath.StartMs)
				t1 := float64(a.movePath.EndMs)
				f := (float64(nowMs) - t0) / (t1 - t0)
				if f < 0 {
					f = 0
				}
				if f > 1 {
					f = 1
				}
				p0 := a.movePath.Points[0]
				p1 := a.movePath.Points[n-1]
				liveX = p0.X + int32(float64(p1.X-p0.X)*f)
				liveY = p0.Y + int32(float64(p1.Y-p0.Y)*f)
			}
		}
		// 预测 1 秒后的位置(直线外推, 供自动捕捉瞄准)
		px, py := float64(a.pos.X)+vx, float64(a.pos.Y)+vy
		if liveX != 0 || liveY != 0 {
			px, py = float64(liveX)+vx, float64(liveY)+vy
		}
		out = append(out, map[string]any{
			"id":            id,
			"cfgId":         a.cfgID,
			"lv":            a.lv,
			"x":             a.pos.X,
			"y":             a.pos.Y,
			"z":             a.pos.Z,
			"species":       speciesName(p.db, uint32(a.cfgID)),
			"ageMs":         now.Sub(a.seenAt).Milliseconds(),
			"speedCmS":      int64(speed),
			"moveHeading":   int64(heading),
			"predictX":      int64(px),
			"predictY":      int64(py),
			"hasServerPath": len(a.movePath.Points) >= 2,
			"pathX":         int32(lastPathX(a.movePath)),
			"pathY":         int32(lastPathY(a.movePath)),
			"pathPoints":    len(a.movePath.Points),
			"liveX":         liveX,
			"liveY":         liveY,
			"pathStartMs":   a.movePath.StartMs,
			"pathEndMs":     a.movePath.EndMs,
			"targetX":       a.moveTarget.X,
			"targetY":       a.moveTarget.Y,
		})
	}
	p.srv.SetWildsAll(acc, out)
}

// lastPathX/Y 取服务器路径的最终目标点(没有路径时返回 0, 由 hasServerPath 区分)。
func lastPathX(mp scene.NpcMovePath) float64 {
	if n := len(mp.Points); n > 0 {
		return float64(mp.Points[n-1].X)
	}
	return 0
}

func lastPathY(mp scene.NpcMovePath) float64 {
	if n := len(mp.Points); n > 0 {
		return float64(mp.Points[n-1].Y)
	}
	return 0
}

// speciesName 把野生 NPC 的 npc_cfg_id 解析成宠物形态名:
// npcCfgID -> NpcPetBase -> petbaseID -> PetBase.Name。
// 直接 Species(npcCfgID) 查不到(那是 pet conf_id 的表)。
func speciesName(db *gamedata.DB, npcCfgID uint32) string {
	if pb, ok := db.NpcPetBase(npcCfgID); ok {
		if info, ok2 := db.PetBase(pb); ok2 {
			return info.Name
		}
	}
	return ""
}
