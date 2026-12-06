package store

import (
	"database/sql"
	"strings"
)

// 投掷（丢球）统计。
//
// 每发球记一行（0x0200 BEGIN_THROW_REQ），供 Web 角色页显示：
//   - 丢了多少发
//   - 用了什么球（item_conf_id + BAG_ITEM_CONF 的名字）
//   - 频率（相邻两发的间隔）
//   - 成功率（0x0201 ret_code）
//
// 为什么逐发落库而不是只存计数器：要看「最近 N 发的频率分布」和
// 「哪几发失败」，聚合值做不到。量也不大（实测手动连丢 51 发/轮）。

// ThrowLog 是一发球的记录。
type ThrowLog struct {
	Account    string `json:"account"`
	Seq        int64  `json:"seq"`     // 自增，客户端不需要
	ThrowID    int32  `json:"throwId"` // 协议里的 throw_id（同会话单调递增）
	ItemConfID int32  `json:"itemConfId"`
	ItemName   string `json:"itemName"` // BAG_ITEM_CONF 查出来的名字，运行时补
	Gid        int32  `json:"gid"`
	ThrowType  int32  `json:"throwType"`
	RetCode    int32  `json:"retCode"` // -1 = 没等到响应
	Ok         bool   `json:"ok"`
	GapMs      int64  `json:"gapMs"` // 距上一发的间隔；0 = 本会话第一发
	AtMs       int64  `json:"atMs"`  // 服务器时刻

	// 命中信息: 只有真正命中精灵的球才有(来自 0x0206 ProcessThrowReq)。
	// 空投时这些字段保持零值, 前端据此区分「空投」与「命中」。
	TargetNpcID   int64  `json:"targetNpcId"`
	TargetConfID  int32  `json:"targetConfId"`  // 精灵配置 id
	TargetSpecies string `json:"targetSpecies"` // 精灵名(运行时查)
	TargetLevel   int32  `json:"targetLevel"`   // 目标等级(运行时查)
	TargetX       int32  `json:"targetX"`       // 目标世界坐标 cm
	TargetY       int32  `json:"targetY"`
	TargetZ       int32  `json:"targetZ"`
	HasTarget     bool   `json:"hasTarget"`  // 是否命中(有 0x0206)
	IsBackStab    bool   `json:"isBackStab"` // 是否背刺
	Caught        bool   `json:"caught"`     // 是否捕捉成功(有 0x1982)
	// Broken 命中精灵但捕获失败(球破碎消失); 未命中的球会回背包, 不算碎。
	Broken        bool   `json:"broken"`

	// 丢精灵时的编队位置(2026-12-06 补): 数据来自 pet_team 表,
	// 由 pipeline/pets.go 的 ParseTeams 在登录/换队时刷入。
	// TeamIdx 是第几队(0-2), TeamPos 是队内第几位(0-5); 非编队精灵为 -1。
	PetTeamIdx int32 `json:"petTeamIdx"`
	PetTeamPos int32 `json:"petTeamPos"`
	// CaughtNpcID 是 0x1982 里带的被捕捉精灵实体 id(不是 gid)。
	CaughtNpcID int64 `json:"caughtNpcId"`
	// CamYaw/CamPitch: camera heading at throw moment (from last ctrl_rot snapshot).
	CamYaw   float64 `json:"camYaw"`
	CamPitch float64 `json:"camPitch"`
}

// AppendThrow 落一行投掷记录，并算出与上一发的间隔。
//
// gap 用服务器时刻（m.Time）算，不用本机时钟 —— 后者会被抓包落库延迟污染。
func (sc *Scoped) AppendThrow(t *ThrowLog) error {
	var prev int64
	err := sc.rdb.QueryRow(
		`SELECT at_ms FROM throw_log WHERE account=? ORDER BY seq DESC LIMIT 1`,
		sc.account).Scan(&prev)
	if err == nil && prev > 0 && t.AtMs > prev {
		t.GapMs = t.AtMs - prev
	} else {
		t.GapMs = 0
	}
	_, err = sc.db.Exec(`INSERT INTO throw_log
(account, throw_id, item_conf_id, item_name, gid, throw_type, ret_code, ok, gap_ms, at_ms,
 pet_team_idx, pet_team_pos, cam_yaw, cam_pitch)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		sc.account, t.ThrowID, t.ItemConfID, t.ItemName, t.Gid, t.ThrowType,
		t.RetCode, b2i(t.Ok), t.GapMs, t.AtMs, t.PetTeamIdx, t.PetTeamPos, t.CamYaw, t.CamPitch)
	return err
}

// SetThrowRetCode 用响应包补上最近一发的 ret_code。
//
// 0x0201 只带 throw_id 与 ret_code，靠 throw_id 对齐到刚落的行。
func (sc *Scoped) SetThrowRetCode(throwID int32, retCode int32, ok bool) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET ret_code=?, ok=?
WHERE account=? AND throw_id=?`,
		retCode, b2i(ok), sc.account, throwID)
	return err
}

