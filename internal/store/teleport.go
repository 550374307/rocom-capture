package store

// 传送点持久化（二开）。
//
// 传送点来自 0x015c/0x0152 下发的世界地图入口，只在内存里会随服务重启丢失，
// 每次都要玩家重新传送才能恢复。落到表里就能跨重启复用。

// TeleportRow 是一个已解锁传送点。
type TeleportRow struct {
	CfgID int32 `json:"cfgId"`
	NpcID int32 `json:"npcId"`
	X     int32 `json:"x"`
	Y     int32 `json:"y"`
	Z     int32 `json:"z,omitempty"`
}

// SaveTeleports 全量覆盖某账号的传送点（每次下发都是全量）。
func (s *Store) SaveTeleports(account string, rows []TeleportRow) error {
	if account == "" || len(rows) == 0 {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM world_teleport WHERE account=?`, account); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT INTO world_teleport(account, cfg_id, npc_id, x, y, z)
		VALUES(?,?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(account, r.CfgID, r.NpcID, r.X, r.Y, r.Z); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadTeleports 读回某账号的传送点。
func (s *Store) LoadTeleports(account string) ([]TeleportRow, error) {
	rows, err := s.rdb.Query(`
		SELECT cfg_id, npc_id, x, y, z FROM world_teleport WHERE account=? ORDER BY cfg_id`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TeleportRow
	for rows.Next() {
		var r TeleportRow
		if err := rows.Scan(&r.CfgID, &r.NpcID, &r.X, &r.Y, &r.Z); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
