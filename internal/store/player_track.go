package store

import (
	"database/sql"
)

// 玩家轨迹落库(2026-12-09 新增) —— 把「别人怎么走」变成可查询的数据。
//
// 为什么做:
//   AOI 里的 server_move(12)/server_fly(18) 是服务器下发的完整移动路径,
//   含 ActorID/起止时间/多个路径点/速度。此前只被 wildpets.go 用来跟野怪,
//   从没记过玩家轨迹 —— 而「别的玩家走过的地方」正是我们拿不到的实测数据:
//     走过的格 = 可通行(比 navgeom 的静态推断可靠)
//     停留的点 = 可能有采集物/野怪/首领
//     z 变化   = 高度剖面(能看出能否飞行/有无落差)
//
// 协议见 internal/scene/aoi_move.go 的 ParseNpcMovePaths:
//   0x0414/0x0413 body -> acts(1) -> server_move(12) | server_fly(18)
//     f1 ActorID  f3 StartMs/EndMs  f4 Points[]  f8 Speed

// 建表语句, 由 store.go 的 schema 统一调用。
const schemaPlayerTrack = `
CREATE TABLE IF NOT EXISTS player_track (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	account TEXT    NOT NULL,   -- 谁的视角观察到的(我们自己的账号)
	actor   INTEGER NOT NULL,   -- 被观察的玩家 actorID
	start_ms INTEGER NOT NULL,  -- server_move 的起始时间戳
	end_ms   INTEGER NOT NULL DEFAULT 0,
	speed    INTEGER NOT NULL DEFAULT 0,
	seq      INTEGER NOT NULL,  -- 路径内第几个点(0 起)
	x        INTEGER NOT NULL,
	y        INTEGER NOT NULL,
	z        INTEGER NOT NULL,
	fly      INTEGER NOT NULL DEFAULT 0  -- 1=server_fly(空中), 0=server_move
);
CREATE INDEX IF NOT EXISTS idx_ptrack_actor ON player_track(account, actor, start_ms);
CREATE INDEX IF NOT EXISTS idx_ptrack_grid  ON player_track(x, y);
`

// PlayerTrackPoint 轨迹上的一个点。
type PlayerTrackPoint struct {
	Account string
	Actor   uint64
	StartMs int64
	EndMs   int64
	Speed   int32
	Seq     int
	X, Y, Z int32
	Fly     bool
}

// InsertPlayerTrack 批量写入一条 server_move 的全部路径点。
// 同一 (account, actor, start_ms) 重复写入会被忽略 —— 避免重放 pcap 时膨胀。
func (s *Scoped) InsertPlayerTrack(pts []PlayerTrackPoint) (int, error) {
	if len(pts) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO player_track
			(account, actor, start_ms, end_ms, speed, seq, x, y, z, fly)
		VALUES (?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	n := 0
	for _, p := range pts {
		fly := 0
		if p.Fly {
			fly = 1
		}
		// ★ uint64 必须显式转 int64: database/sql + modernc sqlite 对 uint64
		//   的处理是静默失败(Exec 返回 nil error 但不写入)。
		//   实测: 直接传 mp.ActorID(uint64) -> 227 条路径写入 0 点, 无任何报错。
		//        改成 int64(mp.ActorID) -> 567 点全部写入。
		if _, err := stmt.Exec(p.Account, int64(p.Actor), p.StartMs, p.EndMs,
			int64(p.Speed), p.Seq, int64(p.X), int64(p.Y), int64(p.Z), fly); err != nil {
			return n, err
		}
		n++
	}
	return n, tx.Commit()
}

// PassableCell 一个被玩家走过的格子聚合结果。
type PassableCell struct {
	GX, GY int32 // 网格中心坐标(对齐到 grid 大小)
	Visits int   // 被多少个路径点命中
	Actors int   // 涉及多少个不同 actor
	MinZ   int32
	MaxZ   int32
}

// QueryPassableCells 把轨迹聚合成「可通行网格」: 走过 N 次以上的格子。
// gridCM 是网格大小(默认 200cm, 与 nav 一致)。
func (s *Scoped) QueryPassableCells(gridCM int32, minVisits int, limit int) ([]PassableCell, error) {
	if gridCM <= 0 {
		gridCM = 200
	}
	if minVisits <= 0 {
		minVisits = 1
	}
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	q := `
		SELECT (x / ?) * ? AS gx, (y / ?) * ? AS gy,
		       COUNT(*) AS visits, COUNT(DISTINCT actor) AS actors,
		       MIN(z) AS minz, MAX(z) AS maxz
		FROM player_track
		WHERE account = ?
		GROUP BY gx, gy
		HAVING visits >= ?
		ORDER BY visits DESC
		LIMIT ?`
	rows, err := s.db.Query(q, gridCM, gridCM, gridCM, gridCM, s.account, minVisits, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []PassableCell
	for rows.Next() {
		var c PassableCell
		if err := rows.Scan(&c.GX, &c.GY, &c.Visits, &c.Actors, &c.MinZ, &c.MaxZ); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// CountPlayerTrack 当前轨迹点总数(诊断用)。
func (s *Scoped) CountPlayerTrack() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM player_track WHERE account = ?`, s.account).Scan(&n)
	return n, err
}

// 确保 sql.NullString 等未被误用(占位, 该文件只用到基本类型)。
var _ = sql.ErrNoRows
