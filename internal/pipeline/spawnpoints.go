package pipeline

// 野怪刷新点采集(二开新增)。
//
// 数据来源就是已有的 AOI 通道,**不新增任何解析**:
//   - 0x0414 ZONE_SCENE_PLAY_ACTS_NOTIFY(实测 6546 次/会话,野怪主通道)
//   - 0x0413 ZONE_SCENE_PLAY_ACTS_BATCH_NOTIFY、0x014a 进场景周边快照
// 这三条路径都已调 observeWilds,而 observeWilds 会把每个野生实体记进 cs.recentActors
// (见 wildpets.go)。故本文件只**读那份缓存**,不再走一遍 scene.ParseActorEnter:同一个包
// 解析两次既浪费又容易和 wildpets 的口径分叉。
//
// HarvestSpawn 的判据是 recentActor.seenAt == 本包时刻:observeWilds 每收一只野生宠都用同一
// 个 now 写 seenAt,于是「扫一遍缓存、挑出时刻等于本包的条目」恰好等价于「数这一包里的
// actor_enter」,一次字节都不碰。
//
// 落盘不在消费循环里同步做:攒到阈值或到时间才开一次事务(见 FlushSpawn)。抓包主流程只多
// 了一次缓存遍历与若干次浮点比较——不写库、不加锁、不打日志。

