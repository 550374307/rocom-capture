package store

import (
	"time"
)

// 采集点坐标(二开新增)。
//
// 为什么单独存:采集物是**场景实体**,服务端在进场景快照与 AOI 进入通知里下发坐标,
// 客户端配置表(MEGAMAP_GATHERING_CONF)只有分类没有坐标。要支持「自动采矿」,
// 必须把抓包看到的采集点坐标积累下来,形成一张可查询的地点表。
//
// 去重策略:同一场景内 actor_id 唯一,但玩家重进场景时同一点位可能拿到新 actor_id,
// 所以主键是 (scene_res_id, actor_id),查询侧再按 cfg_id + 邻近坐标归并。

// GatherPoint 是一个采集点。
type GatherPoint struct {
	SceneResID int32  `json:"sceneResId"`
	ActorID    uint64 `json:"actorId"`
	CfgID      int32  `json:"cfgId"`
	Name       string `json:"name,omitempty"`
	Item       string `json:"item,omitempty"`
	Quality    int32  `json:"quality,omitempty"`
	Kind       string `json:"kind,omitempty"`
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z,omitempty"`
	LayerID    int32  `json:"layerId,omitempty"`
	SeenAt     int64  `json:"seenAt,omitempty"`
}

// UpsertGatherPoints 批量写入采集点(同 actor 覆盖坐标与时间)。
func (s *Store) UpsertGatherPoints(pts []GatherPoint) error {
	if len(pts) == 0 {
		return nil
	}
	now := time.Now().Unix()
	batch := make([][]any, 0, len(pts))
	for _, p := range pts {
		seen := p.SeenAt
		if seen == 0 {
			seen = now
		}
		// ActorID 是 uint64(Snowflake 风格,高位常为 1),SQLite 只认 int64,需按位转换保留原值。
		batch = append(batch, []any{
			p.SceneResID, int64(p.ActorID), p.CfgID, p.Name, p.Item, p.Quality, p.Kind,
			p.X, p.Y, p.Z, p.LayerID, seen,
		})
	}
	return execBatch(s.db, `INSERT INTO gather_point(scene_res_id, actor_id, cfg_id, name, item, quality, kind, x, y, z, layer_id, seen_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(scene_res_id, actor_id) DO UPDATE SET
			cfg_id=excluded.cfg_id, name=excluded.name, item=excluded.item,
			quality=excluded.quality, kind=excluded.kind, x=excluded.x, y=excluded.y, z=excluded.z,
			layer_id=excluded.layer_id, seen_at=excluded.seen_at`, batch)
}

// ListGatherPoints 返回某场景的全部采集点;sceneResID 为 0 时返回全部场景。
func (s *Store) ListGatherPoints(sceneResID int32) ([]GatherPoint, error) {
	q := `SELECT scene_res_id, actor_id, cfg_id, COALESCE(name,''), COALESCE(item,''),
		COALESCE(quality,0), COALESCE(kind,''), COALESCE(x,0), COALESCE(y,0), COALESCE(z,0),
		COALESCE(layer_id,0), COALESCE(seen_at,0)
		FROM gather_point`
	var args []any
	if sceneResID != 0 {
		q += " WHERE scene_res_id=?"
		args = append(args, sceneResID)
	}
	q += " ORDER BY scene_res_id, cfg_id"

	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []GatherPoint
	for rows.Next() {
		var p GatherPoint
		var aid int64
		if err := rows.Scan(&p.SceneResID, &aid, &p.CfgID, &p.Name, &p.Item, &p.Quality, &p.Kind,
			&p.X, &p.Y, &p.Z, &p.LayerID, &p.SeenAt); err != nil {
			return nil, err
		}
		p.ActorID = uint64(aid)
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountGatherPoints 统计采集点数量(按场景)。
func (s *Store) CountGatherPoints() (int, error) {
	var n int
	err := s.rdb.QueryRow(`SELECT COUNT(*) FROM gather_point`).Scan(&n)
	return n, err
}

// ensureGatherKind 给旧库补 kind 列(幂等)。
func (s *Store) ensureGatherKind() {
	_, _ = s.db.Exec(`ALTER TABLE gather_point ADD COLUMN kind TEXT`)
}
