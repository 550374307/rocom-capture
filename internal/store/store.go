// Package store 用 SQLite(纯 Go 驱动)持久化宠物当前状态与事件历史,并支持筛选查询。
// 文件按领域划分:session(连接会话缓存)/ account / pet / location(盒子·队伍·奖牌)/
// event / star(眠枭之星)/ query(筛选查询)。
package store

import (
	"database/sql"
	"net/url"
	"runtime"

	_ "modernc.org/sqlite"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
)

// Store 封装 SQLite 连接。跨账号操作(建表/accounts/sessions/star 表)挂在此。
// gd 用于在写入时把身高/体重换算成形态内百分位并落列,支撑跨种族的百分位排序。
//
// 读写分两个连接池(见 New):db 只写(单连接串行),rdb 只读(多连接并发)。
// 约定:Exec/Begin 走 db,Query/QueryRow 走 rdb。
type Store struct {
	db  *sql.DB
	rdb *sql.DB
	gd  *gamedata.DB
}

// Scoped 是绑定了某个 account 的 Store 视图:所有按账号隔离的读写都经它进行,
// account 由 For 注入,方法内部不再显式接收 account,避免漏传导致跨账号串数据。
type Scoped struct {
	db      *sql.DB
	rdb     *sql.DB
	gd      *gamedata.DB
	account string
}

// For 返回绑定指定 account 的视图。
func (s *Store) For(account string) *Scoped {
	return &Scoped{db: s.db, rdb: s.rdb, gd: s.gd, account: account}
}

// maxReadConns 是只读池的连接数上限:读多是 CPU 密集(扫行 + JSON 编解码),开到超过核数
// 只会徒增争用。网关一类弱机核少,按核数自适应即可。
func maxReadConns() int {
	return min(max(runtime.NumCPU(), 2), 8)
}

// dsn 把库路径拼成带 pragma 的 file: URI。pragma 必须走 DSN 而不能事后 db.Exec:
// database/sql 的 Exec 只落在池里某一条连接上,多连接的池里其余连接拿不到设置。
func dsn(path string, pragmas ...string) string {
	q := url.Values{}
	for _, p := range pragmas {
		q.Add("_pragma", p)
	}
	// "file:rocom.db" / "file:/var/lib/rocom.db",相对与绝对路径都成立。
	return "file:" + (&url.URL{Path: path}).EscapedPath() + "?" + q.Encode()
}

// New 打开(或创建)数据库并建表。gd 供写入时计算身高/体重百分位排序列。
func New(path string, gd *gamedata.DB) (*Store, error) {
	// 性能:默认 rollback 日志 + synchronous=FULL 会对每次自动提交 fsync,登录后全量宠物分页
	// 逐只 UpsertPet(数百次独立提交)时整轮拖到近 10s,处理速度赶不上抓包到达速度而积压。
	// 改 WAL + synchronous=NORMAL:提交不再逐次 fsync(仅 checkpoint 时落盘),被动抓包库
	// 即便宕机最多丢尾部若干条、可经下次登录快照重建,该取舍安全。busy_timeout 兜底。
	pragmas := []string{"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)"}
	db, err := sql.Open("sqlite", dsn(path, pragmas...))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite 写入串行化,避免 database is locked

	// 读另开一个池:此前读写共用那一条连接,Web 端同时发来的几个 API 只能排队,墙钟时间成了
	// 各自耗时之和(实测宠物列表页四个请求 13+50+62+230ms 串成 330ms)。WAL 下读者之间、
	// 读者与写者之间都不互斥,故读放开并发;写仍只有一条连接,原先的写串行保证不变。
	// 只读连接始终处于 autocommit,每条语句各取一次 WAL 快照,读得到写者已提交的最新数据。
	rdb, err := sql.Open("sqlite", dsn(path, pragmas...))
	if err != nil {
		db.Close()
		return nil, err
	}
	rdb.SetMaxOpenConns(maxReadConns())

	s := &Store{db: db, rdb: rdb, gd: gd}
	if err := s.initSchema(); err != nil {
		db.Close()
		rdb.Close()
		return nil, err
	}
	// 老库升级: 给已存在的 throw_log 补命中信息列(幂等)
	s.ensureThrowColumns()
	s.ensureSelectedBallColumns()
	// 全图巡检:建表 + (表空时)从 CSV 幂等导入 wild_area。导入读不到文件只记日志、不报错。
	if err := s.initPatrol(); err != nil {
		db.Close()
		rdb.Close()
		return nil, err
	}
	return s, nil
}

