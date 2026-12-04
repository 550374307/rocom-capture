package store

import (
	"database/sql"
	"encoding/json"
	"time"
)

// 跑图路线(二开新增)。
//
// 用途:把玩家手动在地图上点的路径点存成一条可复用的路线,配合 /api/script/position
// 就能给自动跑图脚本喂目标点;share_code 让路线可以分享给别的玩家导入。
//
// 设计取舍:
//   - 坐标直接存世界坐标(x/y/z)+ scene_res_id,不存底图 u/v —— 底图换版时 u/v 会漂,
//     世界坐标是稳定的,投影关系随时可用 gamedata 重算。
//   - points 存 JSON 文本而不是单开一张点表:路线点数通常 <200,整体读写更简单,
//     也避免点表在路线编辑时反复 DELETE/INSERT。

// RoutePoint 是路线上的一个点。
type RoutePoint struct {
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z,omitempty"`
	SceneResID int32  `json:"sceneResId,omitempty"` // 跨场景路线时逐点标注
	NpcID      int64  `json:"npcId,omitempty"`      // 该点对应的 NPC/采集点(可选)
	Note       string `json:"note,omitempty"`       // 备注(如「第三个矿点」)
	Kind       string `json:"kind,omitempty"`       // gather / battle / waypoint
}

// MapRoute 是一条跑图路线。
type MapRoute struct {
	ID         int64        `json:"id"`
	Account    string       `json:"account"`
	Name       string       `json:"name"`
	Note       string       `json:"note,omitempty"`
	SceneResID int32        `json:"sceneResId"`
	LayerID    int32        `json:"layerId"`
	Kind       string       `json:"kind,omitempty"`
	Points     []RoutePoint `json:"points"`
	PointCount int          `json:"pointCount"`
	ShareCode  string       `json:"shareCode,omitempty"`
	Shared     bool         `json:"shared"`
	CreatedAt  int64        `json:"createdAt"`
	UpdatedAt  int64        `json:"updatedAt"`
}

// SaveMapRoute 新建或更新一条路线(带 ID 且属于该账号则更新,否则新建)。
// shareCodeArg 把分享码转成可安全写入唯一索引的值。
//
// map_route.share_code 上有 UNIQUE 索引（WHERE share_code IS NOT NULL），
// 但插入时如果直接绑空串 ""，空串**不是** NULL，partial index 照样生效 ——
// 于是第二条没有分享码的路线会撞 UNIQUE constraint failed，新建路线 100% 失败。
// 必须写成 NULL（nil），让 partial index 跳过它。
func shareCodeArg(code string) any {
	if code == "" {
		return nil
	}
	return code
}

func (s *Store) SaveMapRoute(r *MapRoute) error {
	pts, err := json.Marshal(r.Points)
	if err != nil {
		return err
	}
	now := time.Now().Unix()
	r.PointCount = len(r.Points)
	r.UpdatedAt = now

	if r.ID > 0 {
		// 只允许改自己的路线
		res, err := s.db.Exec(`UPDATE map_route SET name=?, note=?, scene_res_id=?, layer_id=?, kind=?,
			points=?, point_count=?, shared=?, updated_at=? WHERE id=? AND account=?`,
			r.Name, r.Note, r.SceneResID, r.LayerID, r.Kind, string(pts), r.PointCount, boolInt(r.Shared), now, r.ID, r.Account)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	}

	r.CreatedAt = now
	res, err := s.db.Exec(`INSERT INTO map_route(account, name, note, scene_res_id, layer_id, kind,
		points, point_count, share_code, shared, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		r.Account, r.Name, r.Note, r.SceneResID, r.LayerID, r.Kind,
		string(pts), r.PointCount, shareCodeArg(r.ShareCode), boolInt(r.Shared), now, now)
	if err != nil {
		return err
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// ListMapRoutes 列出某账号的路线;sceneResID 非 0 时只返回该场景的。
func (s *Store) ListMapRoutes(account string, sceneResID int32) ([]MapRoute, error) {
	q := `SELECT id, account, name, COALESCE(note,''), COALESCE(scene_res_id,0), COALESCE(layer_id,0),
		COALESCE(kind,''), points, COALESCE(point_count,0), COALESCE(share_code,''), COALESCE(shared,0),
		COALESCE(created_at,0), COALESCE(updated_at,0)
		FROM map_route WHERE account=?`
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

	var out []MapRoute
	for rows.Next() {
		var r MapRoute
		var pts string
		var shared int
		if err := rows.Scan(&r.ID, &r.Account, &r.Name, &r.Note, &r.SceneResID, &r.LayerID,
			&r.Kind, &pts, &r.PointCount, &r.ShareCode, &shared, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		r.Shared = shared != 0
		_ = json.Unmarshal([]byte(pts), &r.Points)
		out = append(out, r)
	}
	return out, rows.Err()
}

// MapRouteByID 取单条路线(不限账号,便于按 share_code 导入)。
func (s *Store) MapRouteByID(id int64) (*MapRoute, error) {
	var r MapRoute
	var pts string
	var shared int
	err := s.rdb.QueryRow(`SELECT id, account, name, COALESCE(note,''), COALESCE(scene_res_id,0),
		COALESCE(layer_id,0), COALESCE(kind,''), points, COALESCE(point_count,0),
		COALESCE(share_code,''), COALESCE(shared,0), COALESCE(created_at,0), COALESCE(updated_at,0)
		FROM map_route WHERE id=?`, id).
		Scan(&r.ID, &r.Account, &r.Name, &r.Note, &r.SceneResID, &r.LayerID, &r.Kind,
			&pts, &r.PointCount, &r.ShareCode, &shared, &r.CreatedAt, &r.UpdatedAt)
	if err != nil {
		return nil, err
	}
	r.Shared = shared != 0
	_ = json.Unmarshal([]byte(pts), &r.Points)
	return &r, nil
}

// MapRouteByCode 按分享码取路线(导入用)。
func (s *Store) MapRouteByCode(code string) (*MapRoute, error) {
	var id int64
	if err := s.rdb.QueryRow(`SELECT id FROM map_route WHERE share_code=?`, code).Scan(&id); err != nil {
		return nil, err
	}
	return s.MapRouteByID(id)
}

// DeleteMapRoute 删除自己的路线。
func (s *Store) DeleteMapRoute(account string, id int64) error {
	_, err := s.db.Exec(`DELETE FROM map_route WHERE id=? AND account=?`, id, account)
	return err
}

// SetMapRouteShare 设置分享码与公开状态(传空码表示取消分享)。
func (s *Store) SetMapRouteShare(account string, id int64, code string) error {
	shared := 0
	if code != "" {
		shared = 1
	}
	// 取消分享（code==空串）时必须写 NULL 而不是空串，否则空串会占住
	// share_code 上的 UNIQUE 索引，让之后新建的路线全部撞约束。见 shareCodeArg。
	_, err := s.db.Exec(`UPDATE map_route SET share_code=?, shared=?, updated_at=? WHERE id=? AND account=?`,
		shareCodeArg(code), shared, time.Now().Unix(), id, account)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
