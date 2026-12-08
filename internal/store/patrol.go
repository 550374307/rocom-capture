package store

// 全图巡检(二开新增)。
//
// 数据分两类:
//   - 配置数据 wild_area:客户端配置里的野生怪刷新「区域」,一行 = 一个刷新条目(带中心坐标
//     与可刷的精灵种类)。启动时从 CSV 幂等导入(表空才导),生产机上没有这份文件就跳过。
//   - 运行数据 patrol_run / patrol_station / shiny_found:巡检批次、站点进度与异色记录,
//     由 Web 巡检 Tab 或外部脚本经 /api/script/patrol/* 写入。
//
// 为什么巡检不落「捕捉」这件事:用户要的只是发现 —— 走到站点让 AOI 把附近的野生宠下发,
// 扫一眼有没有异色/炫彩即可,不投球也不进战斗。所以站点只需要覆盖区域,不需要精确刷新点,
// 也就用不上 spawn_point 那套实测累积。

import (
	"encoding/csv"
	"errors"
	"io"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

// patrolCSVPaths 是 wild_area 配置数据的导入来源,按顺序取第一个存在的。
// 生产(222/223)上没有 _spawn_research,部署时 scp 到 /opt/rocom/ 即可;
// 两个位置都没有就跳过导入(表为空时 /plan 返回空站点并提示)。
var patrolCSVPaths = []string{
	"/opt/rocom/wild_area_pet.csv",
	"/root/Downloads/rocom/_spawn_research/out/wild_area_pet.csv",
}

const patrolSchemaSQL = `
-- 野生怪刷新区域(配置数据,启动时从 CSV 导入)。
-- area_id 是配置里 AREA_SCENOBJ_CONF 的 id;x/y/z 是该区域的世界坐标(厘米,与玩家位置同一坐标系)。
CREATE TABLE IF NOT EXISTS wild_area (
  area_id INTEGER PRIMARY KEY,
  scene_res_id INTEGER NOT NULL,
  scene_name TEXT,
  x INTEGER, y INTEGER, z INTEGER,
  area_type INTEGER, vertex_count INTEGER,
  habitat_id INTEGER,
  refresh_rule INTEGER,
  refresh_id INTEGER,
  npc_id INTEGER,
  petbase_id INTEGER,
  pet_name TEXT,
  lv_w0 INTEGER, lv_w5 INTEGER,
  glass_limit_type INTEGER
);
CREATE INDEX IF NOT EXISTS idx_wild_area_scene ON wild_area(scene_res_id);

-- 巡检批次。一行 = 一次「跑一遍全图」的尝试。
-- radius_m 是生成站点用的覆盖半径(米),留着是为了回看时知道这批站点按多密排的。
CREATE TABLE IF NOT EXISTS patrol_run (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  started_at INTEGER NOT NULL,
  ended_at INTEGER,
  radius_m REAL,
  scene_res_id INTEGER,
  n_stations INTEGER,
  n_done INTEGER DEFAULT 0,
  n_found INTEGER DEFAULT 0,
  status TEXT DEFAULT 'running'   -- running | done | aborted
);

-- 巡检站点。idx 是站点在批次内的序号(0 起),与 /plan 返回的 idx 一一对应。
-- hits_json 是该站看到的东西的原始 JSON(前端/脚本自己定义结构,后端只挑出异色/炫彩入库)。
CREATE TABLE IF NOT EXISTS patrol_station (
  run_id INTEGER NOT NULL,
  idx INTEGER NOT NULL,
  x INTEGER, y INTEGER,
  n_area INTEGER, n_pet INTEGER,
  status TEXT DEFAULT 'pending',  -- pending | done | skipped | found
  leg_m REAL,
  hits_json TEXT,
  visited_at INTEGER,
  PRIMARY KEY(run_id, idx)
);

-- 异色/炫彩发现。一行 = 一只「值得记一笔」的野生宠(异色 shiny=1 或炫彩 glass_type>0)。
-- glass_type: 1=普通炫彩 2=隐藏炫彩(与 pet/glass_info 同一套编号,见 gamedata.GlassDesc)。
CREATE TABLE IF NOT EXISTS shiny_found (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  run_id INTEGER,
  station_idx INTEGER,
  species TEXT,
  lv INTEGER,
  x INTEGER, y INTEGER, z INTEGER,
  shiny INTEGER DEFAULT 0,      -- mutation & 1
  glass_type INTEGER DEFAULT 0, -- 1=普通炫彩 2=隐藏炫彩
  glass_value INTEGER,
  mutation INTEGER,
  found_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_shiny_run ON shiny_found(run_id);
CREATE INDEX IF NOT EXISTS idx_shiny_at ON shiny_found(found_at DESC);
`

// WildArea 是 wild_area 的一行(只取巡检用得到的列)。
type WildArea struct {
	AreaID         int64
	SceneResID     int32
	PetbaseID      int32
	PetName        string
	X, Y, Z        int32
	HabitatID      int32
	RefreshRule    int32
	RefreshID      int32
	NPCID          int32
	LvW0, LvW5     int32
	GlassLimitType int32
}

// WildAreaScene 是一个场景的刷新区域汇总(前端场景下拉用)。
type WildAreaScene struct {
	SceneResID int32  `json:"sceneResId"`
	SceneName  string `json:"sceneName"`
	NArea      int32  `json:"nArea"`
	NSpecies   int32  `json:"nSpecies"`
}

// PatrolRun 是一个巡检批次。
type PatrolRun struct {
	ID         int64   `json:"id"`
	StartedAt  int64   `json:"startedAt"`
	EndedAt    int64   `json:"endedAt"`
	RadiusM    float64 `json:"radiusM"`
	SceneResID int32   `json:"sceneResId"`
	NStations  int     `json:"nStations"`
	NDone      int     `json:"nDone"`
	NFound     int     `json:"nFound"`
	Status     string  `json:"status"`
}

// PatrolStation 是一个巡检站点。
type PatrolStation struct {
	RunID     int64   `json:"runId"`
	Idx       int     `json:"idx"`
	X, Y      int32   `json:"-"`
	NArea     int     `json:"nArea"`
	NPet      int     `json:"nPet"`
	Status    string  `json:"status"`
	LegM      float64 `json:"legM"`
	HitsJSON  string  `json:"-"`
	VisitedAt int64   `json:"visitedAt"`
}

// ShinyFound 是一条异色/炫彩发现记录。
type ShinyFound struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"runId"`
	StationIdx int    `json:"stationIdx"`
	Species    string `json:"species"`
	Lv         int    `json:"lv"`
	X          int32  `json:"x"`
	Y          int32  `json:"y"`
	Z          int32  `json:"z"`
	Shiny      int    `json:"shiny"`
	GlassType  int    `json:"glassType"`
	GlassValue int    `json:"glassValue"`
	Mutation   int    `json:"mutation"`
	FoundAt    int64  `json:"foundAt"`
}

// ErrPatrolStationNotFound 表示 run_id/idx 对不上(前端传错或批次已被删)。
var ErrPatrolStationNotFound = errors.New("站点不存在")

// initPatrol 建巡检相关的表并做一次幂等导入(表空才导)。
func (s *Store) initPatrol() error {
	if _, err := s.db.Exec(patrolSchemaSQL); err != nil {
		return err
	}
	return s.importWildArea()
}

// importWildArea 把 CSV 里的刷新区域灌进 wild_area。表非空就直接返回。
// 文件不存在/读不动都只记一行日志:巡检配置是可选的,不该拦住服务启动
// (生产机上压根没有 _spawn_research,见 patrolCSVPaths 的说明)。
func (s *Store) importWildArea() error {
	var n int
	if err := s.rdb.QueryRow(`SELECT COUNT(*) FROM wild_area`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}

	path := ""
	for _, p := range patrolCSVPaths {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			path = p
			break
		}
	}
	if path == "" {
		return nil // 两个位置都没有:跳过
	}

	f, err := os.Open(path)
	if err != nil {
		log.Printf("巡检: 打开 %s 失败,跳过导入: %v", path, err)
		return nil
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.FieldsPerRecord = -1 // 尾部列缺失的行照读,缺的按 0/空处理
	head, err := r.Read()
	if err != nil {
		log.Printf("巡检: 读取 %s 表头失败,跳过导入: %v", path, err)
		return nil
	}
	// 第一列常带 UTF-8 BOM(Windows 导出的 CSV),不去掉 'area_id' 就匹配不上。
	col := make(map[string]int, len(head))
	for i, h := range head {
		col[strings.TrimSpace(strings.TrimPrefix(h, "\ufeff"))] = i
	}
	if _, ok := col["area_id"]; !ok {
		log.Printf("巡检: %s 表头没有 area_id,跳过导入", path)
		return nil
	}

	get := func(rec []string, name string) string {
		i, ok := col[name]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	num := func(rec []string, name string) int64 {
		v := get(rec, name)
		if v == "" {
			return 0
		}
		// 个别列形如 "[3, 1, 200]",取不到就落 0,不因一格脏数据整批作废。
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0
		}
		return n
	}

	rows := make([][]any, 0, 5600)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			continue // 坏行跳过,继续读后面的
		}
		areaID := num(rec, "area_id")
		if areaID == 0 {
			continue
		}
		rows = append(rows, []any{
			areaID, num(rec, "scene_res_id"), get(rec, "scene_name"),
			num(rec, "x"), num(rec, "y"), num(rec, "z"),
			num(rec, "area_type"), num(rec, "vertex_count"), num(rec, "habitat_id"),
			num(rec, "refresh_rule"), num(rec, "refresh_id"), num(rec, "npc_id"),
			num(rec, "petbase_id"), get(rec, "pet_name"),
			num(rec, "lv_w0"), num(rec, "lv_w5"), num(rec, "glass_limit_type"),
		})
	}
	if len(rows) == 0 {
		return nil
	}
	// 整个文件一个事务:5400 行逐条自动提交会把启动拖到几秒。
	err = execBatch(s.db, `INSERT OR REPLACE INTO wild_area
(area_id, scene_res_id, scene_name, x, y, z, area_type, vertex_count, habitat_id,
 refresh_rule, refresh_id, npc_id, petbase_id, pet_name, lv_w0, lv_w5, glass_limit_type)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, rows)
	if err != nil {
		return err
	}
	log.Printf("巡检: 已从 %s 导入 %d 个刷新区域", path, len(rows))
	return nil
}

