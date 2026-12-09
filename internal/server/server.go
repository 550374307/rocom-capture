// Package server 提供 REST API、SSE 实时推送,并 embed 前端静态资源。
// 文件划分:api_pets(宠物/事件/筛选)/ api_map(实时地图)/ stream(SSE)/ hub(广播中心)。
package server

import (
	"embed"
	"encoding/json"
	"io/fs"
	"net/http"
	"sort"
	"strings"
	"sync"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"time"
)

//go:embed all:web
var webFS embed.FS

// Server 聚合存储、广播中心与路由。
type Server struct {
	store    *store.Store
	hub      *Hub
	mux      *http.ServeMux
	db       *gamedata.DB
	medals   []gamedata.MedalEntry
	medalIDs map[string][]uint32 // 奖牌名 -> id 列表(同名多枚时全含),用于把筛选名解析为 id
	icons    iconMeta

	// libMu 保护点位库/地形数据的懒加载（失败不缓存，见 loadWorldLib）。
	libMu            sync.Mutex
	posMu            sync.Mutex                   // 保护下列全部内存快照字段：lastPos/lastWild/lastHome/lastBattle/lastStamina/lastTeleports/lastMapBlocks/visitFlowers
	lastGatherEvents map[string][]GatherEventView // 账号 -> 最近采集动作(0x15b7/0x15b8)
	lastPos          map[string]map[string]any    // 账号 -> 最近一次位置(实时地图页加载时即时回显,不必等下一次移动)
	lastHeartbeat    map[string]time.Time         // 心跳包(425/426)最后到达时间，用于静止时的在线判定
	lastHbMu         sync.Mutex
	lastWild         map[string]any // 账号 -> 最近一次野生宠物标记(同上,免得进页面要等下一条 AOI 通知)
	// lastWildsAll 缓存「AOI 内全部可捕捉野怪」(不受 wildMatch 过滤), 供 /api/script/wilds
	lastWildsAll map[string][]map[string]any
	// lastAvatars 缓存同世界其他玩家(scene.PlayAvatar), 供 /api/online 联机页
	lastAvatars map[string][]scene.PlayAvatar
	// petMeta: cfgId -> AOI 里见过的宠物属性(性格/变异), 供联机页补投掷宠
	petMeta       map[int32]PetMeta
	lastHome      map[string]any // 账号 -> 最近一次家园小窝图层(同上;不在家园时为空列表)
	lastBattle    map[string]*battleLive
	lastStamina   map[string]*staminaLive          // 账号 -> 最近一次体力快照(飞行耗尽会摔死,脚本必须监控)
	lastTeleports map[string][]scene.TeleportEntry // 账号 -> 已解锁传送点(打开地图时抓 0x01df)
	lastMapBlocks map[string][]int32               // 账号 -> 已解锁地图区块
	// lastBlocked 是账号 -> 已确认的阻挡点(屏障/墙), 见 SetBlockedPoint。
	lastBlocked     map[string]map[[2]int32]blockedPointRec
	lastTeleportRsp map[string]*teleportRspRec // 账号 -> 最近一次传送响应(区分被拒/点歪)
	// 账号 -> 正在参观的那个世界的花种(见 api_flowers.go)。只在内存里:参观是临时状态,
	// 离开即弃,绝不能混进自己那套(库里的 flower_seed)。
	visitFlowers map[string]visitFlowerSet

	paint paintState // 涂地覆盖位图(自带锁,见 paint.go)

	opts Options

	// ops: 全局 opcode 最后到达时间快照(由 pipeline 注入)。
	// 用于脚本判定界面状态: 背包/精灵编队等界面一打开就有专属响应包。
	// fallbackScene: 账号 -> 上次会话落盘的场景 res。启动时从 sessions 表读一次,
	// 之后只读。用于服务刚重启、客户端还没发位置包时补上场景名(见
	// api_script_session_scene.go)。读多写零, 不需要锁。
	fallbackScene map[string]int32

	ops *OpSeen
}

// Options 是经启动参数交给前端的页面配置(GET /api/config)。
type Options struct {
	// PetsURL 是本机桌宠 rocom-pets 的本地监听(如 http://127.0.0.1:47831)。由**看页面的那台浏览器**
	// 去连,127.0.0.1 指的是浏览器所在的机器而不是网关。空 = 前端不探测,炫彩色卡只跳 rkpet。
	PetsURL string `json:"petsURL,omitempty"`
	// PetsToken 是 rocom-pets 本地接口的鉴权令牌,浏览器调它时放进 `Authorization: Bearer`。
	// 只能下发给页面(调用方是浏览器),所以能打开本页的人都看得到它;桌宠监听在 127.0.0.1 时,
	// 令牌只对那台电脑自己的浏览器有用。
	PetsToken string `json:"petsToken,omitempty"`
}

