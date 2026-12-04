package store

import "time"

// 地图自定义标记(二开)。
//
// 玩家在地图上标的点(如「143 米外的矿」),抓包从 0x0276/0x0277 拿到,
// 自动跑图可直接把玩家标记当目标点,不必自己在界面里重新点一遍。

// MapMarkRow 是一条标记。
type MapMarkRow struct {
	MarkID     int64  `json:"markId"`
	Name       string `json:"name,omitempty"`
	Type       int32  `json:"type,omitempty"`
	IsTrack    bool   `json:"isTrack"`
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z,omitempty"`
	LayerID    int32  `json:"layerId,omitempty"`
	SceneResID int32  `json:"sceneResId"`
	UpdatedAt  int64  `json:"updatedAt,omitempty"`
}

// UpsertMapMark 写入/更新一条标记。
func (s *Store) UpsertMapMark(account string, m MapMarkRow) error {
	_, err := s.db.Exec(`INSERT INTO map_mark(account, mark_id, name, mark_type, is_track, x, y, z, layer_id, scene_res_id, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(account, mark_id) DO UPDATE SET
			name=excluded.name, mark_type=excluded.mark_type, is_track=excluded.is_track,
			x=excluded.x, y=excluded.y, z=excluded.z, layer_id=excluded.layer_id,
			scene_res_id=excluded.scene_res_id, updated_at=excluded.updated_at`,
		account, m.MarkID, m.Name, m.Type, boolInt(m.IsTrack),
		m.X, m.Y, m.Z, m.LayerID, m.SceneResID, time.Now().Unix())
	return err
}

// ListMapMarks 返回某账号的标记;sceneResID 非 0 时只返回该场景。
func (s *Store) ListMapMarks(account string, sceneResID int32) ([]MapMarkRow, error) {
	q := `SELECT mark_id, COALESCE(name,''), COALESCE(mark_type,0), COALESCE(is_track,0),
		COALESCE(x,0), COALESCE(y,0), COALESCE(z,0), COALESCE(layer_id,0),
		COALESCE(scene_res_id,0), COALESCE(updated_at,0)
		FROM map_mark WHERE account=?`
	args := []any{account}
	if sceneResID != 0 {
		q += " AND scene_res_id=?"
		args = append(args, sceneResID)
	}
	q += " ORDER BY updated_at DESC"

	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []MapMarkRow
	for rows.Next() {
		var m MapMarkRow
		var track int
		if err := rows.Scan(&m.MarkID, &m.Name, &m.Type, &track, &m.X, &m.Y, &m.Z,
			&m.LayerID, &m.SceneResID, &m.UpdatedAt); err != nil {
			return nil, err
		}
		m.IsTrack = track != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteMapMark 删除一条标记。
func (s *Store) DeleteMapMark(account string, markID int64) error {
	_, err := s.db.Exec(`DELETE FROM map_mark WHERE account=? AND mark_id=?`, account, markID)
	return err
}
