package server

import (
	"github.com/whoisnian/rocom-capture/internal/store"
	"math"
	"net/http"
	"strconv"
	"time"
)

// 本文件是给**外部脚本/自动化程序**用的接口(二开新增)。
//
// 与给前端页面用的接口分开,原因:
//   - 前端要完整结构(底图标定、轨迹、涂地层…),脚本只要「现在在哪、附近有什么」;
//   - 脚本轮询频率高(自动跑图/采矿要 100-200ms 一次),响应必须小而稳定;
//   - 字段一旦给出去就是契约,不能跟着前端改版被动变。
//
// 设计原则:只读、无副作用、字段只增不改。全部走 GET,便于 curl / requests / 按键精灵 调用。

// scriptPosition 是 /api/script/position 的响应:玩家当前位置(世界坐标 + 地图投影)。
type scriptPosition struct {
	Online      bool    `json:"online"` // 最近 posStale 内有过位置包
	Account     string  `json:"account,omitempty"`
	SceneRes    int32   `json:"sceneResId,omitempty"` // 场景资源 id(底图按它索引)
	SceneName   string  `json:"sceneName,omitempty"`
	LayerID     int32   `json:"layerId"` // 分层地图 id(0=地表,>0=洞穴/室内)
	X           int32   `json:"x"`
	Y           int32   `json:"y"`
	Z           int32   `json:"z"`
	U           float64 `json:"u,omitempty"` // 底图归一化坐标(0-1),脚本可直接当像素比例用
	V           float64 `json:"v,omitempty"`
	Heading     float64 `json:"heading"`     // 朝向(度)
	CamYaw      float64 `json:"camYaw"`      // camera heading, decides throw direction
	CamPitch    float64 `json:"camPitch"`    // camera pitch
	// 当前选中的投掷物(球种), 来自 0x0204 切球包
	SelectedBall      int32 `json:"selectedBall"`
	SelectedBallCount int32 `json:"selectedBallCount"`
	SelectedBallMs    int64 `json:"selectedBallMs"`
	// 0x0204 的类型码: 1=球, 2=其它(精灵/魔法等)
	SelectedBallKind  int32 `json:"selectedBallKind"`
	Stop        bool    `json:"stop"`        // 是否静止
	AgeMs       int64   `json:"ageMs"`       // 距最后一次位置包多少毫秒
	HeartbeatMs int64   `json:"heartbeatMs"` // 距最后一次心跳包多少毫秒（静止时用它判在线）
	// 以下为脚本判定角色状态所需（2026-12-04 补）
	MoveMode   int32   `json:"moveMode"`
	SpeedX     float64 `json:"speedX"`
	SpeedY     float64 `json:"speedY"`
	SpeedZ     float64 `json:"speedZ"`
	CustomMode int32   `json:"customMode"`
	Speed      float64 `json:"speed"`
	Riding     bool    `json:"riding"`
	// HasPos 表示这次是否真的拿到了位置包。
	// AgeMs 为 0 既可能是「刚刚收到包」也可能是「从未收到过包」,
	// 只看数值分不开, 故用独立标记, 免得把无数据误判成「位置新鲜」。
	HasPos bool `json:"hasPosition"`
	// SceneSource 说明场景名从哪来: position=本次抓到的位置包;
	// session=上次会话落盘(本次还没收到位置包, 场景可能已变); 空=无场景。
	SceneSource string `json:"sceneSource,omitempty"`
}

// posStale 是脚本侧判定「在线」的阈值:超过则认为玩家已停止上报(离线/停服)。
const posStale = 15 * time.Second

// 实测心跳并非 2.5s 一次：客户端在空闲时可能十几秒甚至更久才发一次，
// 长时间挂机甚至只有重连时才发。取 30s 作为「仍在连接中」的阈值；
// 真正判定离线还要结合 ageMs（位置包）与连接是否活跃。
const hbStale = 30 * time.Second