// initSchema 建表建索引(幂等,每次启动都跑一遍)。
// 库结构只有这一处定义:早先散在下面的一串 ALTER 已并回各自的 CREATE TABLE,不再做旧库升级
// ——版本对不上就删掉 rocom.db 重启,数据在下次登录的全量快照里重建。
func (s *Store) initSchema() error {
	migrateBattleLogTeam(s.db)
	migrateThrowBroken(s.db)
	ensureGatherKind(s.db) // 旧库补 owner/team 列
	_, _ = s.db.Exec(schemaMagicHp) // 魔力值表(幂等)
	_, _ = s.db.Exec(schemaPlayerTrack) // 玩家轨迹表(幂等) // 魔力值表(幂等)
	_, err := s.db.Exec(`
-- 宠物当前状态。列大多是 data(整只宠物的 JSON)里挑出来供筛选/排序用的冗余投影。
-- base_conf_id 是当前形态的 petbase(进化后随之变化):与 conf_id、shiny 一起够经 gamedata
-- 内存查表得出头像,盒子示意图取几百只头像时便无需逐条解 data(见 petHeads)。
-- *_pct 是身高/体重在当前形态取值范围内的百分位(0-100),写入时按 gamedata 算,供跨种族按
-- 「相对自身范围偏大/偏小」排序(见 buildOrder);gamedata 缺该形态范围时为 NULL,排序排末尾。
CREATE TABLE IF NOT EXISTS pets (
  account TEXT NOT NULL,
  gid INTEGER,
  conf_id INTEGER, base_conf_id INTEGER, species TEXT, name TEXT, level INTEGER,
  nature_id INTEGER, nature TEXT, gender TEXT, types TEXT,
  height REAL, weight REAL, height_pct REAL, weight_pct REAL, voice INTEGER,
  talent_rank TEXT, medal TEXT, medal_id INTEGER, partner_mark TEXT,
  speciality TEXT, speciality_id INTEGER,
  catch_time INTEGER, shiny INTEGER, colorful INTEGER,
  hp INTEGER, attack INTEGER, defense INTEGER,
  sp_attack INTEGER, sp_defense INTEGER, speed INTEGER,
  form TEXT, egg_groups TEXT,
  data TEXT, updated_at INTEGER,
  PRIMARY KEY(account, gid)
);
CREATE INDEX IF NOT EXISTS idx_pets_species ON pets(species);
CREATE INDEX IF NOT EXISTS idx_pets_level ON pets(level);
CREATE INDEX IF NOT EXISTS idx_pets_form ON pets(form);

-- 获得宠物的事件历史(失去不入库)。
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  time INTEGER, sub_kind TEXT, gid INTEGER,
  species TEXT, nature TEXT, medal TEXT, shiny INTEGER,
  data TEXT
);
CREATE INDEX IF NOT EXISTS idx_events_account_time ON events(account, time);

-- 宠物所在位置:pet_box 是「哪只宠物在哪个盒的哪一格」,pet_boxes 是盒子本身的元数据
-- (含空盒,是盒名/数量的权威来源);在队伍里的宠物不在盒子里,二者互斥。
CREATE TABLE IF NOT EXISTS pet_box (
  account TEXT NOT NULL, gid INTEGER,
  box_id INTEGER, slot INTEGER, box_name TEXT, mark INTEGER,
  PRIMARY KEY(account, gid)
);
CREATE TABLE IF NOT EXISTS pet_boxes (
  account TEXT NOT NULL, box_id INTEGER,
  name TEXT, mark INTEGER, lock INTEGER,
  PRIMARY KEY(account, box_id)
);
CREATE TABLE IF NOT EXISTS pet_team (
  account TEXT NOT NULL, gid INTEGER,
  team_idx INTEGER, pos INTEGER,
  PRIMARY KEY(account, gid)
);
-- 宠物拥有过的奖牌(多对多;佩戴中的那枚另存在 pets.medal_id)。
CREATE TABLE IF NOT EXISTS pet_medal (
  account TEXT NOT NULL, gid INTEGER, medal_id INTEGER,
  PRIMARY KEY(account, gid, medal_id)
);

-- 账号级简单状态(键值对)。用于「当前出战精灵」这类单值状态。
CREATE TABLE IF NOT EXISTS account_state (
  account TEXT NOT NULL, key TEXT NOT NULL, val TEXT,
  PRIMARY KEY(account, key)
);
CREATE TABLE IF NOT EXISTS accounts (
  account TEXT PRIMARY KEY, name TEXT, updated_at INTEGER
);
-- 连接会话:key 是会话密钥(供重启后对存活连接续解,见 docs/architecture.md 3),
-- 其余几列是实时地图重启回显所需的现场(当前场景 / 家园房屋等级 / 所在区域)。
CREATE TABLE IF NOT EXISTS sessions (
  conn_id TEXT PRIMARY KEY, key BLOB, account TEXT, updated_at INTEGER,
  scene_res INTEGER, home_room INTEGER, areas TEXT
);

-- 精灵蛋(背包物品 gid 为键)。表里只有背包现状,破壳/送人的行直接删。
-- parents 是收蛋那一刻的双亲快照 JSON:亲本可能被放生/赠送,蛋上的双亲信息不应随之消失,
-- 故存快照而非引用 pets(见 docs/eggs.md)。seq 是背包里的原始次序(服务器下发顺序)。
CREATE TABLE IF NOT EXISTS eggs (
  account TEXT NOT NULL, gid INTEGER,
  item_id INTEGER, conf_id INTEGER, name TEXT, species TEXT,
  height REAL, weight REAL, height_pct REAL, weight_pct REAL,
  src INTEGER, hatching INTEGER, obtained_at INTEGER,
  seq INTEGER, parents TEXT, first_seen INTEGER, updated_at INTEGER, data TEXT,
  PRIMARY KEY(account, gid)
);
-- 孵蛋器槽位:权威顺序来自 PetBackpackInfo.egg_gid / 0x0312 的 egg_gid[],数组下标即槽位(1 起)。
-- 客户端 GetPlayerBackpackEggInfo 保持原序、UMG_PetHatching 直接按下标填九宫格,蛋自己的
-- start_hatch_time 排不出这个顺序(同秒入孵的几颗尤其,见 docs/eggs.md)。每份权威快照整表替换。
-- 蛋壳隐藏属性(二开新增): 按蛋物种 egg_conf 存, 见 store/eggcore.go。
CREATE TABLE IF NOT EXISTS egg_core (
  account TEXT NOT NULL, egg_conf INTEGER NOT NULL,
  blood_id INTEGER, nature INTEGER, speciality INTEGER,
  voice INTEGER, gender INTEGER, mutation INTEGER,
  glass_type INTEGER, glass_value INTEGER,
  PRIMARY KEY(account, egg_conf)
);

CREATE TABLE IF NOT EXISTS egg_hatch_slot (
  account TEXT NOT NULL, gid INTEGER, slot INTEGER,
  PRIMARY KEY(account, gid)
);

-- 眠枭之星的收集状态(按账号、按刷新点)。1=未收集(收到过该点的 NPC 实体),2=已收集(走近了却
-- 没有实体——已收集的星星服务器不刷,见 docs/map.md 4)。没有行 = 尚未确认(前端照常显示)。
CREATE TABLE IF NOT EXISTS star_state (
  account TEXT NOT NULL, refresh_id INTEGER,
  state INTEGER, updated_at INTEGER,
  PRIMARY KEY(account, refresh_id)
);
-- 服务器口径的按区域收集进度(进场景包下发);区域收满即可整片隐藏,无需逐点走到。
CREATE TABLE IF NOT EXISTS star_zone (
  account TEXT NOT NULL, camp INTEGER, npc_id INTEGER,
  got INTEGER, total INTEGER, updated_at INTEGER,
  PRIMARY KEY(account, camp, npc_id)
);

-- === 静态采集点状态(二开新增) ===
-- wiki_poi.json 的 wt_gather 点位坐标固定, 状态按账号记录。
-- 与 star_state 同思路: 收到实体=未采集, 走进判定圈无实体=已采集。
-- position_snapshot: 角色最后位置快照, 供服务重启后回显(客户端静止时不发 0x0133)。
CREATE TABLE IF NOT EXISTS position_snapshot(
-- account 主键, 每账号一行(只留最新)
account TEXT PRIMARY KEY,
-- payload 是 pipeline 产出的位置 map 的 JSON, 字段随解析演进, 不建列
payload TEXT NOT NULL,
updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS gather_point_state (
  account TEXT NOT NULL,
  scene_res_id INTEGER NOT NULL,
  cfg_id INTEGER,
  x INTEGER NOT NULL,
  y INTEGER NOT NULL,
  state INTEGER,
  updated_at INTEGER,
  PRIMARY KEY(account, scene_res_id, x, y)
);
CREATE INDEX IF NOT EXISTS idx_gps_account ON gather_point_state(account, scene_res_id);

-- 稀兽花种(实时地图页的花种图层,见 docs/map.md 8)。一行 = 大世界上当前开着的一朵花:
-- 描述列(cfg_id/star/petbase/content_id/end_ts…)来自花种列表(0x0375),检测列(state/glass)
-- 来自逐朵查询(0x0338),两边各写各的。obj_id 是花实体的对象 id,**超出 int64 范围**故存 TEXT;
-- 花刷新后 obj_id 变,旧行在下一次列表里被删掉,新行的 state 归 0(未检测)。
-- 里面那只精灵的等级不存列:它由 (star, spec_id) 查表算出(gamedata.FlowerLevel),不是下发字段。
CREATE TABLE IF NOT EXISTS flower_seed (
  account TEXT NOT NULL, obj_id TEXT,
  cfg_id INTEGER, star INTEGER, petbase INTEGER, content_id INTEGER, spec_id INTEGER,
  end_ts INTEGER, state INTEGER, glass TEXT, updated_at INTEGER,
  PRIMARY KEY(account, obj_id)
);

-- 涂地(实时地图页的覆盖图层,见 docs/map.md 7):「玩家 ↔ 已下发的野生宠」之间那条走廊
-- 扫过的格子各记一位,cells 是 w*h 的位图(每字节 8 格,低位在前),按账号 + 场景 + 分层各存一张。
CREATE TABLE IF NOT EXISTS paint (
  account TEXT NOT NULL, res INTEGER, layer INTEGER,
  w INTEGER, h INTEGER, cells BLOB, updated_at INTEGER,
  PRIMARY KEY(account, res, layer)
);

-- 战斗记录(原设计只经 SSE 广播、不落库,见 docs/parsing.md 6;这里补一份持久化供回查与离线分析)。
-- 一行 = 一场战斗:enter 建行(reveal/end 随后更新同一行)。enemy/reveal 是 BattlePet 的 JSON 投影,
-- raw 是 0x1316 的完整 protobuf 解码结果(十几 KB,供逆向/重放;不查单场时 ListBattles 也会带出)。
-- chess=1 表示龙棋士(赛季奇遇)战斗,此时 enemy 已被替换成 battle_cfg 解出的真身种类。
CREATE TABLE IF NOT EXISTS battle_log (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  start_time INTEGER, end_time INTEGER,
  battle_id TEXT, battle_cfg_id INTEGER, battle_mode INTEGER,
  chess INTEGER NOT NULL DEFAULT 0,
  owner TEXT, team TEXT,
  enemy TEXT, reveal TEXT, raw TEXT
);
CREATE INDEX IF NOT EXISTS idx_battle_account ON battle_log(account, id DESC);

-- 地名探索进度(精灵踪迹/露天对战/眠枭之星,二开新增):
-- 传送通知 0x015c 的 world_map_info.layered_world_map_explore_info 全量下发,
-- 每行 {npc_id, belong_camp, got, total};客户端大地图点地名按 camp 聚合、按 npc_id 归类。
CREATE TABLE IF NOT EXISTS worldmap_explore (
  account TEXT NOT NULL, npc_id INTEGER, camp INTEGER,
  got INTEGER, total INTEGER,
  PRIMARY KEY(account, npc_id, camp)
);

-- 战斗回合快照(二开新增):每收到一条 0x131a BATTLE_ROUND_START_NOTIFY 就存一份原始字节。
-- battle_log 只在进场时记一条,无法还原回合过程;这张表补齐逐回合状态,供回放与逆向。
-- raw 是该回合消息解密后的原始 protobuf(几 KB~十几 KB),要用时再按 pbdesc 解码。
CREATE TABLE IF NOT EXISTS battle_round (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL, battle_row INTEGER NOT NULL, battle_id TEXT,
  round INTEGER, state_type INTEGER, raw BLOB, updated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_bround ON battle_round(account, battle_row, round);
-- （唯一索引不在这里建：旧库已有重复行时 CREATE UNIQUE INDEX 会失败并导致整个库打不开，
--  改在 ensureBattleRoundUnique 里「先去重再建索引」。）

-- 背包物品(二开新增):0x1344 ZONE_GET_BAG_ITEM_INFO_BY_PAGE_RSP 全量下发,
-- bag_info.item_list[].type 是物品大类(材料/蛋/球/果实…),items[] 是具体物品。
-- item_id 对应 BAG_ITEM_CONF.id;gid 是背包内唯一实例 id。每份快照整表替换。
CREATE TABLE IF NOT EXISTS bag_item (
  account TEXT NOT NULL, gid INTEGER, item_id INTEGER, num INTEGER,
  type INTEGER, type_name TEXT, name TEXT, icon TEXT,
  level INTEGER, stage INTEGER, update_time INTEGER, expire_time INTEGER,
  can_in_battle INTEGER, flags INTEGER, extra TEXT, updated_at INTEGER,
  PRIMARY KEY(account, gid)
);
CREATE INDEX IF NOT EXISTS idx_bag_item_type ON bag_item(account, type, item_id);
-- === 投掷(丢球)记录(二开新增) ===
-- 每发球一行,供 Web 角色页显示「丢了什么球/多少发/频率/成功率」。
-- throw_id 是协议字段(0x0200 field3),同会话单调递增,用来与 0x0201 的 ret_code 对齐。
-- item_conf_id 是 BAG_ITEM_CONF 的 id(如 100274=调温球);选球包(0x0204)里是另一套
-- 投掷物 id(如 16946),两者不同命名空间,不要混用。
-- gap_ms 由**服务器时刻**算出,不用本机时钟(后者会被落库延迟污染)。
CREATE TABLE IF NOT EXISTS selected_ball (
	account TEXT PRIMARY KEY,
	item_conf_id INTEGER NOT NULL DEFAULT 0,
	count INTEGER NOT NULL DEFAULT 0,
	at_ms INTEGER NOT NULL DEFAULT 0,
	kind INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS throw_log(
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  throw_id INTEGER, item_conf_id INTEGER, item_name TEXT NOT NULL DEFAULT '',
  gid INTEGER, throw_type INTEGER,
  ret_code INTEGER DEFAULT -1, ok INTEGER DEFAULT 0,
  gap_ms INTEGER DEFAULT 0, at_ms INTEGER,
  created_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_throw_account_seq ON throw_log(account, seq DESC);

-- === 投掷历史存档(二开新增) ===
-- 角色页「重置统计」把当前统计清空, 但历史战绩存档到这里,
-- 前端仍能看到累计投了多少发/累计价值。payload 存该次全部记录的 JSON。
CREATE TABLE IF NOT EXISTS throw_log_history(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  at_ms INTEGER, rows INTEGER, coins INTEGER,
  payload TEXT
);
CREATE INDEX IF NOT EXISTS idx_throw_hist_acc ON throw_log_history(account, at_ms DESC);
-- === 回顾(精灵报告)记录(二开新增) ===
-- 0x0253 全量下发,服务器权威。total_coin 就是回顾价值(洛克贝)。
-- reports 是 JSON 数组:[{id,rcr,param,ratio}],倍率构成供前端展示。
CREATE TABLE IF NOT EXISTS pet_report(
  account TEXT NOT NULL,
  gid INTEGER,
  conf_id INTEGER,
  reports TEXT,
  ratio INTEGER, base_coin INTEGER, total_coin INTEGER,
  updated_at INTEGER,
  PRIMARY KEY(account, gid)
);
CREATE INDEX IF NOT EXISTS idx_pet_report_coin ON pet_report(account, total_coin DESC);

-- === 回顾结算历史(二开新增) ===
-- 用户点「完成回顾」(0x0254)后服务器回 0x0255,
-- 当前 pet_report 的合计记入这里,然后清空 pet_report。
-- 回顾过的精灵不能再回顾,所以服务器下次 0x0253 不会重新下发。
CREATE TABLE IF NOT EXISTS pet_report_history(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  at_ms INTEGER, count INTEGER, total_coin INTEGER
);
CREATE INDEX IF NOT EXISTS idx_report_hist_acc ON pet_report_history(account, at_ms DESC);


-- 命中信息(2026-12-06 补): 只有真正命中精灵的球才有(来自 0x0206 ProcessThrowReq)。
-- 空投这些列全为 NULL/0。target_pos 是目标精灵的世界坐标, 与玩家 pos 一起可算投掷距离。
-- is_back_stab 表示是否背后命中(捕捉率加成), 是评估投掷质量的关键指标。
-- ALTER 语句带 IF NOT EXISTS 语义由 Go 侧的 ensureColumns 处理(见 throw.go)。
-- caught: 该 throw_id 是否收到 0x1982 捕捉完成。
CREATE INDEX IF NOT EXISTS idx_throw_account_at ON throw_log(account, at_ms DESC);
-- 跑图路线(二开新增):玩家手动在地图上点的路径点,存成一条路线供复用/分享。
-- points 是 JSON 数组 [{x,y,z,sceneResId,npcId?,note?,kind?}];scene_res_id 是该路线所属场景。
-- kind 区分用途:gather(采集)/battle(战斗)/mixed(混合);shared=1 表示可被他人通过 code 导入。
-- 世界地图传送点(二开):玩家打开地图/传送时服务器全量下发,存下来跨重启复用
CREATE TABLE IF NOT EXISTS world_teleport (
  account TEXT NOT NULL,
  cfg_id INTEGER NOT NULL,
  npc_id INTEGER,
  x INTEGER NOT NULL,
  y INTEGER NOT NULL,
  z INTEGER,
  PRIMARY KEY(account, cfg_id)
);
CREATE TABLE IF NOT EXISTS map_route (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL, name TEXT NOT NULL, note TEXT,
  scene_res_id INTEGER, layer_id INTEGER, kind TEXT,
  points TEXT NOT NULL, point_count INTEGER,
  share_code TEXT, shared INTEGER DEFAULT 0,
  created_at INTEGER, updated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_map_route_scene ON map_route(account, scene_res_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_map_route_code ON map_route(share_code) WHERE share_code IS NOT NULL;
-- 采集点坐标(二开新增):采集物属于场景实体,配置表只有分类没有坐标,
-- 坐标只能从进场景快照(0x014a)与 AOI 进入通知(0x0414/0x0413)的 ActorInfo 里抓。
-- 同一 actor 会重复出现,按 (scene_res_id, actor_id) 去重;场景重进时 actor_id 可能变,
-- 故同一采集点会有多条记录,查询时按 cfg_id + 坐标近似归并(见 GatherPointsNear)。
CREATE TABLE IF NOT EXISTS gather_point (
  scene_res_id INTEGER NOT NULL,
  actor_id INTEGER NOT NULL,
  cfg_id INTEGER NOT NULL,
  name TEXT, item TEXT, quality INTEGER,
  kind TEXT,
  x INTEGER, y INTEGER, z INTEGER,
  layer_id INTEGER,
  seen_at INTEGER,
  PRIMARY KEY(scene_res_id, actor_id)
);
CREATE INDEX IF NOT EXISTS idx_gather_scene ON gather_point(scene_res_id, cfg_id);
CREATE INDEX IF NOT EXISTS idx_gather_xy ON gather_point(scene_res_id, x, y);

-- 地图自定义标记(二开):玩家在地图上标的点,含世界坐标与是否追踪。
CREATE TABLE IF NOT EXISTS map_mark (
  account TEXT NOT NULL, mark_id INTEGER NOT NULL, name TEXT,
  mark_type INTEGER, is_track INTEGER, x INTEGER, y INTEGER, z INTEGER,
  layer_id INTEGER, scene_res_id INTEGER, updated_at INTEGER,
  PRIMARY KEY(account, mark_id)
);
CREATE INDEX IF NOT EXISTS idx_mark_scene ON map_mark(account, scene_res_id);

-- === 野怪刷新点库(二开新增) ===
-- 一行 = 一个已被实测确认的刷新点。坐标不在任何客户端配置里(AREA_SCENOBJ_CONF 为空,服务器
-- 动态生成,见 docs/map.md 6.2),只能从 AOI 下发的实体位置累积;野怪 AI 跑在客户端且不过网,
-- 故下发位置 ≈ 刷新点(误差是它自己绕的那几米)。详见 store/spawnpoint.go 的整体说明。
-- 这张表是**世界数据**,不属于某个账号:同一场景的刷新点对所有角色都一样,故不设 account 列,
-- 多账号的观测共同累积(source 记录来源,便于回溯是哪条通道喂进来的)。
-- 坐标 (x,y,z) 是锚点即首次观测值,后续观测只在 SpawnMergeRadius(5m)内归并并累加 count,
-- 故锚点永不漂移、重复写入必定命中同一行。主键即唯一索引,天然防重复。
CREATE TABLE IF NOT EXISTS spawn_point (
  scene_res_id INTEGER NOT NULL,
  cfg_id INTEGER NOT NULL,
  x INTEGER NOT NULL, y INTEGER NOT NULL, z INTEGER NOT NULL,
  name TEXT, refresh_id INTEGER, lv INTEGER,
  count INTEGER NOT NULL DEFAULT 0,
  first_seen INTEGER, last_seen INTEGER,
  source TEXT, actor_id TEXT, updated_at INTEGER,
  PRIMARY KEY(scene_res_id, cfg_id, x, y, z)
);
-- 按场景 + 种类查「这类野怪在图上有几个刷点」;按 count 排序在查询里做。
CREATE INDEX IF NOT EXISTS idx_spawn_scene_cfg ON spawn_point(scene_res_id, cfg_id, count DESC);
CREATE INDEX IF NOT EXISTS idx_spawn_count ON spawn_point(count DESC);

-- 采集水位(断点续传):一条抓包连接一行,last_ms 是**已并入库**的最新消息时刻(UnixMilli)。
-- 重启后重喂同一份 pcap、或同一份回放被再跑一遍时,早于它的包直接跳过,count 不会越加越大。
-- 用包时刻而非墙钟:离线回放的包时刻是几小时前的,拿 time.Now() 当水位在回放场景下没有意义。
CREATE TABLE IF NOT EXISTS spawn_watermark (
  conn_id TEXT PRIMARY KEY,
  account TEXT,
  last_ms INTEGER NOT NULL DEFAULT 0,
  packets INTEGER NOT NULL DEFAULT 0,
  observations INTEGER NOT NULL DEFAULT 0,
  skipped INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER
);



`)
	// 必须在建表之后跑：battle_round 这时才存在。
	// 早前放在 initSchema 开头，表还没建，去重与建索引全部静默失败。
	ensureBattleRoundUnique(s.db)
	return err
}