// iconMeta 是全局固定图标(每只宠物都一样,不随宠物下发):六维属性小图 + 异色/炫彩/污染标记图。
// 前端一次性拉取(GET /api/icons),供六维栏与标记徽标渲染。
type iconMeta struct {
	Stat          map[string]string `json:"stat"` // hp/attack/spAttack/defense/spDefense/speed -> 相对路径
	Type          map[string]string `json:"type"` // 系别中文名 -> 图标路径(筛选按钮用)
	Shiny         string            `json:"shiny,omitempty"`
	Colorful      string            `json:"colorful,omitempty"`
	ShinyColorful string            `json:"shinyColorful,omitempty"`
	Pollution     string            `json:"pollution,omitempty"`
	PartnerFrame  string            `json:"partnerFrame,omitempty"` // 搭档标记徽章橙色外框底(img_collect)
}

// New 创建 HTTP 服务。
func New(st *store.Store, hub *Hub, db *gamedata.DB, opts Options) *Server {
	s := &Server{store: st, hub: hub, mux: http.NewServeMux(), db: db, medals: db.AllMedals(), opts: opts}
	s.lastPos = map[string]map[string]any{}
	s.lastWild = map[string]any{}
	s.lastWildsAll = map[string][]map[string]any{}
	s.lastHome = map[string]any{}
	s.visitFlowers = map[string]visitFlowerSet{}
	s.medalIDs = map[string][]uint32{}
	for _, m := range s.medals {
		s.medalIDs[m.Name] = append(s.medalIDs[m.Name], m.ID)
	}
	// 六维编号 1-6:1生命 2物攻 3魔攻 4物防 5魔防 6速度(与 pet.ToPet 六维顺序一致)。
	s.icons = iconMeta{
		Stat: map[string]string{
			"hp":        db.AttributeTypeIcon(1),
			"attack":    db.AttributeTypeIcon(2),
			"spAttack":  db.AttributeTypeIcon(3),
			"defense":   db.AttributeTypeIcon(4),
			"spDefense": db.AttributeTypeIcon(5),
			"speed":     db.AttributeTypeIcon(6),
		},
		Type:          db.SkillDamTypeIcons(),
		Shiny:         db.StaticIcon("shiny"),
		Colorful:      db.StaticIcon("colorful"),
		ShinyColorful: db.StaticIcon("shiny_colorful"),
		Pollution:     db.StaticIcon("pollution"),
		PartnerFrame:  db.StaticIcon("partner_frame"),
	}
	s.loadSessionSceneFallback() // 场景兜底: 重启后不必干等玩家动一下
	s.routes()
	return s
}

// Hub 返回广播中心。
func (s *Server) Hub() *Hub { return s.hub }