// ListThrows 返回最近的投掷记录（倒序）。
func (sc *Scoped) ListThrows(limit int) ([]*ThrowLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := sc.rdb.Query(`SELECT throw_id, item_conf_id, item_name, gid, throw_type,
ret_code, ok, gap_ms, at_ms,
target_npc_id, target_conf_id, target_species, target_level,
target_x, target_y, target_z, has_target, is_back_stab, caught, broken,
pet_team_idx, pet_team_pos, caught_npc_id, cam_yaw, cam_pitch
FROM throw_log WHERE account=? ORDER BY seq DESC LIMIT ?`,
		sc.account, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ThrowLog
	for rows.Next() {
		var t ThrowLog
		var bt, bs, ca, bk int
		t.Account = sc.account
		var okInt int
		var name sql.NullString
		// item_name 是 NULL 时不能直接 Scan 进 string —— 那会报错，
		// 而循环里的 continue 会把它变成「静默返回 0 行」（2026-12-06 踩过：
		// 接口一直 total=0，其它表接口正常，误导排查很久）。
		if err := rows.Scan(&t.ThrowID, &t.ItemConfID, &name, &t.Gid,
			&t.ThrowType, &t.RetCode, &okInt, &t.GapMs, &t.AtMs, &t.TargetNpcID, &t.TargetConfID, &t.TargetSpecies, &t.TargetLevel, &t.TargetX, &t.TargetY, &t.TargetZ, &bt, &bs, &ca, &bk,
			&t.PetTeamIdx, &t.PetTeamPos, &t.CaughtNpcID, &t.CamYaw, &t.CamPitch); err != nil {
			continue
		}
		t.ItemName = name.String
		t.Ok = okInt != 0
		t.HasTarget = bt != 0
		t.IsBackStab = bs != 0
		t.Caught = ca != 0
		t.Broken = bk != 0
		out = append(out, &t)
	}
	return out, nil
}

// ThrowStats 是投掷统计汇总。
type ThrowStats struct {
	Total     int             `json:"total"`   // 总发数
	OkCount   int             `json:"okCount"` // ret_code=0 的
	FailCount int             `json:"failCount"`
	ByItem    []ThrowItemStat `json:"byItem"` // 按球种分组
	// 命中/捕获(2026-12-06 补): HasTarget 来自 0x0206 ProcessThrowReq,
	// Caught 来自 0x1982 ThrowCatchFinish。空投时两者都不计。
	HitCount    int          `json:"hitCount"`
	// MissCount 未捕获数(发了但没抓到)。与 CaughtCount 互补, 合计等于 Total。
	MissCount   int          `json:"missCount"`
	CaughtCount int          `json:"caughtCount"`
	// BrokenCount 碎球数: 命中精灵但捕获失败, 球破碎消失。
	BrokenCount int          `json:"brokenCount"`
	BackStabN   int          `json:"backStabCount"`
	Gaps        ThrowGapStat `json:"gaps"` // 间隔分布
	FirstAtMs   int64        `json:"firstAtMs"`
	LastAtMs    int64        `json:"lastAtMs"`
}

// ThrowItemStat 是按球种的统计。
type ThrowItemStat struct {
	ItemConfID int32  `json:"itemConfId"`
	ItemName   string `json:"itemName"`
	Count      int    `json:"count"`      // 投掷总次数
	Hit        int    `json:"hit"`        // 命中精灵次数
	Caught     int    `json:"caught"`     // 捕获成功次数
	Broken     int    `json:"broken"`     // 命中但捕获失败(碎球)次数
}

// ThrowGapStat 是间隔分布（毫秒）。
type ThrowGapStat struct {
	Count  int     `json:"count"` // 有效样本数（gap>0）
	Min    int64   `json:"min"`
	Median int64   `json:"median"`
	Max    int64   `json:"max"`
	Avg    int64   `json:"avg"`
	PerMin float64 `json:"perMin"` // 折合 每分钟发数
}

// StatsThrows 汇总最近 window 条记录（window<=0 表示全部）。
func (sc *Scoped) StatsThrows(window int) (*ThrowStats, error) {
	where := `account=?`
	args := []any{sc.account}
	if window > 0 {
		// 取最近 window 条：先按 seq 倒序取子集
		where += ` AND seq > (SELECT COALESCE(MAX(seq),0)-? FROM throw_log WHERE account=?)`
		args = append(args, window, sc.account)
	}
	rows, err := sc.rdb.Query(`SELECT item_conf_id, item_name, ret_code, ok, gap_ms, at_ms,
has_target, is_back_stab, caught, broken
FROM throw_log WHERE `+where+` ORDER BY seq`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	st := &ThrowStats{}
	byItem := map[int32]*ThrowItemStat{}
	var gaps []int64
	for rows.Next() {
		var item int32
		var name sql.NullString
		var retCode, okInt int
		var gap, at int64
		var ht, bs, ca, bk int
		if err := rows.Scan(&item, &name, &retCode, &okInt, &gap, &at, &ht, &bs, &ca, &bk); err != nil {
			continue
		}
		st.Total++
		if okInt != 0 {
			st.OkCount++
		} else {
			st.FailCount++
		}
		// item_conf_id=0 是丢出编队精灵, 不是球 —— 不进球种统计。
		if item != 0 {
			b := byItem[item]
			if b == nil {
				b = &ThrowItemStat{ItemConfID: item, ItemName: name.String}
				byItem[item] = b
			}
			b.Count++
			// 命中 = 抓到了 或 碎了(两者都说明打到了精灵)。
			// has_target 来自 0x0206, 实测几乎不出现, 不能当命中的判据。
			if ca != 0 || bk != 0 {
				b.Hit++
			}
			if ca != 0 {
				b.Caught++
			}
			if bk != 0 {
				b.Broken++
			}
		}
		if gap > 0 {
			gaps = append(gaps, gap)
		}
		if bk != 0 {
			st.BrokenCount++
		}
		if ca == 0 && bk == 0 {
			st.MissCount++
		}
		if ht != 0 {
			st.HitCount++
		}
		if bs != 0 {
			st.BackStabN++
		}
		if ca != 0 {
			st.CaughtCount++
		}
		if st.FirstAtMs == 0 || at < st.FirstAtMs {
			st.FirstAtMs = at
		}
		if at > st.LastAtMs {
			st.LastAtMs = at
		}
	}
	for _, b := range byItem {
		st.ByItem = append(st.ByItem, *b)
	}
	// 按次数降序
	for i := 0; i < len(st.ByItem); i++ {
		for j := i + 1; j < len(st.ByItem); j++ {
			if st.ByItem[j].Count > st.ByItem[i].Count {
				st.ByItem[i], st.ByItem[j] = st.ByItem[j], st.ByItem[i]
			}
		}
	}
	if len(gaps) > 0 {
		sortInt64(gaps)
		var sum int64
		for _, g := range gaps {
			sum += g
		}
		st.Gaps = ThrowGapStat{
			Count: len(gaps), Min: gaps[0], Max: gaps[len(gaps)-1],
			Median: gaps[len(gaps)/2], Avg: sum / int64(len(gaps)),
		}
		if st.Gaps.Avg > 0 {
			st.Gaps.PerMin = 60000.0 / float64(st.Gaps.Avg)
		}
	}
	return st, nil
}

func sortInt64(a []int64) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

// SetThrowRetCodeLatest 回填最近一行的 ret_code（拿不到 throw_id 时的退路）。
func (sc *Scoped) SetThrowRetCodeLatest(retCode int32, ok bool) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET ret_code=?, ok=?
WHERE seq=(SELECT MAX(seq) FROM throw_log WHERE account=?)`,
		retCode, b2i(ok), sc.account)
	return err
}

// ensureThrowColumns 给已存在的 throw_log 补列(老库升级用)。
//
// SQLite 的 ALTER TABLE ADD COLUMN 不支持 IF NOT EXISTS, 重复执行会报
// "duplicate column name", 这里靠忽略错误来实现幂等。
func (s *Store) ensureThrowColumns() {
	cols := []string{
		"target_npc_id INTEGER DEFAULT 0",
		"target_conf_id INTEGER DEFAULT 0",
		"target_species TEXT DEFAULT ''",
		"target_level INTEGER DEFAULT 0",
		"target_x INTEGER DEFAULT 0",
		"target_y INTEGER DEFAULT 0",
		"target_z INTEGER DEFAULT 0",
		"has_target INTEGER DEFAULT 0",
		"is_back_stab INTEGER DEFAULT 0",
		"caught INTEGER DEFAULT 0",
		"pet_team_idx INTEGER DEFAULT -1",
		"pet_team_pos INTEGER DEFAULT -1",
		"caught_npc_id INTEGER DEFAULT 0",
		"fly_distance INTEGER DEFAULT 0",
		"end_x INTEGER DEFAULT 0",
		"end_y INTEGER DEFAULT 0",
		"end_z INTEGER DEFAULT 0",
		"cam_yaw REAL DEFAULT 0",
		"cam_pitch REAL DEFAULT 0",
	}
	for _, c := range cols {
		// 已存在时报 duplicate column name, 忽略即可
		_, _ = s.db.Exec("ALTER TABLE throw_log ADD COLUMN " + c)
	}
}

// SetThrowTarget 把 0x0206 解析出的命中信息回填到对应 throw_id 的行。
//
// 为什么按 throw_id 回填而不是新插一行: 0x0200 已经落了「投出」记录,
// 0x0206 是同一发球的「命中结果」, 两者是同一事件的两个阶段。
func (sc *Scoped) SetThrowTarget(throwID int64, t TargetInfo) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET
		target_npc_id=?, target_conf_id=?, target_species=?, target_level=?,
		target_x=?, target_y=?, target_z=?, has_target=1, is_back_stab=?,
		fly_distance=?, end_x=?, end_y=?, end_z=?
		WHERE account=? AND throw_id=?`,
		t.NpcID, t.ConfID, t.Species, t.Level,
		t.X, t.Y, t.Z, boolInt(t.IsBackStab),
		t.FlyDistance, t.EndX, t.EndY, t.EndZ, sc.account, throwID)
	return err
}