// ListWildAreaScenes 返回有刷新区域的场景汇总(按区域数降序),供前端场景下拉。
func (s *Store) ListWildAreaScenes() ([]WildAreaScene, error) {
	q := `SELECT scene_res_id, COALESCE(MAX(scene_name),''), COUNT(*), COUNT(DISTINCT petbase_id)
		FROM wild_area GROUP BY scene_res_id ORDER BY COUNT(*) DESC`
	rows, err := s.rdb.Query(q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WildAreaScene
	for rows.Next() {
		var it WildAreaScene
		if err := rows.Scan(&it.SceneResID, &it.SceneName, &it.NArea, &it.NSpecies); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// CountWildAreas 返回某场景(0=全部)的刷新区域数。
func (s *Store) CountWildAreas(sceneResID int32) (int, error) {
	q := `SELECT COUNT(*) FROM wild_area`
	var args []any
	if sceneResID != 0 {
		q += ` WHERE scene_res_id=?`
		args = append(args, sceneResID)
	}
	var n int
	err := s.rdb.QueryRow(q, args...).Scan(&n)
	return n, err
}

// ListWildAreas 返回某场景(0=全部)的全部刷新区域。/plan 的聚类输入。
func (s *Store) ListWildAreas(sceneResID int32) ([]WildArea, error) {
	q := `SELECT area_id, scene_res_id, COALESCE(petbase_id,0), COALESCE(pet_name,''),
		COALESCE(x,0), COALESCE(y,0), COALESCE(z,0), COALESCE(habitat_id,0),
		COALESCE(refresh_rule,0), COALESCE(refresh_id,0), COALESCE(npc_id,0),
		COALESCE(lv_w0,0), COALESCE(lv_w5,0), COALESCE(glass_limit_type,0)
		FROM wild_area`
	var args []any
	if sceneResID != 0 {
		q += ` WHERE scene_res_id=?`
		args = append(args, sceneResID)
	}
	q += ` ORDER BY area_id`
	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]WildArea, 0, 5600)
	for rows.Next() {
		var a WildArea
		if err := rows.Scan(&a.AreaID, &a.SceneResID, &a.PetbaseID, &a.PetName,
			&a.X, &a.Y, &a.Z, &a.HabitatID, &a.RefreshRule, &a.RefreshID, &a.NPCID,
			&a.LvW0, &a.LvW5, &a.GlassLimitType); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// BeginPatrolRun 建一个巡检批次,连同它的站点快照一起写。返回 runId。
func (s *Store) BeginPatrolRun(radiusM float64, sceneResID int32, stations []PatrolStation) (int64, error) {
	now := time.Now().UnixMilli()
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	res, err := tx.Exec(`INSERT INTO patrol_run(started_at, radius_m, scene_res_id, n_stations, status)
		VALUES(?,?,?,?,'running')`, now, radiusM, sceneResID, len(stations))
	if err != nil {
		return 0, err
	}
	runID, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	stmt, err := tx.Prepare(`INSERT INTO patrol_station(run_id, idx, x, y, n_area, n_pet, status, leg_m)
		VALUES(?,?,?,?,?,?,'pending',?)`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()
	for _, st := range stations {
		if _, err := stmt.Exec(runID, st.Idx, st.X, st.Y, st.NArea, st.NPet, st.LegM); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return runID, nil
}

// UpdatePatrolStation 更新一站的进度与观测,并同步刷新批次的计数。
func (s *Store) UpdatePatrolStation(runID int64, idx int, status, hitsJSON string) error {
	now := time.Now().UnixMilli()
	res, err := s.db.Exec(`UPDATE patrol_station SET status=?, hits_json=?, visited_at=?
		WHERE run_id=? AND idx=?`, status, hitsJSON, now, runID, idx)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrPatrolStationNotFound
	}
	return s.RefreshPatrolCounters(runID)
}

// RefreshPatrolCounters 重算批次的「已巡站数/发现数」。
// 站点数上限几百,直接子查询重算比维护增量更不容易错。
func (s *Store) RefreshPatrolCounters(runID int64) error {
	_, err := s.db.Exec(`UPDATE patrol_run SET
		n_done=(SELECT COUNT(*) FROM patrol_station WHERE run_id=? AND status<>'pending'),
		n_found=(SELECT COUNT(*) FROM shiny_found WHERE run_id=?)
		WHERE id=?`, runID, runID, runID)
	return err
}

// EndPatrolRun 收尾一个批次(status 空则记 done)。
func (s *Store) EndPatrolRun(runID int64, status string) error {
	if status != "done" && status != "aborted" {
		status = "done"
	}
	if err := s.RefreshPatrolCounters(runID); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE patrol_run SET status=?, ended_at=? WHERE id=?`,
		status, time.Now().UnixMilli(), runID)
	return err
}

// ListPatrolRuns 返回最近的批次(按开始时间倒序)。
func (s *Store) ListPatrolRuns(limit int) ([]PatrolRun, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := s.rdb.Query(`SELECT id, started_at, COALESCE(ended_at,0), COALESCE(radius_m,0),
		COALESCE(scene_res_id,0), COALESCE(n_stations,0), COALESCE(n_done,0), COALESCE(n_found,0),
		COALESCE(status,'')
		FROM patrol_run ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PatrolRun
	for rows.Next() {
		var r PatrolRun
		if err := rows.Scan(&r.ID, &r.StartedAt, &r.EndedAt, &r.RadiusM, &r.SceneResID,
			&r.NStations, &r.NDone, &r.NFound, &r.Status); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetPatrolRun 取单个批次 + 它的站点 + 该批次的异色记录。
func (s *Store) GetPatrolRun(runID int64) (PatrolRun, []PatrolStation, []ShinyFound, error) {
	var run PatrolRun
	err := s.rdb.QueryRow(`SELECT id, started_at, COALESCE(ended_at,0), COALESCE(radius_m,0),
		COALESCE(scene_res_id,0), COALESCE(n_stations,0), COALESCE(n_done,0), COALESCE(n_found,0),
		COALESCE(status,'')
		FROM patrol_run WHERE id=?`, runID).Scan(&run.ID, &run.StartedAt, &run.EndedAt,
		&run.RadiusM, &run.SceneResID, &run.NStations, &run.NDone, &run.NFound, &run.Status)
	if err != nil {
		return run, nil, nil, err
	}
	rows, err := s.rdb.Query(`SELECT run_id, idx, COALESCE(x,0), COALESCE(y,0),
		COALESCE(n_area,0), COALESCE(n_pet,0), COALESCE(status,'pending'), COALESCE(leg_m,0),
		COALESCE(hits_json,''), COALESCE(visited_at,0)
		FROM patrol_station WHERE run_id=? ORDER BY idx`, runID)
	if err != nil {
		return run, nil, nil, err
	}
	var stations []PatrolStation
	for rows.Next() {
		var st PatrolStation
		if err := rows.Scan(&st.RunID, &st.Idx, &st.X, &st.Y, &st.NArea, &st.NPet,
			&st.Status, &st.LegM, &st.HitsJSON, &st.VisitedAt); err != nil {
			rows.Close()
			return run, nil, nil, err
		}
		stations = append(stations, st)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return run, nil, nil, err
	}
	found, err := s.ListShinyFound(runID, 0)
	return run, stations, found, err
}

// AddShinyFound 记一条异色/炫彩发现。
func (s *Store) AddShinyFound(f ShinyFound) error {
	if f.FoundAt == 0 {
		f.FoundAt = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(`INSERT INTO shiny_found
(run_id, station_idx, species, lv, x, y, z, shiny, glass_type, glass_value, mutation, found_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`, f.RunID, f.StationIdx, f.Species, f.Lv, f.X, f.Y, f.Z,
		f.Shiny, f.GlassType, f.GlassValue, f.Mutation, f.FoundAt)
	return err
}

// ListShinyFound 返回异色记录:runID>0 只看该批次,否则最近的 limit 条(0=全部)。
func (s *Store) ListShinyFound(runID int64, limit int) ([]ShinyFound, error) {
	q := `SELECT id, COALESCE(run_id,0), COALESCE(station_idx,0), COALESCE(species,''),
		COALESCE(lv,0), COALESCE(x,0), COALESCE(y,0), COALESCE(z,0),
		COALESCE(shiny,0), COALESCE(glass_type,0), COALESCE(glass_value,0),
		COALESCE(mutation,0), found_at
		FROM shiny_found`
	var args []any
	if runID > 0 {
		q += ` WHERE run_id=?`
		args = append(args, runID)
	}
	q += ` ORDER BY found_at DESC, id DESC`
	if limit > 0 {
		q += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShinyFound
	for rows.Next() {
		var f ShinyFound
		if err := rows.Scan(&f.ID, &f.RunID, &f.StationIdx, &f.Species, &f.Lv, &f.X, &f.Y, &f.Z,
			&f.Shiny, &f.GlassType, &f.GlassValue, &f.Mutation, &f.FoundAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// PatrolSpeciesCount 是某个种族的发现次数。
type PatrolSpeciesCount struct {
	Species string `json:"species"`
	N       int    `json:"n"`
}

// PatrolStats 是巡检汇总(Web 巡检 Tab 顶部那一行数字)。
type PatrolStats struct {
	TotalRuns  int                  `json:"totalRuns"`
	TotalShiny int                  `json:"totalShiny"`
	TotalGlass int                  `json:"totalGlass"`
	BySpecies  []PatrolSpeciesCount `json:"bySpecies"`
}

// QueryPatrolStats 汇总批次与发现记录。
// totalShiny 只数异色(shiny=1),totalGlass 只数炫彩(glass_type>0);两者可以同时命中同一只。
func (s *Store) QueryPatrolStats() (PatrolStats, error) {
	var out PatrolStats
	if err := s.rdb.QueryRow(`SELECT COUNT(*) FROM patrol_run`).Scan(&out.TotalRuns); err != nil {
		return out, err
	}
	if err := s.rdb.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN shiny=1 THEN 1 ELSE 0 END),0),
		COALESCE(SUM(CASE WHEN glass_type>0 THEN 1 ELSE 0 END),0)
		FROM shiny_found`).Scan(&out.TotalShiny, &out.TotalGlass); err != nil {
		return out, err
	}
	rows, err := s.rdb.Query(`SELECT COALESCE(species,''), COUNT(*) FROM shiny_found
		GROUP BY species ORDER BY COUNT(*) DESC, species LIMIT 50`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var it PatrolSpeciesCount
		if err := rows.Scan(&it.Species, &it.N); err != nil {
			return out, err
		}
		out.BySpecies = append(out.BySpecies, it)
	}
	return out, rows.Err()
}
