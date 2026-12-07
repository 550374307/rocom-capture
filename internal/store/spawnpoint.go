package store

// 野怪刷新点库(二开新增)。
//
// 为什么只能靠实测:刷新点坐标不在任何客户端配置里——AREA_SCENOBJ_CONF 为空,坐标由服务器
// 动态生成(docs/map.md 6.2),配置表只给得出「这一带会不会刷」,给不出落在哪。唯一来源是
// AOI 下发的实体位置:野怪 AI 跑在客户端(is_server_ai 为假),它绕刷新点溜达的那几米根本
// 不过网(16 份 pcap 里野生宠的 server_move 只出现 1 次),故**下发位置 ≈ 刷新点**,误差
// 就是它自己绕的那几米。
//
// 去重:同一刷新点在一次会话里会被反复下发(进出 AOI 补发、换场景重进、重连),坐标每次略有
// 差异。归并在**内存里**做(见 pipeline/spawnpoints.go):同一 cfg_id 下相距 ≤
// SpawnMergeRadius 的观测并到同一锚点、只累加 count。锚点坐标取首次观测值,之后不再漂移,
// 故写入永远命中同一行。唯一性由 PRIMARY KEY(scene_res_id, cfg_id, x, y, z) 保证(主键即
// 唯一索引),写入走 ON CONFLICT DO UPDATE 累加,重复回放也插不出重复行。
//
// 归属:刷新点是**世界数据**,同一场景对任何角色都一样,故不设 account 列;多账号的观测
// 共同累积,source 记录它是从哪条通道喂进来的(便于回溯与清洗)。

import (
	"strconv"
	"time"
)

// SpawnMergeRadius 是同一刷新点的归并半径,单位与协议 Position 一致(UE 世界坐标,1 单位 =
// 1 厘米),故 500 = 5m。取 5m 的依据:同一只野怪反复下发的坐标位移实测只有几米,而相邻刷新
// 点通常隔几十米以上,两者差一个量级。
const SpawnMergeRadius = 500

// SpawnPoint 是一个野怪刷新点。坐标是锚点(首次观测值),Count 是累计观测次数。
type SpawnPoint struct {
	SceneResID int32  `json:"sceneResId"`
	CfgID      int32  `json:"cfgId"`
	Name       string `json:"name,omitempty"`
	RefreshID  int32  `json:"refreshId,omitempty"`
	Lv         int32  `json:"lv,omitempty"`
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z"`
	Count      int32  `json:"count"`
	FirstSeen  int64  `json:"firstSeen,omitempty"`
	LastSeen   int64  `json:"lastSeen,omitempty"`
	Source     string `json:"source,omitempty"`
	ActorID    uint64 `json:"actorId,omitempty"`
}

// SpawnWatermark 是一条连接的采集水位(断点续传用)。
//
// LastMs 是**已并入库**的最新消息时刻(UnixMilli)。重启后重新喂一份旧 pcap、或同一份回放被
// 再跑一遍时,早于它的包直接跳过,故 count 不会越加越大。用包时刻而不是墙钟:离线回放的包
// 时刻是几小时前的,拿 time.Now() 当水位在回放场景下没有意义。
type SpawnWatermark struct {
	ConnID       string `json:"connId"`
	Account      string `json:"account,omitempty"`
	LastMs       int64  `json:"lastMs"`
	Packets      int64  `json:"packets"`
	Observations int64  `json:"observations"`
	Skipped      int64  `json:"skipped,omitempty"`
}

// upsertSpawnSQL 是观测写入:count 做加法,first_seen 取 MIN、last_seen 取 MAX,
// 名字/刷新行/等级用新值覆盖(后到的信息更全)。
const upsertSpawnSQL = `INSERT INTO spawn_point(
	scene_res_id, cfg_id, x, y, z, name, refresh_id, lv, count,
	first_seen, last_seen, source, actor_id, updated_at)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(scene_res_id, cfg_id, x, y, z) DO UPDATE SET
	count = IFNULL(spawn_point.count,0) + excluded.count,
	first_seen = MIN(IFNULL(spawn_point.first_seen, excluded.first_seen), excluded.first_seen),
	last_seen = MAX(IFNULL(spawn_point.last_seen, excluded.last_seen), excluded.last_seen),
	lv = CASE WHEN excluded.lv <> 0 THEN excluded.lv ELSE spawn_point.lv END,
	name = CASE WHEN excluded.name <> '' THEN excluded.name ELSE spawn_point.name END,
	refresh_id = CASE WHEN excluded.refresh_id <> 0 THEN excluded.refresh_id ELSE spawn_point.refresh_id END,
	source = excluded.source,
	actor_id = excluded.actor_id,
	updated_at = excluded.updated_at`