// SetThrowFly 回填某发球的飞行距离与落点(空投也调用)。
//
// 0x0202 的 fly_distance 是球种射程的实测数据源, 不依赖是否命中目标。
func (sc *Scoped) SetThrowFly(throwID int64, fly int32, ex, ey, ez int32) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET fly_distance=?, end_x=?, end_y=?, end_z=?
		WHERE account=? AND throw_id=?`, fly, ex, ey, ez, sc.account, throwID)
	return err
}

// MarkThrowCaught 标记某发球捕捉成功(收到 0x1982), 并记下被捕捉的精灵实体 id。
//
// npcID 是精灵的实体 id(不是 gid), 可用于追查是哪只野生精灵; 为 0 表示包里没带。
func (sc *Scoped) MarkThrowCaught(throwID int64, npcID int64) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET caught=1, caught_npc_id=?
		WHERE account=? AND throw_id=?`, npcID, sc.account, throwID)
	return err
}

// TargetInfo 是回填用的目标信息(由 pipeline 从 ThrowTargetNpcInfo 转换)。
type TargetInfo struct {
	NpcID      int64
	ConfID     int32
	Species    string
	Level      int32
	X, Y, Z    int32
	IsBackStab bool
	// FlyDistance 是 0x0202 的 fly_distance(场7): 球的实际飞行距离,
	// 实测 = 角色到落点的直线距离(差一个球出手点)。球种射程研究的关键数据。
	FlyDistance      int32
	EndX, EndY, EndZ int32
}