import (
	"log"
	"math"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

const (
	// spawnFlushEvery 是落盘间隔。刷怪是低频事件,攒 5 秒落一次既有断点续传的粒度,又不会让
	// 写连接被频繁抢占。
	spawnFlushEvery = 5 * time.Second
	// spawnFlushRows 是另一条落盘触发线:待落库的行数到这儿就写一次。离线回放几秒跑完一整份
	// pcap,按时间根本攒不到一次落盘,故同时按行数计(与 server/paint.go 的两条线同思路)。
	spawnFlushRows = 256
	// spawnMaxBatch 是单次事务最多写多少行。写连接与抓包主流程共用一条(SQLite 写入串行化,
	// 见 store.New),故宁可多提交几次,也不让一个事务长时间占住它。
	spawnMaxBatch = 512
)

// spawnAnchor 是内存里的一个刷新点候选:锚点坐标 + 自上次落库以来的增量。
type spawnAnchor struct {
	scene  int32
	cfgID  int32
	x, y   int32
	z      int32
	count  int32 // 未落库的增量(>0 才需要写)
	first  int64 // 首次观测(UnixMilli)
	last   int64 // 最近观测(UnixMilli)
	name   string
	actor  uint64
	lv     int32
}

// spawnScene 是一个场景内的全部锚点。
type spawnScene struct {
	// grid: 量化格 -> 锚点下标。一格可能存多个锚点(相距 >5m 的两点恰落进同一格),比对时
	// 逐个算水平距离,故存切片而不是单值。
	grid    map[[2]int32][]int
	anchors []*spawnAnchor
}

// spawnCollector 是全部连接的采集态。只由 pipeline 的单 goroutine 读写,故无需加锁。
type spawnCollector struct {
	scenes map[int32]*spawnScene
	// marks: 连接 -> 已并入库的最新消息时刻(UnixMilli)。启动时从库预热,断点续传的判据。
	marks     map[string]*store.SpawnWatermark
	db        *gamedata.DB
	dirty     int       // 待落库的锚点数
	lastFlush time.Time // 上次落库时刻(墙钟,只用来限频)
}

// newSpawnCollector 建采集态并从库预热水位(重启后续接,不必从头再数)。
func (p *Pipeline) newSpawnCollector() *spawnCollector {
	c := &spawnCollector{
		scenes: map[int32]*spawnScene{},
		marks:  p.st.LoadSpawnWatermarks(),
		db:     p.db,
	}
	if n := len(c.marks); n > 0 {
		log.Printf("刷新点采集: 恢复 %d 条连接水位(断点续传)", n)
	}
	if n, err := p.st.CountSpawnPoints(); err == nil && n > 0 {
		log.Printf("刷新点采集: 库内已有 %d 个刷新点", n)
	}
	return c
}

// HarvestSpawn 把一条消息里**已解析好的**实体并入刷新点库。
//
// 调用点在 observeWilds 内部:actors 就是同一份 body 由 scene.ParseActorEnter(或快照路径的
// ParseSceneActors)刚解析出来的那一片,故**一次包只解析一遍**。刻意不读 cs.recentActors:
// 那份缓存里的坐标会被 server_move 路径更新成「移动目标」而不是实体当前位置,拿它当刷新点
// 会把点撒到它要走过去的地方。
//
// 只认野生宠实体(IsWildPet:自带身高体重,判据见 scene.NpcActor);静态 NPC/采集物/传送点
// 不是刷新点。不做任何 I/O。
func (p *Pipeline) HarvestSpawn(conn, acc string, actors []scene.NpcActor, now time.Time) {
	c := p.spawns
	if c == nil {
		return
	}
	cs := p.conns[conn]
	if cs == nil || len(actors) == 0 || cs.res == 0 {
		return // 不知道当前场景就无法给坐标定归属,宁可不记(同场景内后续包会补上)
	}
	nowMs := now.UnixMilli()
	if nowMs <= 0 {
		return
	}
	// 水位:早于(或等于)它的包已经并进库了 —— 重启后重喂同一份 pcap、或同一份回放再跑一遍
	// 都属于这种,再数一次只会把 count 虚增。整条消息跳过。
	wm := c.marks[conn]
	if wm != nil && nowMs <= wm.LastMs {
		wm.Skipped++
		return
	}

	ss := c.scenes[cs.res]
	if ss == nil {
		ss = &spawnScene{grid: map[[2]int32][]int{}}
		c.scenes[cs.res] = ss
	}

	hit := 0
	for _, a := range actors {
		if !a.IsWildPet() || a.CfgID == 0 {
			continue // 只要野生宠;静态 NPC/采集物/星星都没有身高体重
		}
		// 第二道闸:必须在**可丢球捕捉清单**里,否则是家园里摆着的自己的宠物/剧情 NPC。
		// 家园宠同样带身高体重叫声(见 wildpets.go wildMatch 的说明),只靠身高体重会把
		// 幽星光、鸭吉吉这类家养实体当成野怪刷点,实测回放会混进 30001/30002 家园场景的行。
		if _, catchable := p.db.NpcPetBase(uint32(a.CfgID)); !catchable {
			continue
		}
		if a.Pos.X == 0 && a.Pos.Y == 0 {
			continue // 坐标缺失(解析不全)不能当刷新点
		}
		ss.merge(c, cs.res, a.CfgID, a.ActorID, a.Pos, a.Lv, nowMs)
		hit++
	}
	if hit == 0 {
		return // 这一包没有野生实体(纯区域进/出、移动路径等),不动水位
	}
	if wm == nil {
		wm = &store.SpawnWatermark{ConnID: conn}
		c.marks[conn] = wm
	}
	if acc != "" {
		wm.Account = acc
	}
	wm.LastMs = nowMs
	wm.Packets++
	wm.Observations += int64(hit)
	c.dirty++
}

// merge 把一个观测并进内存锚点表:5m 内命中已有锚点就累加,否则新建一个。
func (ss *spawnScene) merge(c *spawnCollector, res, cfgID int32, actorID uint64,
	pos scene.Position, lv int32, nowMs int64) {
	r := int32(store.SpawnMergeRadius)
	cell := [2]int32{floorDivI32(pos.X, r), floorDivI32(pos.Y, r)}

	// 查邻接 9 格:量化边界两侧的两个点(如 x=499 与 x=501)会落进不同格,只看本格会把同一个
	// 刷新点拆成两个。
	for dy := int32(-1); dy <= 1; dy++ {
		for dx := int32(-1); dx <= 1; dx++ {
			for _, idx := range ss.grid[[2]int32{cell[0] + dx, cell[1] + dy}] {
				a := ss.anchors[idx]
				if !spawnNear(pos, a) {
					continue
				}
				a.count++
				if nowMs > a.last {
					a.last = nowMs
				}
				a.actor = actorID
				if a.lv == 0 && lv != 0 {
					a.lv = lv
				}
				if a.name == "" {
					a.name = spawnSpeciesName(c, cfgID)
				}
				c.dirty++
				return
			}
		}
	}
	// 新刷新点:锚点坐标即本次观测,之后不再漂移(每次写入都命中同一行)。
	a := &spawnAnchor{
		scene: res, cfgID: cfgID,
		x: pos.X, y: pos.Y, z: pos.Z,
		count: 1, first: nowMs, last: nowMs, actor: actorID, lv: lv,
		name: spawnSpeciesName(c, cfgID),
	}
	ss.anchors = append(ss.anchors, a)
	ss.grid[cell] = append(ss.grid[cell], len(ss.anchors)-1)
	c.dirty++
}

// spawnNear 判断观测是否落在锚点的归并半径内。
//
// 只用**水平**距离:野怪在地面上,同一实体上下浮动(飞行/跳跃)的 z 差可达米级,把 z 当硬
// 约束会漏并。z 超过 20m 才否决——那显然是另一处地形,不该合并。
func spawnNear(pos scene.Position, a *spawnAnchor) bool {
	if math.Hypot(float64(pos.X-a.x), float64(pos.Y-a.y)) > store.SpawnMergeRadius {
		return false
	}
	dz := pos.Z - a.z
	return dz <= 2000 && dz >= -2000
}

// spawnSpeciesName 把野怪 NPC 的 npc_cfg_id 解析成形态名(npcCfgID -> petbase -> 名字)。
// 必须绕这一跳:直接按 conf_id 查 petbase 表是另一套编号,查不到。
func spawnSpeciesName(c *spawnCollector, npcCfgID int32) string {
	if c.db == nil {
		return ""
	}
	base, ok := c.db.NpcPetBase(uint32(npcCfgID))
	if !ok {
		return ""
	}
	if info, ok := c.db.PetBase(base); ok {
		return info.Name
	}
	return ""
}

// floorDivI32 做向下取整的整除(Go 的 / 向零取整,负数会算错格)。
func floorDivI32(v, d int32) int32 {
	q := v / d
	if (v%d != 0) && ((v < 0) != (d < 0)) {
		q--
	}
	return q
}

// FlushSpawn 把攒下的观测与水位落库。force=true 时无条件写(离线回放结束、进程退出前)。
//
// 由 handle() 每条消息顺手调一次(限频到 spawnFlushEvery / spawnFlushRows),常态开销是两次
// 整数比较与一次时间比较,没有脏数据就立即返回。
func (p *Pipeline) FlushSpawn(force bool) {
	c := p.spawns
	if c == nil || c.dirty == 0 {
		return
	}
	if !force && c.dirty < spawnFlushRows && time.Since(c.lastFlush) < spawnFlushEvery {
		return
	}

	// 汇总待写行(同一锚点在这批里可能被并了多次,count 已是累计增量,故一锚点一行)。
	batch := make([]store.SpawnPoint, 0, 64)
	for _, ss := range c.scenes {
		for _, a := range ss.anchors {
			if a.count <= 0 {
				continue
			}
			batch = append(batch, store.SpawnPoint{
				SceneResID: a.scene, CfgID: a.cfgID, Name: a.name, Lv: a.lv,
				X: a.x, Y: a.y, Z: a.z, Count: a.count,
				FirstSeen: a.first, LastSeen: a.last,
				Source: "aoi", ActorID: a.actor,
			})
		}
	}
	marks := make([]store.SpawnWatermark, 0, len(c.marks))
	for _, w := range c.marks {
		if w.LastMs > 0 {
			marks = append(marks, *w)
		}
	}
	if len(batch) == 0 && len(marks) == 0 {
		c.dirty = 0
		return
	}

	// 单次事务限行:超出就分批提交,别让那条共用的写连接被一个事务长时间占住。
	written := 0
	for len(batch) > 0 {
		n := min(len(batch), spawnMaxBatch)
		k, err := p.st.ExecuteSpawn(batch[:n], marks)
		if err != nil {
			log.Printf("刷新点落库失败(本批 %d 行): %v", n, err)
			break // 失败就停手:锚点的 count 不清零,下一轮再试(不丢观测)
		}
		written += k
		batch = batch[n:]
		marks = nil // 水位幂等覆盖,跟第一批写一次即可
	}
	if len(batch) == 0 {
		// 全部写成功后才把增量归零,否则下一轮会漏数。
		for _, ss := range c.scenes {
			for _, a := range ss.anchors {
				a.count = 0
			}
		}
		c.dirty = 0
	}
	c.lastFlush = time.Now()
	if written > 0 {
		log.Printf("刷新点落库: %d 行(库存 %d 点)", written, spawnPointTotal(c))
	}
}

// spawnPointTotal 汇总内存里的锚点数(日志用,不查库)。
func spawnPointTotal(c *spawnCollector) int {
	n := 0
	for _, ss := range c.scenes {
		n += len(ss.anchors)
	}
	return n
}