// Handler 返回 http.Handler。
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/pets", s.handlePets)
	s.mux.HandleFunc("GET /api/pets/{gid}", s.handlePet)
	s.mux.HandleFunc("GET /api/events", s.handleEvents)
	s.mux.HandleFunc("GET /api/events/count", s.handleEventCount)
	s.mux.HandleFunc("DELETE /api/events", s.handleClearEvents)
	s.mux.HandleFunc("GET /api/filter-options", s.handleFilterOptions)
	s.mux.HandleFunc("GET /api/stats", s.handleStats)
	s.mux.HandleFunc("GET /api/medals", s.handleMedals)
	s.mux.HandleFunc("GET /api/name-options", s.handleNameOptions)
	s.mux.HandleFunc("GET /api/icons", s.handleIcons)
	s.mux.HandleFunc("GET /api/config", s.handleConfig)
	s.mux.HandleFunc("GET /api/boxes", s.handleBoxes)
	s.mux.HandleFunc("GET /api/teams", s.handleTeams)
	s.mux.HandleFunc("GET /api/mainpet", s.handleMainPet)
	s.mux.HandleFunc("GET /api/evolution", s.handleEvolution)
	s.mux.HandleFunc("GET /api/pet-page", s.handlePetPage)
	s.mux.HandleFunc("GET /api/accounts", s.handleAccounts)
	s.mux.HandleFunc("GET /api/battles", s.handleBattles)
	s.mux.HandleFunc("GET /api/worldmap", s.handleWorldMapExplore)
	s.mux.HandleFunc("GET /api/bag", s.handleBag)
	s.mux.HandleFunc("GET /api/battles/count", s.handleBattleCount)
	s.mux.HandleFunc("GET /api/battles/{id}", s.handleBattle)
	s.mux.HandleFunc("GET /api/battles/{id}/rounds", s.handleBattleRounds)
	s.mux.HandleFunc("GET /api/battlerounds/{rid}", s.handleBattleRound)
	s.mux.HandleFunc("GET /api/position", s.handlePosition)
	// 脚本/自动化对接(只读、精简、高频轮询友好)
	s.mux.HandleFunc("GET /api/script/position", s.handleScriptPosition)
	s.mux.HandleFunc("GET /api/script/ui_state", s.handleScriptUIState)
	s.mux.HandleFunc("GET /api/script/player_state", s.handleScriptPlayerState)
	s.mux.HandleFunc("GET /api/script/characters", s.handleScriptCharacters)
	s.mux.HandleFunc("GET /api/script/teleport_result", s.handleScriptTeleportResult)
	s.mux.HandleFunc("GET /api/script/wildpets", s.handleScriptWildPets)
	s.mux.HandleFunc("GET /api/script/wilds", s.handleScriptWildsAll)
	s.mux.HandleFunc("GET /api/script/snapshot", s.handleScriptSnapshot)
	// 跑图路线(二开):存/取/分享/脚本逐点导航
	s.mux.HandleFunc("GET /api/routes", s.handleRoutes)
	s.mux.HandleFunc("POST /api/routes", s.handleRoutes)
	s.mux.HandleFunc("GET /api/routes/{id}", s.handleRouteByID)
	s.mux.HandleFunc("DELETE /api/routes/{id}", s.handleRouteByID)
	s.mux.HandleFunc("POST /api/routes/{id}/share", s.handleRouteShare)
	s.mux.HandleFunc("POST /api/routes/import", s.handleRouteImport)
	s.mux.HandleFunc("GET /api/script/route", s.handleScriptRoute)
	s.mux.HandleFunc("GET /api/script/battle", s.handleScriptBattle)
	// 系别克制与技能参数(战斗模拟/脚本用)
	s.mux.HandleFunc("GET /api/type-chart", s.handleTypeChart)
	s.mux.HandleFunc("GET /api/restraint", s.handleRestraint)
	s.mux.HandleFunc("GET /api/skill/{id}", s.handleSkillDetail)
	// 采集点(自动采矿脚本用;数据来自抓包累积)
	s.mux.HandleFunc("GET /api/script/gathers", s.handleScriptGathers)
	// 大世界联机(同世界其他玩家 + 同游捕捉)
	s.mux.HandleFunc("GET /api/online", s.handleOnline)
	// 性格对照表(固定增减, 供前端展示)
	s.mux.HandleFunc("GET /api/natures", s.handleNatures)
	// 大范围扫描路线规划(AOI 覆盖)
	s.mux.HandleFunc("GET /api/scan/plan", s.handleScanPlan)
	s.mux.HandleFunc("GET /api/script/gather_points", s.handleScriptGatherPoints)
	// 野怪刷新点库(自动寻路用;坐标靠 AOI 实测累积,配置表里没有)
	s.mux.HandleFunc("GET /api/script/spawnpoints", s.handleScriptSpawnPoints)
	// 全图巡检(二开):只发现不捕捉 —— 站点覆盖刷新区域,走到即可看 AOI 下发的野怪。
	s.mux.HandleFunc("GET /api/script/patrol/plan", s.handlePatrolPlan)
	s.mux.HandleFunc("GET /api/script/patrol/runs", s.handlePatrolRuns)
	s.mux.HandleFunc("GET /api/script/patrol/run", s.handlePatrolRun)
	s.mux.HandleFunc("GET /api/script/patrol/stats", s.handlePatrolStats)
	s.mux.HandleFunc("POST /api/script/patrol/begin", s.handlePatrolBegin)
	s.mux.HandleFunc("POST /api/script/patrol/station", s.handlePatrolStation)
	s.mux.HandleFunc("POST /api/script/patrol/end", s.handlePatrolEnd)
	s.mux.HandleFunc("POST /api/admin/clean_gathers", s.handleAdminCleanGathers)
	s.mux.HandleFunc("POST /api/admin/clean_throws", s.handleAdminCleanThrows)
	s.mux.HandleFunc("GET /api/script/gather_events", s.handleScriptGatherEvents)
	s.mux.HandleFunc("GET /api/script/throws", s.handleScriptThrows)
	s.mux.HandleFunc("GET /api/script/reports", s.handleScriptReports)
	s.mux.HandleFunc("GET /api/script/entities", s.handleScriptEntities)
	s.mux.HandleFunc("GET /api/gather/stats", s.handleGatherStats)
	// 三维地形(区域多边形,带高度)
	s.mux.HandleFunc("GET /api/terrain", s.handleTerrain)
	s.mux.HandleFunc("GET /api/terrain/height", s.handleTerrainHeight)
	s.mux.HandleFunc("GET /api/terrain/profile", s.handleTerrainProfile)
	s.mux.HandleFunc("GET /api/terrain/blocked", s.handleTerrainBlocked)
	s.mux.HandleFunc("GET /api/magic/hp", s.handleMagicHp)
	s.mux.HandleFunc("GET /api/terrain/water", s.handleTerrainWater)
	s.mux.HandleFunc("GET /api/terrain/waterpath", s.handleTerrainWaterPath)
	s.mux.HandleFunc("GET /api/terrain/probe", s.handleTerrainProbe)

	// 参考数据(2026-12-09): 抓包拿不到的静态数据
	// 注: 这些是交叉校验基准, 不是主数据源 —— 会变的数值以抓包反推为准
	s.mux.HandleFunc("GET /api/ref/term", s.handleRefTerm)
	s.mux.HandleFunc("GET /api/ref/habitat", s.handleRefHabitat)
	s.mux.HandleFunc("GET /api/ref/items", s.handleRefItems)
	s.mux.HandleFunc("GET /api/ref/reviewgold", s.handleRefReviewGold)
	// 世界点位库(8 大类)
	s.mux.HandleFunc("GET /api/world/points", s.handleWorldPoints)
	s.mux.HandleFunc("GET /api/regions/progress", s.handleRegionProgress)
	s.mux.HandleFunc("GET /api/world/groups", s.handleWorldPoints)
	// 三维场景(地形+地标+物块)
	s.mux.HandleFunc("GET /api/scene3d", s.handleScene3D)
	// 地图自定义标记
	s.mux.HandleFunc("GET /api/marks", s.handleMapMarks)
	s.mux.HandleFunc("GET /api/script/mark_groups", s.handleScriptMarkGroups)
	s.mux.HandleFunc("GET /api/script/marks", s.handleScriptMarks)
	s.mux.HandleFunc("GET /api/script/stamina", s.handleScriptStamina)
	s.mux.HandleFunc("GET /api/script/passable", s.handleScriptPassable)
	s.mux.HandleFunc("GET /api/script/progress", s.handleProgress)
	s.mux.HandleFunc("GET /api/script/teleports", s.handleScriptTeleports)
	s.mux.HandleFunc("GET /api/script/mana_unlocked", s.handleScriptManaUnlocked)
	s.mux.HandleFunc("GET /api/script/mapblocks", s.handleScriptMapBlocks)
	s.mux.HandleFunc("GET /api/debug/opcodes", s.handleDebugOpcodes)
	s.mux.HandleFunc("GET /api/debug/opages", s.handleDebugOpAges)
	s.mux.HandleFunc("GET /api/debug/battleops", s.handleDebugBattleOps)
	s.mux.HandleFunc("GET /api/debug/explore-raw", s.handleDebugExploreRaw)
	s.mux.HandleFunc("GET /api/debug/packet", s.handleDebugPacket)
	s.mux.HandleFunc("GET /api/script/progress/check", s.handleProgressCheck)
	s.mux.HandleFunc("GET /api/pois", s.handlePois)
	s.mux.HandleFunc("GET /api/wildpets", s.handleWildPets)
	s.mux.HandleFunc("GET /api/flowers", s.handleFlowers)
	s.mux.HandleFunc("GET /api/paint", s.handlePaint)
	s.mux.HandleFunc("DELETE /api/paint", s.handlePaintReset)
	s.mux.HandleFunc("GET /api/home", s.handleHome)
	s.mux.HandleFunc("GET /api/eggs", s.handleEggs)
	s.mux.HandleFunc("GET /api/stream", s.handleStream)
	// 宠物图片(embed 的 webp,路径如 /img/HeadIcon/3001.webp);长缓存,内容随版本变更。
	imgFS := http.FileServerFS(gamedata.ImageFS())
	s.mux.Handle("GET /img/", http.StripPrefix("/img/", cacheControl(imgFS, "public, max-age=86400")))
	s.mux.HandleFunc("/", s.handleStatic)
}

