// Package pipeline 消费抓包引擎解密出的应用层消息流:归属账号、更新宠物库、产生获得事件,
// 维护实时地图与眠枭之星状态,并经 server 广播给前端。
// 文件划分:pets(宠物入库/事件)/ position(实时地图/分层)/ stars(眠枭之星判定)。
package pipeline

import (
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/pb"
	"github.com/whoisnian/rocom-capture/internal/pet"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/server"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

// grace 是「初始快照」的判定余量(秒):add_time 早于服务启动前 grace 的宠物视为存量仓库,
// 不产生获得事件;服务运行期间新捕捉的宠物 add_time≈当前,才推事件。
const grace = 120

// Pipeline 持有消费循环的全部依赖与状态。非并发安全:所有状态只在 Run 的单 goroutine 内读写。
type Pipeline struct {
	st      *store.Store
	db      *gamedata.DB
	srv     *server.Server
	startTS int64

	// connAccount: GCP 连接(connID)→账号("UID:"+user_id)。同一客户端 IP 可能同时跑多个
	// 账号(不同设备经 NAT 同 IP、或不同游戏服),故按 user_id 而非 IP 归属:抓到某连接的
	// LOGIN_RSP 时解析 user_id 建映射。登录回包自身也带背包/队伍/奖牌快照,须先登记再归属。
	// 从库中预热已知映射:配合会话密钥缓存,抓包服务重启后无需再等登录回包即可归属消息。
	connAccount map[string]string
	// avatarCache: 账号 -> actorID -> 同世界玩家累积状态(见 mergeAvatars)
	avatarCache map[string]map[uint64]*scene.PlayAvatar
	// ops: opcode 最后到达时间, 供脚本判定界面状态(背包/精灵编队/地图)
	ops          *opSeen
	tp           *teleportSeen
	ge           *gatherSeen
	gatherTracks map[string]*gatherTrack // 连接 -> 静态采集点扫描状态(见 gather_track.go)
	gatherMu     sync.Mutex
	lastOpFlush  int64 // 上次注入 opSeen 快照的时间(限频用)
	// forceAcc 非空时,所有消息都归到这个账号(离线回放: pcap 常从会话中途开始,
	// 没有登录包就无从归属,全靠它)。	// lastCatchThrowID 是最近一次 0x1982(捕捉完成请求)带的 throw_id。
	// 0x1983 到达时用它精确定位是哪一发投掷, 避免靠时间邻近猜错。
	lastCatchThrowID int64

	forceAcc   string
	warnedSole bool // 是否已提示过「回退到唯一已知账号」
	conns      map[string]*connState
	accts      map[string]*acctState
	// spawns: 野怪刷新点采集态(见 spawnpoints.go)。只在这个 goroutine 里读写。
	spawns *spawnCollector
}

// connState 是单条 GCP 连接的实时地图状态。场景 res 与区域只在切场景/跨触发体时下发、
// 游戏中途不重发,故经 store 的 sessions 表落盘,重启后预热恢复(否则虽能解密移动包,
// 却因不知当前 res 而无法定位底图——移动包只带 scene_cfg_id)。
type connState struct {
	res  int32 // 当前 scene_res_cfg_id(s2c 进入/传送更新;0=未知)
	room int32 // 家园房屋等级(家园室内选分层底图,非家园为 0)
	// areas: area_func_id → 该 func 下已进入的 area_id 集合。由服务器的区域进/出事件维护
	// (见 scene.ParseAreaActs),是「玩家当前在洞穴/几楼」的权威依据。一个 func 可含多个
	// area(如信仰者村落一层同时进入 541030265/541030499),故按 func 存 area 集合:
	// 离开其中一个仍在该层,集合空了才算离开。
	areas map[uint32]map[uint32]bool
	layer *layerState    // 分层地图去抖状态(见 layerDebounce)
	stars *starTracker   // 眠枭之星观测态(换场景/传送即重置)
	wilds *wildTracker   // 野生宠物图层观测态(同上,见 wildpets.go)
	pos   scene.Position // 最近一次移动包/传送落点的玩家世界坐标(涂地要从这儿画到宠物那儿)
	// lastMr 是最近一次移动包的完整快照: 投掷瞬间的相机朝向(CtrlYaw/CtrlPitch)从这拿,
	// 用于球种弹道研究(投掷角度 vs fly_distance 的对应关系)。
	lastMr   scene.MoveReq
	// block 跟踪是否被屏障挡住(见 block.go)。
	block *blockTracker
	wildSeen map[uint64]scene.Position // 当前 AOI 里**全部**野生宠实体的位置(涂地用,不只稀有那几只)
	// recentActors 是近期见过的野生实体缓存: npc_id -> {cfgID,lv,pos}。
	// 捕捉通知(throw_catch_notify)只带 actor_id, 要显示抓到什么只能回查这里。
	recentActors map[uint64]recentActor
	pendantRid   int32      // 最近一次挂件交互(0x0272)的刷新行 id,等回包(0x0273)确认
	home         *homeState // 家园小窝图层状态(仅在家园场景内非空,见 home.go)
	// 参观好友世界时看到的是**好友的**花种(见 flowers.go):visitOwner 是那个世界的主人 uin
	// (0x039d 给出,0=在自己的世界),visitFlowers 是那套花(只在内存里,离开即弃,绝不入库)。
	visitOwner   uint32
	visitFlowers map[uint64]store.FlowerRow
	crackEgg     uint32 // 最近一次破壳请求(0x030b)的 egg_gid,回包确认后把这颗蛋删掉
	// battle:当前连接正在进行的战斗(普通对战/龙棋士)。只用于捕获事件页的「战斗信息」行,
	// 仅内存、不落库;0x132c 结算时清除,下一场 0x1316 直接覆盖(见 battle.go)。
	battle *battleState
}

// acctState 是单个账号的消费状态。
type acctState struct {
	sweep *petSweep // 正在累积的分页宠物列表快照(末页对账,见 petSweep)
	// zoneGot: camp → 该区已收集数合计(服务器口径,各形态相加);nil=尚未从库预热。
	// 用作星星判定的守卫(见 sweepStars)。
	zoneGot map[int32]int32
	// starKnown: 已确认的星星状态(库内快照,只写增量);nil=尚未从库预热。
	starKnown map[int32]int
	eggSweep  *eggSweep // 正在累积的分页背包快照(末页对账,见 eggs.go)
	bagSweep  *bagSweep // 正在累积的分页背包物品快照(末页对账,见 bag.go)
	// wildOwnedSig: 上次推送野生宠物标记时「已收集的满声音进化链」摘要(见 voiceOwned),
	// 宠物增减后对比它决定要不要重推。
	wildOwnedSig string
	// rideSeenAt: 最近一次收到 ride_move=true 的时刻(UnixMilli)。
	// 实测 ride_move 会在骑乘期间高频 true/false 翻转(1-2ms 一次), 只取最后一帧
	// 会随机落在 false 上, 导致 riding 误判。故用「最近 2 秒内出现过 true」作窗口判定。
	rideSeenAt int64
	lastPos    map[string]any // 最近推送的位置载荷(layerOnly 更新时合并回缓存)
}

// New 创建消费管线并从库中预热连接归属/场景状态(抓包服务重启后无缝续接)。
func New(st *store.Store, db *gamedata.DB, srv *server.Server) *Pipeline {
	p := &Pipeline{
		st: st, db: db, srv: srv,
		startTS:     time.Now().Unix() - grace,
		connAccount: map[string]string{},
		ops:         newOpSeen(),
		tp:          newTeleportSeen(),
		ge:          newGatherSeen(),
		conns:       map[string]*connState{},
		accts:       map[string]*acctState{},
	}
	p.spawns = p.newSpawnCollector()
	if saved, err := st.LoadSessionAccounts(); err == nil {
		p.connAccount = saved
	}
	// 启动时预热位置快照: 客户端静止时不发 0x0133(实测站立 41 秒 0 个移动包),
	// 只靠内存缓存会导致重启后 hasPosition 长期 false, 前端拿不到坐标/乘骑/朝向。
	// 时限 7 天: 太久远的位置回显反而误导。
	if saved := st.LoadPositions(7 * 24 * time.Hour); saved != nil {
		for acc, pl := range saved {
			p.acct(acc).lastPos = pl
		}
	}
	if saved, err := st.LoadSessionScenes(); err == nil {
		for id, s := range saved {
			cs := p.conn(id)
			cs.res, cs.room = s.Res, s.Room
			for fn, ids := range s.Areas {
				set := map[uint32]bool{}
				for _, a := range ids {
					set[a] = true
				}
				if len(set) > 0 {
					if cs.areas == nil {
						cs.areas = map[uint32]map[uint32]bool{}
					}
					cs.areas[fn] = set
				}
			}
		}
	}
	return p
}

// soleAccount 返回唯一已知账号；零个或多个时返回空串。
//
// 用于「连接无归属且无可信登录包」的退路（单开玩家最常见）。
func (p *Pipeline) soleAccount() string {
	seen := ""
	for _, a := range p.connAccount {
		if a == "" {
			continue
		}
		if seen != "" && seen != a {
			return "" // 多个不同账号，无法判定
		}
		seen = a
	}
	if seen != "" {
		return seen
	}
	// connAccount 为空时再看已落库账号
	accs := p.st.AccountList()
	if len(accs) == 1 {
		return accs[0]
	}
	return ""
}

// conn 返回(必要时创建)某连接的状态。
func (p *Pipeline) conn(id string) *connState {
	cs := p.conns[id]
	if cs == nil {
		cs = &connState{block: newBlockTracker()}
		p.conns[id] = cs
	}
	return cs
}

// acct 返回(必要时创建)某账号的状态。
func (p *Pipeline) acct(acc string) *acctState {
	as := p.accts[acc]
	if as == nil {
		as = &acctState{}
		p.accts[acc] = as
	}
	return as
}

// Run 消费 eng.Out 直到通道关闭(离线回放结束时)。
func (p *Pipeline) Run(eng *capture.Engine) {
	// GCP 层心跳(0x9001)：唯一可靠的在线信号。玩家静止时不发移动包，
	// 但心跳一直在跑，所以在线判定必须靠它而不是位置包时间。
	eng.OnHeartbeat = func(connID string) {
		acc := p.connAccount[connID]
		if acc == "" {
			acc = p.soleAccount()
			if acc != "" {
				p.connAccount[connID] = acc
			}
		}
		if acc != "" {
			store.NoteHeartbeat(acc)
		}
	}
	for m := range eng.Out {
		p.handle(m)
	}
	// 通道关闭(离线回放跑完):把还攒在内存里的观测强制落库,否则最后几秒的包会丢。
	p.FlushSpawn(true)
}

func (p *Pipeline) handle(m capture.Message) {
	if int32(m.Opcode) == 425 || int32(m.Opcode) == 426 {
		log.Printf("[HB-ENTRY] op=%d sess=%s acc=%q", m.Opcode, m.Session, p.connAccount[m.Session])
	}
	server.NoteOpcode(int32(m.Opcode), m.Direction == gcp.S2C)
	p.DumpOp(m)
	server.NotePacket(m)
	// 登录回包:解析 user_id → 账号并登记 connID 映射(必须在下面归属 acc 之前)。
	if m.Direction == gcp.S2C && m.Opcode == pet.OpLoginRsp {
		p.registerLogin(m)
	}
	acc := p.connAccount[m.Session]
	if acc == "" {
		if p.forceAcc != "" {
			acc = p.forceAcc // 离线回放: 无登录包也能归属
		} else {
			// 实时模式下 acc 来自登录包。但会话密钥是从缓存恢复的（服务重启后
			// 客户端不会重发登录包），connAccount 里存的 conn_id 又是**旧 IP 组合**
			// （玩家换网络/换节点后 IP 变了），于是匹配不上、全部消息被丢弃。
			// 实测：sessions 表存 36.155.183.142|100.116.95.119，
			//       当天实际连接是 36.155.166.82|100.70.43.68。
			// 退路：只有一个已知账号时直接归属它（单开玩家最常见）。
			acc = p.soleAccount()
			if acc == "" {
				return // 多账号且无法判定，丢弃
			}
			if !p.warnedSole {
				p.warnedSole = true
				log.Printf("连接 %s 无账号归属，回退到唯一已知账号 %s", m.Session, acc)
			}
			p.connAccount[m.Session] = acc
		}
	}

	// 去抖中的层变化需要「过一会儿再看一眼」才能采纳,而玩家可能站着不动、迟迟没有下一个移动包。
	// 故借该连接的任意一条消息(心跳等,实测约 1.6s 一条)把去抖推进到底。
	if cs := p.conns[m.Session]; cs != nil && cs.layer != nil && !cs.layer.since.IsZero() {
		p.settleLayer(m.Session, acc, m.Time)
	}

	// 刷新点攒批落库:限频检查(常态是两次整数比较),攒够行数或到间隔才真的写。
	// 放在分发之前,保证高频的 AOI 通道(m=0x0414)不会被任何 return 提前跳过。
	p.FlushSpawn(false)
	// 精灵蛋与宠物、场景都相关(破壳回包同时带新宠物,收蛋通知也走奖励通道),
	// 故不参与「消费即返回」的分发,单独过一遍。
	p.handleEgg(m, acc)
	// 背包整包下发(0x1344),只写库不消费其他分发。
	// 记录所有消息的到达时间, 供界面状态判定
	p.ops.note(uint32(m.Opcode))
	// 每 500ms 最多注入一次快照, 避免每条消息都分配 map
	p.flushOpSeenLocked()

	if p.handleBag(m, acc) {
		return
	}
	// 投掷(丢球)统计(二开新增): 0x0200/0x0201, 独立 opcode, 消费即返回。
	if p.handleThrow(m, acc) {
		return
	}
	// 回顾(精灵报告)统计(二开新增): 0x0253/0x0255, 独立 opcode。
	if p.handleReport(m, acc) {
		return
	}
	// 魔力值(角色血量, 2026-12-09 接入): 0x0208 变化 / 0x0415 复活传送。
	// 此前 scene 层解析完整但 pipeline 0 处引用, 抓到了不落库。
	if p.handleMagicHp(m, acc) {
		return
	}
	// 战斗信息只广播、不消费消息,放在场景/宠物分发之前(0x132c 两处都要看)。
	p.handleBattleInfo(m, acc)

	if p.handleScene(m, acc) {
		return
	}
	p.handlePet(m, acc)
}

// registerLogin 从登录回包解析 user_id/昵称,登记连接归属并落盘。
func (p *Pipeline) registerLogin(m capture.Message) {
	id, name, ok := pet.ParseLoginAccount(m.AppBody)
	if !ok {
		return
	}
	acc := "UID:" + strconv.FormatUint(id, 10)
	nick := name
	if nick == "" {
		nick = "?"
	}
	if p.connAccount[m.Session] != acc { // 同一登录会重复下发,仅首次记日志并落盘映射
		log.Printf("用户 %s (%s) 登录成功 [%s]", acc, nick, m.Session)
		p.st.SaveSessionAccount(m.Session, acc)
	}
	p.connAccount[m.Session] = acc
	if name == "" {
		name = acc
	}
	p.st.UpsertAccount(acc, name)
}

// PetTotal 返回全部账号的宠物数合计(离线回放结束时的汇总日志用)。
func (p *Pipeline) PetTotal() int {
	accs, _ := p.st.ListAccounts()
	n := 0
	for _, a := range accs {
		n += a.PetCount
	}
	return n
}

// AccountCount 返回已知账号数。
func (p *Pipeline) AccountCount() int {
	accs, _ := p.st.ListAccounts()
	return len(accs)
}

// catchWayName 由 catch_way 推断获得方式(实测:1=捕捉、3=孵蛋;其余未知归"获得")。
// 例外:共同捕捉转赠的宠物 catch_way 仍是 1,但对接收方应记「赠送获得」而非「捕捉」——
// 据 together_catch_info 区分(related_uin=接收方、catched_uin=捕捉方):本账号是接收方且非捕捉方即为受赠。
func catchWayName(pd *pb.PetData, acc string) string {
	if tci := pd.GetTogetherCatchInfo(); tci != nil {
		if uid, ok := uidFromAcc(acc); ok &&
			tci.GetRelatedUin() == uid && tci.GetCatchedUin() != 0 && tci.GetCatchedUin() != uid {
			return "赠送获得"
		}
	}
	switch pd.GetCatchWay() {
	case 1, 4, 5:
		return "捕捉" // 1=普通/战斗外捕捉, 4=花种(稀兽)战斗内捕捉, 5=传说精灵战后(耗体力)捕捉
	case 3:
		return "孵蛋"
	default:
		return "获得"
	}
}

// uidFromAcc 从账号标识("UID:<user_id>")取回 user_id。
func uidFromAcc(acc string) (uint32, bool) {
	s, ok := strings.CutPrefix(acc, "UID:")
	if !ok {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// SetForceAccount 设置强制归属账号(离线回放用)。
func (p *Pipeline) SetForceAccount(acc string) { p.forceAcc = acc }

// flushOpSeenLocked 把 opcode 到达时间快照注入 server(限频 500ms)。
//
// 每条消息都分配 map 太浪费, 界面判定只要 500ms 精度足够。
func (p *Pipeline) flushOpSeenLocked() {
	now := time.Now().UnixMilli()
	if now-p.lastOpFlush < 500 {
		return
	}
	p.lastOpFlush = now
	if p.srv != nil && p.ops != nil {
		p.srv.SetOpSeen(&server.OpSeen{Age: p.ops.snapshot()})
	}
}

// TeleportResult 返回某账号最近一次世界地图传送请求的结果。
func (p *Pipeline) TeleportResult(acc string) *TeleportResult {
	if p == nil || p.tp == nil {
		return nil
	}
	return p.tp.get(acc)
}

// GatherEvents 返回某账号最近的采集动作记录。
func (p *Pipeline) GatherEvents(acc string) []GatherEvent {
	if p == nil || p.ge == nil {
		return nil
	}
	return p.ge.get(acc)
}

// gatherTrack 返回某连接的采集点扫描状态(懒建)。
func (p *Pipeline) gatherTrack(conn string) *gatherTrack {
	if p == nil || conn == "" {
		return nil
	}
	p.gatherMu.Lock()
	defer p.gatherMu.Unlock()
	if p.gatherTracks == nil {
		p.gatherTracks = map[string]*gatherTrack{}
	}
	if p.gatherTracks[conn] == nil {
		p.gatherTracks[conn] = newGatherTrack()
	}
	return p.gatherTracks[conn]
}

// recentActor 是近期见过的野生实体快照, 用于捕捉后回填目标信息。
type recentActor struct {
	cfgID  int32
	lv     int32
	pos    scene.Position
	seenAt time.Time
	// trace 是最近几次位置快照, 用于估算移动方向/速度(预测下一位置)。
	// 实测(2026-12-06): 移动中的野怪会在移动后重新下发 actor_enter,
	// 每次坐标都有变化(噼啪鸟静止不动, 但普通野怪如 9275247476029259941
	// 3 秒内从 (433401,709096) 走到 (433547,708786))。
	trace []tracePoint
	// movePath 是服务器下发的移动路径(server_move act), Points 为路径点序列;
	// moveTarget 是转身目标(turn_to act)。两者都是「下一步去哪」的权威来源。
	movePath   scene.NpcMovePath
	moveTarget scene.Position
}

// tracePoint 是实体轨迹里的一个采样点。
type tracePoint struct {
	x int32
	y int32
	z int32
	t time.Time
}