// BackfillCaught 把一次成功捕捉的目标信息写到最近一发的投掷记录上。
//
// 为什么是「最近一发」: throw_catch_notify(0x0414 的 field 173) 只有实体 actor_id,
// 没有 throw_id, 无法直接对上。但同一时刻天上只有一发球在飞, 所以取 seq 最大的那发即可。
//
// 同时做两件事:
//
//	① 填 target_* 字段(精灵 id/配置/名字/等级/坐标), 让前端能显示「捉到了什么」
//	② 置 caught=1(即使 0x1982 没来也能标记成功 —— 实测 0x1982 因为前导填充曾长期失效)
func (sc *Scoped) BackfillCaught(t TargetInfo) error {
	// 只挑「还没标记 caught」的最近一发 —— 否则连续丢多球时,
	// 每次捕捉都会覆盖到最新那一发, 前面的真实捕捉记录永远拿不到名字。
	// 实测(2026-12-06): 连丢 6 球抓 3 只, 不加这个条件时 9 发 caught 里只有 3 发有名字。
	var seq int64
	if err := sc.rdb.QueryRow(`SELECT seq FROM throw_log
		WHERE account=? AND caught=0 ORDER BY seq DESC LIMIT 1`,
		sc.account).Scan(&seq); err != nil {
		// 都标记过了, 退回到最近一发(可能同一发被反复补字段, 如先有坐标后补名字)
		if err2 := sc.rdb.QueryRow(`SELECT seq FROM throw_log
			WHERE account=? ORDER BY seq DESC LIMIT 1`,
			sc.account).Scan(&seq); err2 != nil {
			return err2
		}
	}
	// 只覆盖有值的字段: 两次回填来源不同(0x0414 给坐标、获得宠物给名字),
	// 后到的不应把先到的清空, 故用 COALESCE 式的条件更新。
	sets := []string{"caught=1"}
	args := []any{}
	if t.NpcID != 0 {
		sets = append(sets, "caught_npc_id=?", "target_npc_id=?")
		args = append(args, t.NpcID, t.NpcID)
	}
	if t.ConfID != 0 {
		sets = append(sets, "target_conf_id=?")
		args = append(args, t.ConfID)
	}
	if t.Species != "" {
		sets = append(sets, "target_species=?")
		args = append(args, t.Species)
	}
	if t.Level != 0 {
		sets = append(sets, "target_level=?")
		args = append(args, t.Level)
	}
	if t.X != 0 || t.Y != 0 || t.Z != 0 {
		sets = append(sets, "target_x=?", "target_y=?", "target_z=?", "has_target=1")
		args = append(args, t.X, t.Y, t.Z)
	}
	if t.Species != "" || t.ConfID != 0 {
		sets = append(sets, "has_target=1")
	}
	args = append(args, sc.account, seq)
	_, err := sc.db.Exec("UPDATE throw_log SET "+strings.Join(sets, ", ")+" WHERE account=? AND seq=?", args...)
	return err
}