const upsertWatermarkSQL = `INSERT INTO spawn_watermark(
	conn_id, account, last_ms, packets, observations, skipped, updated_at)
VALUES(?,?,?,?,?,?,?)
ON CONFLICT(conn_id) DO UPDATE SET
	account = CASE WHEN excluded.account <> '' THEN excluded.account ELSE spawn_watermark.account END,
	last_ms = MAX(IFNULL(spawn_watermark.last_ms,0), excluded.last_ms),
	packets = excluded.packets,
	observations = excluded.observations,
	skipped = excluded.skipped,
	updated_at = excluded.updated_at`

// ExecuteSpawn 把一批增量观测与水位在**一个事务**里落库,返回实际写入的行数。
//
// deltas 的 Count 是增量(不是最终值)。单次事务最多写调用方给的行数,上限由 pipeline 侧的
// spawnMaxBatch 控制,故不会长时间占住那条共用的写连接。
func (s *Store) ExecuteSpawn(deltas []SpawnPoint, marks []SpawnWatermark) (int, error) {
	if len(deltas) == 0 && len(marks) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()

	if len(deltas) > 0 {
		stmt, err := tx.Prepare(upsertSpawnSQL)
		if err != nil {
			return 0, err
		}
		defer stmt.Close()
		for _, p := range deltas {
			actor := ""
			if p.ActorID != 0 {
				actor = strconv.FormatUint(p.ActorID, 10)
			}
			if _, err := stmt.Exec(p.SceneResID, p.CfgID, p.X, p.Y, p.Z, p.Name,
				p.RefreshID, p.Lv, max(p.Count, 0), p.FirstSeen, p.LastSeen,
				p.Source, actor, now); err != nil {
				return 0, err
			}
		}
	}

	if len(marks) > 0 {
		stmt, err := tx.Prepare(upsertWatermarkSQL)
		if err != nil {
			return 0, err
		}
		defer stmt.Close()
		for _, w := range marks {
			if _, err := stmt.Exec(w.ConnID, w.Account, w.LastMs, w.Packets,
				w.Observations, w.Skipped, now); err != nil {
				return 0, err
			}
		}
	}
	return len(deltas), tx.Commit()
}

// LoadSpawnWatermarks 读回全部连接水位(启动时预热,断点续传用)。
func (s *Store) LoadSpawnWatermarks() map[string]*SpawnWatermark {
	out := map[string]*SpawnWatermark{}
	rows, err := s.rdb.Query(`SELECT conn_id, COALESCE(account,''), COALESCE(last_ms,0),
		COALESCE(packets,0), COALESCE(observations,0), COALESCE(skipped,0)
		FROM spawn_watermark`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var w SpawnWatermark
		if rows.Scan(&w.ConnID, &w.Account, &w.LastMs, &w.Packets,
			&w.Observations, &w.Skipped) == nil {
			out[w.ConnID] = &w
		}
	}
	return out
}

// ListSpawnPoints 返回某场景的全部刷新点;sceneResID 为 0 时返回全部场景。
func (s *Store) ListSpawnPoints(sceneResID int32) ([]SpawnPoint, error) {
	return s.QuerySpawnPoints(sceneResID, 0, 1)
}

// QuerySpawnPoints 按场景 / 种类 / 最小观测次数过滤刷新点。cfgID 为 0 表示不限种类,
// minCount ≤ 1 表示不限次数。
//
// 排序按观测次数降序再按种类与坐标:调用方(自动寻路/脚本)拿到的第一条就是最可信的点。
func (s *Store) QuerySpawnPoints(sceneResID, cfgID int32, minCount int) ([]SpawnPoint, error) {
	q := `SELECT scene_res_id, cfg_id, COALESCE(name,''), COALESCE(refresh_id,0),
		COALESCE(lv,0), x, y, z, COALESCE(count,0),
		COALESCE(first_seen,0), COALESCE(last_seen,0), COALESCE(source,''), COALESCE(actor_id,'')
		FROM spawn_point WHERE 1=1`
	var args []any
	if sceneResID != 0 {
		q += " AND scene_res_id=?"
		args = append(args, sceneResID)
	}
	if cfgID != 0 {
		q += " AND cfg_id=?"
		args = append(args, cfgID)
	}
	if minCount > 1 {
		q += " AND count>=?"
		args = append(args, minCount)
	}
	q += " ORDER BY count DESC, cfg_id, x, y"

	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []SpawnPoint
	for rows.Next() {
		var p SpawnPoint
		var actor string
		if err := rows.Scan(&p.SceneResID, &p.CfgID, &p.Name, &p.RefreshID, &p.Lv,
			&p.X, &p.Y, &p.Z, &p.Count, &p.FirstSeen, &p.LastSeen, &p.Source, &actor); err != nil {
			return nil, err
		}
		if v, err := strconv.ParseUint(actor, 10, 64); err == nil {
			p.ActorID = v
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountSpawnPoints 统计刷新点总数(启动日志/诊断用)。
func (s *Store) CountSpawnPoints() (int, error) {
	var n int
	err := s.rdb.QueryRow(`SELECT COUNT(*) FROM spawn_point`).Scan(&n)
	return n, err
}