// cacheControl 给静态资源加 Cache-Control 头。
func cacheControl(h http.Handler, v string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", v)
		h.ServeHTTP(w, r)
	})
}

// acct 返回请求指向的账号:优先 ?account=,缺省回退最近活跃账号(库空则空串)。
func (s *Server) acct(r *http.Request) string {
	if a := r.URL.Query().Get("account"); a != "" {
		return a
	}
	if accs, err := s.store.ListAccounts(); err == nil && len(accs) > 0 {
		return accs[0].Account // ListAccounts 按 updated_at 倒序,取最近
	}
	return ""
}

// acctStrict 与 acct 的区别: **不猜兜底账号**, 拿不到就返回空串, 由调用方报错。
//
// 为什么需要: acct 在缺省时会退到 ListAccounts 里「最近更新」的那个账号,
// 而 /api/script/* 的数据都是 WHERE account=? 的, 兜底账号对不上就静默返回空 ——
// 脚本忘了传 account 会看到 {total:0} 而不是错误, 极难排查。
// 实测 2026-12-06: /api/script/throws 不带 account 返回 0, 带 Pal 的 id 返回 153。
//
// 只给 /api/script/* 这类「数据必须归属于某个账号」的接口用;
// 页面类接口继续用 acct(它会自动挑最近活跃账号, 那是期望行为)。
func (s *Server) acctStrict(r *http.Request) string {
	return r.URL.Query().Get("account")
}