// DeleteThrowsWhere 按条件删除本账号的投掷记录, 返回删除行数。
//
// where 由调用方拼(内部常量, 不接受外部输入), 只追加 account 条件。
func (sc *Scoped) DeleteThrowsWhere(where string) (int64, error) {
	res, err := sc.db.Exec(`DELETE FROM throw_log WHERE account=? AND `+where, sc.account)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// CountThrows 返回本账号当前投掷记录数(清理后用于回报)。
func (sc *Scoped) CountThrows() (int64, error) {
	var n int64
	err := sc.rdb.QueryRow(`SELECT COUNT(*) FROM throw_log WHERE account=?`, sc.account).Scan(&n)
	return n, err
}

// ArchiveThrows 把当前投掷记录存档到 throw_log_history 后清空当前表。
//
// 用途: 角色页「重置统计」是清空当前统计, 但历史战绩不该跟着消失 ——
// 存档后前端仍能看到「累计投了多少发 / 累计捕获多少只」。
// 返回存档的条数与合计价值。
func (sc *Scoped) ArchiveThrows(nowMs int64) (rows int64, coins int64, err error) {
	tx, err := sc.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	q := "SELECT count(*), COALESCE(sum(total_coin),0) FROM throw_log WHERE account=?"
	if err := tx.QueryRow(q, sc.account).Scan(&rows, &coins); err != nil {
		return 0, 0, err
	}
	if rows == 0 {
		return 0, 0, nil
	}

	// json_group 把该账号的所有行聚成一个 JSON 数组, 存进 payload。
	// 字段名用单引号拼在 SQL 里(SQLite 的字符串字面量用单引号)。
	// 用 Go 原始字符串(反引号)避免转义地狱; SQL 里的字符串字面量用单引号。
	ins := `INSERT INTO throw_log_history(account, at_ms, rows, coins, payload) 		SELECT account, ?, count(*), COALESCE(sum(total_coin),0), 		json_group(json_object('throw_id', throw_id, 'item_conf_id', item_conf_id, 		'item_name', item_name, 'caught', caught, 'target_species', target_species, 		'total_coin', total_coin, 'at_ms', at_ms)) 		FROM throw_log WHERE account=? GROUP BY account`
	if _, err := tx.Exec(ins, nowMs, sc.account); err != nil {
		return 0, 0, err
	}
	if _, err := tx.Exec("DELETE FROM throw_log WHERE account=?", sc.account); err != nil {
		return 0, 0, err
	}
	return rows, coins, tx.Commit()
}

// ThrowHistory 返回历史存档汇总(倒序)。
func (sc *Scoped) ThrowHistory(limit int) ([]ThrowHistoryRow, error) {
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	q := "SELECT at_ms, rows, coins FROM throw_log_history WHERE account=? ORDER BY at_ms DESC LIMIT ?"
	rows, err := sc.rdb.Query(q, sc.account, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ThrowHistoryRow
	for rows.Next() {
		var r ThrowHistoryRow
		if err := rows.Scan(&r.AtMs, &r.Rows, &r.Coins); err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// ThrowHistoryRow 是一次重置前的存档汇总。
type ThrowHistoryRow struct {
	AtMs  int64 `json:"atMs"`
	Rows  int64 `json:"rows"`
	Coins int64 `json:"coins"`
}

// ThrowArchiveTotal 返回历史存档的累计条数与价值。
func (sc *Scoped) ThrowArchiveTotal() (rows int64, coins int64, err error) {
	q := "SELECT COALESCE(sum(rows),0), COALESCE(sum(coins),0) FROM throw_log_history WHERE account=?"
	err = sc.rdb.QueryRow(q, sc.account).Scan(&rows, &coins)
	return
}

// MarkThrowBroken 标记某一发「命中了但没抓到」(碎球)。
//
// 依据: 0x1983 捕捉完成响应里没有 f4(新精灵)时, 说明球撞到精灵但捕获失败,
// 球就此破碎消失; 有 f4 才是真的抓到。
//
// 0x1983 不带 throw_id, 所以按「最近一发未捕获」匹配, 与 BackfillCaught 同理。
func (sc *Scoped) MarkThrowBroken() error {
	var seq int64
	if err := sc.rdb.QueryRow(`SELECT seq FROM throw_log
		WHERE account=? AND caught=0 AND broken=0 ORDER BY seq DESC LIMIT 1`,
		sc.account).Scan(&seq); err != nil {
		return err
	}
	_, err := sc.db.Exec(`UPDATE throw_log SET broken=1 WHERE account=? AND seq=?`,
		sc.account, seq)
	return err
}

// MarkThrowBrokenByID 按 throw_id 精确标记碎球。
//
// 0x1982 捕捉完成请求带 throw_id, 与 0x0200 同名发一一对应, 所以能精确定位。
func (sc *Scoped) MarkThrowBrokenByID(throwID int64) error {
	_, err := sc.db.Exec(`UPDATE throw_log SET broken=1
		WHERE account=? AND throw_id=? AND caught=0`,
		sc.account, throwID)
	return err
}

// MarkThrowCaughtByID 按 throw_id 精确标记捕获成功, 并写入目标信息。
func (sc *Scoped) MarkThrowCaughtByID(throwID int64, t TargetInfo) error {
	sets := []string{"caught=1"}
	args := []any{}
	if t.NpcID != 0 {
		sets = append(sets, "caught_npc_id=?", "target_npc_id=?")
		args = append(args, t.NpcID, t.NpcID)
	}
	if t.ConfID != 0 {
		sets = append(sets, "target_conf_id=?")
		args = append(args, t.ConfID)
	}
	if t.Species != "" {
		sets = append(sets, "target_species=?")
		args = append(args, t.Species)
	}
	if t.Level != 0 {
		sets = append(sets, "target_level=?")
		args = append(args, t.Level)
	}
	args = append(args, sc.account, throwID)
	q := `UPDATE throw_log SET ` + strings.Join(sets, ", ") +
		` WHERE account=? AND throw_id=?`
	_, err := sc.db.Exec(q, args...)
	return err
}

// selected_ball 表: 记录客户端当前选中的投掷物(球种)。
// 数据来源: 0x0204 CHANGE_SELECTED_THROW_ITEM_REQ (客户端主动切球时上报)。
func (sc *Scoped) SetSelectedBall(account string, itemConfID int32, count int32, atMs int64, kind int32) error {
	if sc == nil {
		return nil
	}
	if sc.db == nil {
		return nil
	}
	_, err := sc.db.Exec(`
		INSERT INTO selected_ball (account, item_conf_id, count, at_ms, kind) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(account) DO UPDATE SET item_conf_id=excluded.item_conf_id,
		  count=excluded.count, at_ms=excluded.at_ms, kind=excluded.kind`,
		account, itemConfID, count, atMs, kind)
	return err
}

// SelectedBall 返回账号当前选中的球种(无记录返回 0)。
func (sc *Scoped) SelectedBall(account string) (int32, int32, int64, int32, error) {
	if sc == nil || sc.db == nil {
		return 0, 0, 0, 0, nil
	}
	var id, cnt, kind int32
	var at int64
	err := sc.db.QueryRow(`
		SELECT item_conf_id, count, at_ms, kind FROM selected_ball WHERE account = ?`,
		account).Scan(&id, &cnt, &at, &kind)
	if err != nil {
		return 0, 0, 0, 0, nil
	}
	return id, cnt, at, kind, nil
}

// BagItemConfID 按物品实例 gid 查配置ID(0x0204 选球包里的 field1.field2 是 gid)。
func (sc *Scoped) BagItemConfID(account string, gid int32) int32 {
	if sc == nil || sc.db == nil || gid <= 0 {
		return 0
	}
	var conf int32
	err := sc.db.QueryRow(`SELECT item_id FROM bag_item WHERE account = ? AND gid = ? LIMIT 1`,
		account, gid).Scan(&conf)
	if err != nil {
		return 0
	}
	return conf
}

// ensureSelectedBallColumns 给已存在的 selected_ball 表补列(老库没有 kind 列)。
func (s *Store) ensureSelectedBallColumns() {
	if s == nil || s.db == nil {
		return
	}
	rows, err := s.db.Query(`PRAGMA table_info(selected_ball)`)
	if err != nil {
		return
	}
	defer rows.Close()
	have := map[string]bool{}
	for rows.Next() {
		var cid int
		var name string
		var typ string
		var notnull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			continue
		}
		have[name] = true
	}
	if !have["kind"] {
		_, _ = s.db.Exec(`ALTER TABLE selected_ball ADD COLUMN kind INTEGER NOT NULL DEFAULT 0`)
	}
}

// LastThrow 返回最近一条投掷记录(按 seq 倒序)。
// 用途: 判断当前投掷槽是球还是精灵 —— item_conf_id=0 表示投的是精灵。
func (sc *Scoped) LastThrow() (*ThrowLog, error) {
	if sc == nil || sc.rdb == nil {
		return nil, nil
	}
	row := sc.rdb.QueryRow(`SELECT item_conf_id, item_name, gid, throw_type,
		ret_code, ok, at_ms, pet_team_idx, pet_team_pos, caught_npc_id
		FROM throw_log WHERE account=? ORDER BY seq DESC LIMIT 1`, sc.account)
	t := &ThrowLog{Account: sc.account}
	var okInt int
	var name sql.NullString
	if err := row.Scan(&t.ItemConfID, &name, &t.Gid, &t.ThrowType,
		&t.RetCode, &okInt, &t.AtMs, &t.PetTeamIdx, &t.PetTeamPos, &t.CaughtNpcID); err != nil {
		return nil, err
	}
	t.ItemName = name.String
	t.Ok = okInt != 0
	return t, nil
}