// handleScriptPosition 返回某账号当前坐标。
//
//	GET /api/script/position?account=UID:xxx
//
// 不传 account 时取最近一次有位置上报的账号,单账号玩家可省略。
func (s *Server) handleScriptPosition(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	s.posMu.Lock()
	pos := s.lastPos[acc]
	if pos == nil && acc == "" {
		// 兜底:取任意一个有位置的账号(单开玩家最常用)
		for a, p := range s.lastPos {
			acc, pos = a, p
			break
		}
	}
	s.posMu.Unlock()

	if pos == nil {
		// 位置表为空（服务刚重启 / 玩家从未移动过）时，不能直接判离线：
		// 心跳是独立信号，静止玩家只有心跳没有位置包。
		hbAge := store.HeartbeatAge(acc)
		writeJSON(w, scriptPosition{
			Account:     acc,
			HeartbeatMs: hbAge.Milliseconds(),
			Online:      hbAge > 0 && hbAge <= hbStale,
		})
		return
	}

	out := scriptPosition{
		Account:    acc,
		SceneRes:   toI32(pos["sceneResId"]),
		SceneName:  toStr(pos["sceneName"]),
		X:          toI32(pos["x"]),
		Y:          toI32(pos["y"]),
		Z:          toI32(pos["z"]),
		U:          toF64(pos["u"]),
		V:          toF64(pos["v"]),
		Heading:    toF64(pos["heading"]),
		CamYaw:     toF64(pos["camYaw"]),
		CamPitch:   toF64(pos["camPitch"]),
		Stop:       toBool(pos["stop"]),
		MoveMode:   toI32(pos["moveMode"]),
		SpeedX:     toF64(pos["speedX"]),
		SpeedY:     toF64(pos["speedY"]),
		SpeedZ:     toF64(pos["speedZ"]),
		CustomMode: toI32(pos["customMode"]),
		Riding:     toBool(pos["riding"]),
		HasPos:     true, // 能走到这里说明 lastPos 有快照
	}
	// 当前选中的投掷物(球种), 数据来自 0x0204 切球包
	if sb, sc, sm, kind, err := s.store.For(acc).SelectedBall(acc); err == nil && sb > 0 {
		out.SelectedBall = sb
		out.SelectedBallCount = sc
		out.SelectedBallMs = sm
		out.SelectedBallKind = kind
	}
	// 合速度必须算: 早前只有 player_state 算, 这个接口的 speed 恒为 0
	out.Speed = math.Hypot(out.SpeedX, out.SpeedY)
	if lp, ok := pos["layer"].(map[string]any); ok {
		out.LayerID = toI32(lp["id"])
	}
	// 心跳与在线判定**不能**包在 tsMs 里: 位置快照缺 tsMs(迁移数据/手工写入)时
	// 会把「心跳正常在线」误判成离线, 且 ageMs/heartbeatMs 全给 0(前端显示 —)。
	if ts, ok := pos["tsMs"].(int64); ok {
		out.AgeMs = time.Since(time.UnixMilli(ts)).Milliseconds()
	}
	out.HeartbeatMs = store.HeartbeatAge(acc).Milliseconds()
	// Online = 位置新鲜 或 心跳新鲜(静止时客户端不发位置包, 心跳照常)。
	out.Online = (out.HasPos && out.AgeMs <= posStale.Milliseconds()) ||
		(out.HeartbeatMs > 0 && out.HeartbeatMs <= hbStale.Milliseconds())
	writeJSON(w, out)
}

// scriptWildPet 是脚本侧的野生宠物标记(精简:名字/等级/坐标/是否可战棋)。
type scriptWildPet struct {
	ID    int64  `json:"id"`
	Name  string `json:"name,omitempty"`
	Level int32  `json:"level,omitempty"`
	X     int32  `json:"x"`
	Y     int32  `json:"y"`
	Z     int32  `json:"z"`
	Chess bool   `json:"chess,omitempty"` // 战棋(龙骑士)目标
	Shiny bool   `json:"shiny,omitempty"`
	Dist  int64  `json:"dist,omitempty"` // 与玩家的距离(世界单位),按距离升序
}

// handleScriptWildPets 返回附近野生宠物,按与玩家距离升序。
//
//	GET /api/script/wildpets?account=UID:xxx&limit=20
//
// 自动战斗脚本用它挑最近的目标。
func (s *Server) handleScriptWildPets(w http.ResponseWriter, r *http.Request) {
	acc := s.acctStrict(r)
	if acc == "" {
		writeJSONError(w, http.StatusBadRequest, "缺少 account 参数, 例如 ?account=UID:436266821")
		return
	}
	s.posMu.Lock()
	raw := s.lastWild[acc]
	pos := s.lastPos[acc]
	if raw == nil && acc == "" {
		for a, v := range s.lastWild {
			acc, raw = a, v
			break
		}
		pos = s.lastPos[acc]
	}
	s.posMu.Unlock()

	m, ok := raw.(map[string]any)
	if !ok {
		writeJSON(w, []scriptWildPet{})
		return
	}
	list, _ := m["pets"].([]any)
	px, py := toI32(pos["x"]), toI32(pos["y"])
	out := make([]scriptWildPet, 0, len(list))
	for _, it := range list {
		pm, ok := it.(map[string]any)
		if !ok {
			continue
		}
		p := scriptWildPet{
			ID:    toI64(pm["id"]),
			Name:  toStr(pm["name"]),
			Level: toI32(pm["level"]),
			X:     toI32(pm["x"]),
			Y:     toI32(pm["y"]),
			Z:     toI32(pm["z"]),
			Chess: toBool(pm["chess"]),
			Shiny: toBool(pm["shiny"]),
		}
		dx, dy := int64(p.X-px), int64(p.Y-py)
		p.Dist = isqrt(dx*dx + dy*dy)
		out = append(out, p)
	}
	// 按距离升序(插入排序;数量通常 <50)
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].Dist < out[j-1].Dist; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	if limit := toI32(mustQuery(r, "limit")); limit > 0 && int(limit) < len(out) {
		out = out[:limit]
	}
	writeJSON(w, out)
}