// writeJSONError 以指定 HTTP 状态码返回 JSON 格式的错误体。
//
// 为什么不用 http.Error：它写的是 text/plain，而前端 getJSON 直接 r.json()，
// 纯文本会抛未捕获的 SyntaxError，用户看到的是白屏而不是错误提示。
// 为什么必须带状态码：200 + {"error":...} 让脚本侧无法用状态码分支，
// 只能逐个人肉判 error 字段。两者都不对，所以取这个折中：
// **JSON 体 + 正确的状态码**，前端与脚本都能正确处理。
func writeJSONError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": msg})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	sub, _ := fs.Sub(webFS, "web")
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	if f, err := sub.Open(path); err == nil {
		f.Close()
		http.ServeFileFS(w, r, sub, path)
		return
	}
	// SPA fallback
	http.ServeFileFS(w, r, sub, "index.html")
}

// SetGatherEvents 更新某账号的采集动作记录(由 pipeline 调用)。
func (s *Server) SetGatherEvents(acc string, evs []GatherEventView) {
	if acc == "" || len(evs) == 0 {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastGatherEvents == nil {
		s.lastGatherEvents = map[string][]GatherEventView{}
	}
	s.lastGatherEvents[acc] = evs
}

// 阻挡点(屏障)记录: 账号 -> 坐标 -> 首次撞到的时间。
// 由 pipeline 在检测到「位置不变但速度持续非零」时写入(见 internal/pipeline/block.go)。
// 只在内存里: 换个位置还得重新撞一次才知道, 落库意义不大。
type blockedPointRec struct {
	X    int32 `json:"x"`
	Y    int32 `json:"y"`
	Z    int32 `json:"z"`
	AtMs int64 `json:"atMs"`
}

// SetBlockedPoint 记一个已确认的阻挡位置(同一坐标只记第一次)。
func (s *Server) SetBlockedPoint(account string, x, y, z int32, atMs int64) {
	if account == "" {
		return
	}
	s.posMu.Lock()
	defer s.posMu.Unlock()
	if s.lastBlocked == nil {
		s.lastBlocked = make(map[string]map[[2]int32]blockedPointRec, 4)
	}
	m := s.lastBlocked[account]
	if m == nil {
		m = make(map[[2]int32]blockedPointRec, 16)
		s.lastBlocked[account] = m
	}
	key := [2]int32{x, y}
	if _, ok := m[key]; ok {
		return
	}
	m[key] = blockedPointRec{X: x, Y: y, Z: z, AtMs: atMs}
}

// BlockedPoints 返回该账号已知的阻挡点列表(按发现时间排序)。
func (s *Server) BlockedPoints(account string) []blockedPointRec {
	s.posMu.Lock()
	defer s.posMu.Unlock()
	m := s.lastBlocked[account]
	if len(m) == 0 {
		return nil
	}
	out := make([]blockedPointRec, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AtMs < out[j].AtMs })
	return out
}
