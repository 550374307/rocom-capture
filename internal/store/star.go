package store

import "time"

// 眠枭之星收集状态(见 docs/map.md 4):未确认(无行)/未收集/已收集。
const (
	StarUncollected = 1 // 收到过该刷新点的 NPC 实体 ⇒ 还在原地,未收集
	StarCollected   = 2 // 玩家走近了却没有该实体 ⇒ 已收集(已收集的星星服务器不刷)
)

// SetStarStates 批量记录星星刷新点的收集状态(按账号 upsert)。
func (s *Store) SetStarStates(account string, states map[int32]int) error {
	if len(states) == 0 {
		return nil
	}
	now := time.Now().Unix()
	rows := make([][]any, 0, len(states))
	for rid, st := range states {
		rows = append(rows, []any{account, rid, st, now})
	}
	return execBatch(s.db, `INSERT INTO star_state(account, refresh_id, state, updated_at) VALUES(?,?,?,?)
		ON CONFLICT(account, refresh_id) DO UPDATE SET state=excluded.state, updated_at=excluded.updated_at`, rows)
}

// StarStates 返回某账号已确认的星星状态(刷新点 id -> 状态)。
func (s *Store) StarStates(account string) map[int32]int {
	out := map[int32]int{}
	rows, err := s.rdb.Query(`SELECT refresh_id, state FROM star_state WHERE account=?`, account)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var rid int32
		var st int
		if rows.Scan(&rid, &st) == nil {
			out[rid] = st
		}
	}
	return out
}

// ZoneProgressRow 是某账号某区域某类星星的收集进度(服务器口径)。
type ZoneProgressRow struct {
	Camp  int32 `json:"camp"`
	NpcID int32 `json:"npc"`
	Got   int32 `json:"got"`
	Total int32 `json:"tot"`
}

// SetStarZones 覆盖写入某账号的按区域收集进度(进场景包每次都给全量)。
// 注意:必须是「删旧插新」而非 upsert——服务器每次下发全量,但账号换设备/重登时
// 不同 npc 的条目会变(比如某营地从 5 个 npc 变 3 个),upsert 会把已不存在的
// 旧条目残留下来,聚合 got/total 时被重复计数(实测 140147 因此从 7/7 算成 7/14)。
func (s *Store) SetStarZones(account string, rows []ZoneProgressRow) error {
	if len(rows) == 0 {
		return nil
	}
	now := time.Now().Unix()
	// 同 SetWorldMapExplore：DELETE 与 INSERT 必须原子，
	// 否则中途失败会留下空表，而 star_zone 的数据源只有下次进游戏才重发。
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM star_zone WHERE account=?`, account); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO star_zone(account, camp, npc_id, got, total, updated_at) VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(account, r.Camp, r.NpcID, r.Got, r.Total, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// StarZones 返回某账号的按区域收集进度。
func (s *Store) StarZones(account string) []ZoneProgressRow {
	var out []ZoneProgressRow
	rows, err := s.rdb.Query(`SELECT camp, npc_id, got, total FROM star_zone WHERE account=?`, account)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var r ZoneProgressRow
		if rows.Scan(&r.Camp, &r.NpcID, &r.Got, &r.Total) == nil {
			out = append(out, r)
		}
	}
	return out
}