// migrateBattleLogTeam 旧库补 owner/team 两列(幂等,已存在时报错忽略)。
func migrateBattleLogTeam(db *sql.DB) {
	for _, stmt := range []string{
		`ALTER TABLE battle_log ADD COLUMN owner TEXT`,
		`ALTER TABLE battle_log ADD COLUMN team TEXT`,
	} {
		_, _ = db.Exec(stmt)
	}
	// old rows: fill empty string to avoid Scan NULL->string error.
	_, _ = db.Exec(`UPDATE battle_log SET owner='' WHERE owner IS NULL`)
	_, _ = db.Exec(`UPDATE battle_log SET team='' WHERE team IS NULL`)
}

// execBatch 在一个事务里对每组参数执行同一条语句(upsert 批量写入用)。
func execBatch(db *sql.DB, query string, rows [][]any) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(query)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.Exec(r...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// replaceAll 在一个事务里清空本账号在 table 的所有行,再按 rows 批量插入(全量快照替换用)。
func (sc *Scoped) replaceAll(table, insertSQL string, rows [][]any) error {
	tx, err := sc.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM `+table+` WHERE account=?`, sc.account); err != nil {
		return err
	}
	stmt, err := tx.Prepare(insertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err = stmt.Exec(r...); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ensureGatherKind 给旧库补 gather_point.kind 列(幂等;区分采集物与传送点)。
// ensureBattleRoundUnique 先清理重复行，再建唯一索引。
//
// 为什么不能在 CREATE TABLE 脚本里直接建：
// 旧库里 battle_round 没有唯一约束，重连/重放已经插出了重复行
// （实测某个真实库 78 行里有 19 组重复）。此时 CREATE UNIQUE INDEX 会报
// "UNIQUE constraint failed"，而它在建表脚本里是**致命**的 ——
// 整个 New() 返回错误，服务根本起不来（不是某个功能坏掉，是进程启动失败）。
//
// 所以顺序必须是：先去重（每组保留 id 最小的一条）-> 再建索引。
func ensureBattleRoundUnique(db *sql.DB) {
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
WHERE type='index' AND name='idx_bround_uniq'`).Scan(&n); err == nil && n > 0 {
		return
	}
	_, _ = db.Exec(`DELETE FROM battle_round WHERE id NOT IN (
    SELECT MIN(id) FROM battle_round
    GROUP BY account, battle_row, IFNULL(battle_id,''), IFNULL(round,-1), IFNULL(state_type,-1))`)
	_, _ = db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_bround_uniq
  ON battle_round(account, battle_row, IFNULL(battle_id,''), IFNULL(round,-1), IFNULL(state_type,-1))`)
}

func ensureGatherKind(db *sql.DB) {
	_, _ = db.Exec(`ALTER TABLE gather_point ADD COLUMN kind TEXT`)
}

// migrateThrowBroken 旧库补 broken 列(幂等,已存在时报错忽略)。
// broken = 命中精灵但捕获失败(碎球): 由 0x1983 响应没有 f4(新精灵)时标记。
func migrateThrowBroken(db *sql.DB) {
	_, _ = db.Exec(`ALTER TABLE throw_log ADD COLUMN broken INTEGER DEFAULT 0`)
}
