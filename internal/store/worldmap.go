package store

// 地名探索进度(精灵踪迹/露天对战/眠枭之星)——二开新增。
//
// 数据来自传送通知 0x015c 的 world_map_info.layered_world_map_explore_info,
// 每行 {npc_id, belong_camp, got, total}。belong_camp 是地名/营地的区划,
// npc_id 经 WORLD_EXPLORING_STATISTIC_CONF 归类到统计类型(眠枭之星/露天对战/智慧树苗/精灵踪迹)。
// 客户端大地图上点地名弹出窗口就是按这两列聚合的。

// WorldMapExploreRow 是一行探索进度。
type WorldMapExploreRow struct {
	NPCID uint32 `json:"npcId"`
	Camp  uint32 `json:"camp"`
	Got   int32  `json:"got"`
	Total int32  `json:"total"`
}

// SetWorldMapExplore 全量覆盖本账号的探索进度(传送时下发的都是全量,替换而非合并)。
func (s *Store) SetWorldMapExplore(account string, rows []WorldMapExploreRow) error {
	// DELETE 与 INSERT 必须在同一事务里。
	// 早前两者各自 autocommit，中间进程被 kill / 磁盘满 / 约束冲突就会留下**空表**，
	// 而这张表的数据源（0x015c 传送通知）只有下次进游戏才重发 —— 等于进度全丢。
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM worldmap_explore WHERE account=?`, account); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO worldmap_explore(account,npc_id,camp,got,total) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(account, r.NPCID, r.Camp, r.Got, r.Total); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// WorldMapExplore 返回本账号全部探索进度(按 npc_id, camp 排序)。
func (s *Store) WorldMapExplore(account string) ([]WorldMapExploreRow, error) {
	rows, err := s.rdb.Query(`SELECT npc_id,camp,got,total FROM worldmap_explore WHERE account=? ORDER BY npc_id,camp`, account)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorldMapExploreRow
	for rows.Next() {
		var r WorldMapExploreRow
		if err := rows.Scan(&r.NPCID, &r.Camp, &r.Got, &r.Total); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
