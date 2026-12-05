package store

// 静态采集点状态(二开新增)。
//
// 与 star_state 同思路, 对象换成 wiki_poi.json 里的 wt_gather 点位(3932 个, 坐标固定)。
// 采集点与眠枭之星一样是静态刷新: 未采集时服务器在 AOI 内下发 NPC 实体,
// 采走后不再下发。所以「走进判定圈却没收到该点实体」⇒ 已采集。
//
// 键用 (account, scene_res_id, x, y) 而非单 id: wiki 点位没有稳定 id,
// 只能用它自己的世界坐标做身份(厘米整数, 天然唯一)。

import "time"

// 采集点状态取值(与 star_state 一致, 前端同一套渲染)
const (
	GatherUnknown   = 0 // 未确认(没走到过判定圈)
	GatherUnpicked  = 1 // 未采集(收到过该点实体)
	GatherCollected = 2 // 已采集(走进判定圈却无实体)
)

// GatherPointState 是一个静态采集点的状态。
type GatherPointState struct {
	SceneResID int32 `json:"sceneResId"`
	CfgID      int32 `json:"cfgId,omitempty"` // 配上 NPC_CONF 时填, 便于脚本按类型筛
	X          int32 `json:"x"`
	Y          int32 `json:"y"`
	State      int   `json:"state"`
}

// SetGatherPointStates 批量记录静态采集点状态(按账号 upsert)。
func (s *Store) SetGatherPointStates(account string, pts []GatherPointState) error {
	if account == "" || len(pts) == 0 {
		return nil
	}
	now := time.Now().Unix()
	rows := make([][]any, 0, len(pts))
	for _, p := range pts {
		rows = append(rows, []any{account, p.SceneResID, p.CfgID, p.X, p.Y, p.State, now})
	}
	return execBatch(s.db, `INSERT INTO gather_point_state(account, scene_res_id, cfg_id, x, y, state, updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(account, scene_res_id, x, y) DO UPDATE SET
		  cfg_id=excluded.cfg_id, state=excluded.state, updated_at=excluded.updated_at`, rows)
}

// GatherPointStates 返回某账号某场景已确认的静态采集点状态。
// sceneResID=0 表示全部场景。
func (s *Store) GatherPointStates(account string, sceneResID int32) []GatherPointState {
	out := []GatherPointState{}
	q := `SELECT scene_res_id, COALESCE(cfg_id,0), x, y, state FROM gather_point_state WHERE account=?`
	args := []any{account}
	if sceneResID != 0 {
		q += ` AND scene_res_id=?`
		args = append(args, sceneResID)
	}
	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var p GatherPointState
		if rows.Scan(&p.SceneResID, &p.CfgID, &p.X, &p.Y, &p.State) == nil {
			out = append(out, p)
		}
	}
	return out
}
