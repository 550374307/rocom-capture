package store

import (
	"database/sql"
)

// 魔力值(角色血量)落库(2026-12-09 接入)。
//
// 协议见 internal/scene/subrolehp.go:
//   0x0208 ZoneSubRoleHpReq  f1=变化量 f2=原因 f3=半伤
//   0x0415 复活传送(用于确认摔死)
//
// 实测规律(50 条 0x0208 + 9 条 0x0415):
//   sub_val=6 且 3 秒内有 0x0415 = 摔死(6/6 命中)
//   sub_val=0 心跳 / 1 轻伤 / 3~5 中等
//
// **限制**: 协议只报变化量, 不含当前血量。
// 要算当前值必须有已知基准(魔力之源回满)后累加。

// 建表语句, 由 store.go 的 schema 统一调用。
const schemaMagicHp = `
CREATE TABLE IF NOT EXISTS magic_hp (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	account   TEXT    NOT NULL,
	at_ms     INTEGER NOT NULL,
	sub_val   INTEGER NOT NULL,   -- 变化量: 6=摔死, 1=轻伤, 0=心跳
	sub_reason INTEGER NOT NULL DEFAULT 0,
	half_injure INTEGER NOT NULL DEFAULT 0,
	death     INTEGER NOT NULL DEFAULT 0  -- 1=确认摔死(有复活包配对)
);
CREATE INDEX IF NOT EXISTS idx_magic_hp_acc ON magic_hp(account, at_ms);
`

// MagicHpRow 一条魔力值变化记录。
type MagicHpRow struct {
	AtMs      int64
	SubVal    int64
	SubReason int32
	HalfInjure bool
	Death     bool
}

// AppendMagicHp 落一条魔力值变化。
func (s *Store) AppendMagicHp(account string, atMs int64, r MagicHpRow) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.Exec(
		`INSERT INTO magic_hp (account, at_ms, sub_val, sub_reason, half_injure, death)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		account, atMs, r.SubVal, r.SubReason, boolInt(r.HalfInjure), boolInt(r.Death))
	return err
}

// MarkMagicHpDeath 把最近一条 0x0208 标成摔死(收到复活包时补标)。
// 返回受影响行数。
func (s *Store) MarkMagicHpDeath(account string, sinceMs int64) (int64, error) {
	if s == nil || s.db == nil {
		return 0, nil
	}
	res, err := s.db.Exec(
		`UPDATE magic_hp SET death = 1
		 WHERE account = ? AND at_ms >= ? AND (sub_val >= 6 OR sub_val < 0)`,
		account, sinceMs)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// MagicHpStats 魔力值统计。
type MagicHpStats struct {
	Total     int   `json:"total"`
	Deaths    int   `json:"deaths"`
	Injuries  int   `json:"injuries"`
	Heartbeat int   `json:"heartbeat"`
	LastAtMs  int64 `json:"lastAtMs"`
}

// StatsMagicHp 汇总该账号的魔力值事件。
func (s *Store) StatsMagicHp(account string) (MagicHpStats, error) {
	var st MagicHpStats
	if s == nil || s.db == nil {
		return st, nil
	}
	row := s.db.QueryRow(`
		SELECT COUNT(*),
		       SUM(CASE WHEN death = 1 THEN 1 ELSE 0 END),
		       SUM(CASE WHEN death = 0 AND sub_val > 0 THEN 1 ELSE 0 END),
		       SUM(CASE WHEN sub_val = 0 THEN 1 ELSE 0 END),
		       COALESCE(MAX(at_ms), 0)
		FROM magic_hp WHERE account = ?`, account)
	var d, inj, hb sql.NullInt64
	if err := row.Scan(&st.Total, &d, &inj, &hb, &st.LastAtMs); err != nil {
		return st, err
	}
	st.Deaths = int(d.Int64)
	st.Injuries = int(inj.Int64)
	st.Heartbeat = int(hb.Int64)
	return st, nil
}

// ListMagicHp 最近的魔力值记录(倒序)。
func (s *Store) ListMagicHp(account string, limit int) ([]MagicHpRow, error) {
	if s == nil || s.db == nil {
		return nil, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT at_ms, sub_val, sub_reason, half_injure, death
		FROM magic_hp WHERE account = ? ORDER BY at_ms DESC LIMIT ?`, account, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MagicHpRow
	for rows.Next() {
		var r MagicHpRow
		var hf, dt int
		if err := rows.Scan(&r.AtMs, &r.SubVal, &r.SubReason, &hf, &dt); err != nil {
			return out, err
		}
		r.HalfInjure = hf != 0
		r.Death = dt != 0
		out = append(out, r)
	}
	return out, rows.Err()
}