// scriptSnapshot 是一份「脚本一轮决策所需全部状态」的快照,减少轮询次数。
type scriptSnapshot struct {
	Ts       int64           `json:"ts"`
	Account  string          `json:"account"`
	Position *scriptPosition `json:"position"`
	WildPets []scriptWildPet `json:"wildPets"`
}

// handleScriptSnapshot 一次性返回位置 + 附近野生宠物。
//
//	GET /api/script/snapshot?account=UID:xxx
//
// 自动跑图/战斗脚本每个决策周期调一次即可,比分别轮询两个接口省一半请求。
func (s *Server) handleScriptSnapshot(w http.ResponseWriter, r *http.Request) {
	snap := scriptSnapshot{Ts: time.Now().UnixMilli(), Account: s.acctStrict(r)}

	// 复用上面两个 handler 的取数逻辑(直接读缓存,不再走 HTTP)
	s.posMu.Lock()
	acc := snap.Account
	pos := s.lastPos[acc]
	rawWild := s.lastWild[acc]
	if pos == nil && acc == "" {
		for a, p := range s.lastPos {
			acc, pos = a, p
			break
		}
	}
	if rawWild == nil && acc != "" {
		rawWild = s.lastWild[acc]
	}
	s.posMu.Unlock()
	snap.Account = acc

	if pos != nil {
		sp := scriptPosition{
			Account:   acc,
			SceneRes:  toI32(pos["sceneResId"]),
			SceneName: toStr(pos["sceneName"]),
			X:         toI32(pos["x"]),
			Y:         toI32(pos["y"]),
			Z:         toI32(pos["z"]),
			U:         toF64(pos["u"]),
			V:         toF64(pos["v"]),
			Heading:   toF64(pos["heading"]),
			Stop:      toBool(pos["stop"]),
			MoveMode:  toI32(pos["moveMode"]),
			SpeedX:    toF64(pos["speedX"]),
			SpeedY:    toF64(pos["speedY"]),
			Riding:    toBool(pos["riding"]),
		}
		if lp, ok := pos["layer"].(map[string]any); ok {
			sp.LayerID = toI32(lp["id"])
		}
		if ts, ok := pos["tsMs"].(int64); ok {
			sp.AgeMs = time.Since(time.UnixMilli(ts)).Milliseconds()
			sp.Online = sp.AgeMs <= posStale.Milliseconds()
		}
		snap.Position = &sp
	}

	snap.WildPets = []scriptWildPet{}
	if m, ok := rawWild.(map[string]any); ok {
		if list, ok := m["pets"].([]any); ok {
			px, py := toI32(pos["x"]), toI32(pos["y"])
			for _, it := range list {
				pm, ok := it.(map[string]any)
				if !ok {
					continue
				}
				p := scriptWildPet{
					ID:    toI64(pm["id"]),
					Name:  toStr(pm["name"]),
					Level: toI32(pm["level"]),
					X:     toI32(pm["x"]),
					Y:     toI32(pm["y"]),
					Z:     toI32(pm["z"]),
					Chess: toBool(pm["chess"]),
					Shiny: toBool(pm["shiny"]),
				}
				dx, dy := int64(p.X-px), int64(p.Y-py)
				p.Dist = isqrt(dx*dx + dy*dy)
				snap.WildPets = append(snap.WildPets, p)
			}
		}
	}
	writeJSON(w, snap)
}

// ---- 小工具:any 安全取值 ----

func toI32(v any) int32 {
	switch x := v.(type) {
	case int32:
		return x
	case int:
		return int32(x)
	case int64:
		return int32(x)
	case float64:
		return int32(x)
	case uint32:
		return int32(x)
	case string:
		// 必须支持 string：URL 查询参数都是 r.URL.Query().Get(...) 取出的字符串。
		// 早前缺这个分支，导致 ?radius=50 / ?scene=10004 / ?limit=20 全部静默变 0：
		// entities 的半径过滤退化成 d2>0（恒空）、scene=0 变成全场景、limit=0 变成永不截断。
		n, err := strconv.ParseInt(x, 10, 32)
		if err != nil {
			return 0
		}
		return int32(n)
	}
	return 0
}

func toI64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case int32:
		return int64(x)
	case float64:
		return int64(x)
	case uint64:
		return int64(x)
	}
	return 0
}

func toF64(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int32:
		return float64(x)
	case int64:
		return float64(x)
	}
	return 0
}

func toStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func toBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

// isqrt 整数平方根(只用于距离排序,不需要浮点精度)。
func isqrt(n int64) int64 {
	if n <= 0 {
		return 0
	}
	x := n
	y := (x + 1) / 2
	for y < x {
		x = y
		y = (x + n/x) / 2
	}
	return x
}

func mustQuery(r *http.Request, k string) string { return r.URL.Query().Get(k) }
