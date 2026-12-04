package store

// 战斗回合快照(二开新增)。
//
// battle_log 只在进场(0x1316)时建一行,回合过程完全没有落库;这导致 Web 上只能看到
// 「敌方是谁」,看不到「第几回合打了什么」。本文件补上逐回合持久化:
// 每收到一条 0x131a BATTLE_ROUND_START_NOTIFY 就追加一行,raw 存解密后的原始字节。
//
// 为什么不在这里解析成结构化字段:伤害/技能的字段布局在逆向中还会变,先存原文
// 保证不丢信息;解析交给 battle-research 的工具按最新理解离线做。

// BattleRound 是一个回合的原始快照。
type BattleRound struct {
	ID        int64 `json:"id"`
	Round     int32 `json:"round"`
	StateType int32 `json:"stateType"`
	RawLen    int   `json:"rawLen"`
	UpdatedAt int64 `json:"updatedAt"`
	// Raw 只在按单条取时返回。
	Raw []byte `json:"-"`
}

// AddBattleRound 追加一个回合快照。battleRow 是 battle_log.id(0 表示还未知,仍记下以便后续补)。
func (sc *Scoped) AddBattleRound(battleRow int64, battleID string, round, stateType int32, raw []byte, now int64) error {
	_, err := sc.db.Exec(`INSERT INTO battle_round(account,battle_row,battle_id,round,state_type,raw,updated_at)
VALUES(?,?,?,?,?,?,?)`, sc.account, battleRow, battleID, round, stateType, raw, now)
	return err
}

// AdoptOrphanRounds 把 battle_row=0 的孤儿回合补到真正的 battle 行上。
//
// AddBattleRound 允许 battleRow=0（battle_log 写库失败时），注释说「仍记下以便后续补」，
// 但全项目没有任何一条 UPDATE 去做这件事 —— 这些行 ListBattleRounds 永远查不到，
// 只能靠 BattleRoundByID 单条翻。这里按 (account, battle_id) 回填。
func (sc *Scoped) AdoptOrphanRounds() (int64, error) {
	res, err := sc.db.Exec(`UPDATE battle_round SET battle_row = (
    SELECT b.id FROM battle_log b
    WHERE b.account = battle_round.account AND b.battle_id = battle_round.battle_id
    ORDER BY b.id DESC LIMIT 1)
WHERE account=? AND battle_row=0 AND battle_id IS NOT NULL AND battle_id != ''
  AND EXISTS (SELECT 1 FROM battle_log b
              WHERE b.account = battle_round.account AND b.battle_id = battle_round.battle_id)`, sc.account)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ListBattleRounds 返回某场战斗的全部回合(按回合号升序),不含 raw。
func (sc *Scoped) ListBattleRounds(battleRow int64) ([]*BattleRound, error) {
	rows, err := sc.rdb.Query(`SELECT id,round,state_type,length(raw),updated_at
FROM battle_round WHERE account=? AND battle_row=? ORDER BY round, id`, sc.account, battleRow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*BattleRound
	for rows.Next() {
		var b BattleRound
		if err := rows.Scan(&b.ID, &b.Round, &b.StateType, &b.RawLen, &b.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, &b)
	}
	return out, rows.Err()
}

// BattleRoundByID 取单个回合的原始字节(供离线解析)。
func (sc *Scoped) BattleRoundByID(id int64) (*BattleRound, error) {
	var b BattleRound
	err := sc.rdb.QueryRow(`SELECT id,round,state_type,raw,updated_at
FROM battle_round WHERE account=? AND id=?`, sc.account, id).
		Scan(&b.ID, &b.Round, &b.StateType, &b.Raw, &b.UpdatedAt)
	if err != nil {
		return nil, err
	}
	b.RawLen = len(b.Raw)
	return &b, nil
}
