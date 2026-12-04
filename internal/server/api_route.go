package server

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// 跑图路线接口(二开新增)。
//
// 场景:玩家在实时地图上按顺序点几个路径点,存成一条路线;之后可以
//   ① 地图页直接描出这条线,跟着跑;
//   ② 由 /api/script/route 交给自动跑图脚本,逐点导航;
//   ③ 生成分享码给别的玩家导入。
//
// 全部按账号隔离(与战斗记录一致);分享出去的路线别人可读不可改。

// handleRoutes 列出/新建路线。
//
//	GET  /api/routes?account=UID:xxx&scene=10003
//	POST /api/routes  {name, note, sceneResId, layerId, kind, points:[{x,y,z,...}]}
func (s *Server) handleRoutes(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	if acc == "" {
		http.Error(w, "缺少 account", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodPost {
		var in store.MapRoute
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, "JSON 不合法: "+err.Error(), http.StatusBadRequest)
			return
		}
		if in.Name == "" {
			in.Name = "未命名路线"
		}
		in.Account = acc
		if err := s.store.SaveMapRoute(&in); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, in)
		return
	}

	scene := int32(0)
	if v := r.URL.Query().Get("scene"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			scene = int32(n)
		}
	}
	list, err := s.store.ListMapRoutes(acc, scene)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if list == nil {
		list = []store.MapRoute{}
	}
	writeJSON(w, list)
}

// handleRouteByID 取/删单条路线。
//
//	GET    /api/routes/{id}
//	DELETE /api/routes/{id}
func (s *Server) handleRouteByID(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id 不合法", http.StatusBadRequest)
		return
	}

	if r.Method == http.MethodDelete {
		if err := s.store.DeleteMapRoute(acc, id); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"deleted": id})
		return
	}

	rt, err := s.store.MapRouteByID(id)
	if err != nil {
		http.Error(w, "路线不存在", http.StatusNotFound)
		return
	}
	// 自己的路线随便看;别人的只有分享过才能看
	if rt.Account != acc && !rt.Shared {
		http.Error(w, "该路线未分享", http.StatusForbidden)
		return
	}
	writeJSON(w, rt)
}

// handleRouteShare 生成/取消分享码。
//
//	POST /api/routes/{id}/share   {"enable":true}  → 返回 shareCode
//	POST /api/routes/{id}/share   {"enable":false} → 取消
func (s *Server) handleRouteShare(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "id 不合法", http.StatusBadRequest)
		return
	}
	rt, err := s.store.MapRouteByID(id)
	if err != nil || rt.Account != acc {
		http.Error(w, "只能分享自己的路线", http.StatusForbidden)
		return
	}

	var in struct {
		Enable bool `json:"enable"`
	}
	// 不能静默忽略：请求体畸形时 in.Enable 保持 false，
	// 会被当成「取消分享」执行，一次格式错误的 POST 就能抹掉已有分享码。
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "请求体不是合法 JSON", http.StatusBadRequest)
		return
	}

	code := ""
	if in.Enable {
		if rt.ShareCode != "" {
			code = rt.ShareCode // 已有码则幂等返回
		} else {
			code = randCode(8)
		}
	}
	if err := s.store.SetMapRouteShare(acc, id, code); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, map[string]any{"id": id, "shareCode": code, "shared": code != ""})
}

// handleRouteImport 按分享码导入别人的路线到自己的账号。
//
//	POST /api/routes/import  {"code":"a1b2c3d4"}
func (s *Server) handleRouteImport(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)
	if acc == "" {
		http.Error(w, "缺少 account 参数", http.StatusBadRequest)
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Code == "" {
		http.Error(w, "缺少 code", http.StatusBadRequest)
		return
	}
	src, err := s.store.MapRouteByCode(in.Code)
	if err != nil {
		http.Error(w, "分享码无效", http.StatusNotFound)
		return
	}
	cp := *src
	cp.ID = 0         // 新记录
	cp.Account = acc  // 归自己
	cp.ShareCode = "" // 导入的不带分享码
	cp.Shared = false
	cp.Name = src.Name + "(导入)"
	if err := s.store.SaveMapRoute(&cp); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, cp)
}

// handleScriptRoute 是给自动跑图脚本的路线输出:按当前场景取最近的可用路线,
// 并把点转成「相对玩家当前位置的下一跳」,脚本不用自己算距离。
//
//	GET /api/script/route?account=UID:xxx&id=12   指定路线
//	GET /api/script/route?account=UID:xxx         自动选当前场景最近的一条
func (s *Server) handleScriptRoute(w http.ResponseWriter, r *http.Request) {
	acc := s.acct(r)

	if idStr := r.URL.Query().Get("id"); idStr != "" {
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			http.Error(w, "id 不合法", http.StatusBadRequest)
			return
		}
		rt, err := s.store.MapRouteByID(id)
		if err != nil || (rt.Account != acc && !rt.Shared) {
			http.Error(w, "路线不存在", http.StatusNotFound)
			return
		}
		writeJSON(w, s.routeForScript(rt, acc))
		return
	}

	// 自动选:优先当前场景的最近更新路线
	s.posMu.Lock()
	scene := toI32(s.lastPos[acc]["sceneResId"])
	s.posMu.Unlock()

	list, err := s.store.ListMapRoutes(acc, scene)
	if err != nil || len(list) == 0 {
		// 退一步:不限场景,取最近更新的
		list, _ = s.store.ListMapRoutes(acc, 0)
	}
	if len(list) == 0 {
		writeJSON(w, map[string]any{"route": nil})
		return
	}
	writeJSON(w, s.routeForScript(&list[0], acc))
}

// scriptRoute 是脚本侧路线:带下一跳索引与距离。
type scriptRoute struct {
	Route      *store.MapRoute   `json:"route"`
	NextIndex  int               `json:"nextIndex"` // 建议前往的点下标
	NextPoint  *store.RoutePoint `json:"nextPoint,omitempty"`
	NextDist   int64             `json:"nextDist"` // 到下一跳的距离(世界单位)
	TotalCount int               `json:"totalCount"`
}

// routeForScript 计算「下一跳」:取离玩家最近、且尚未走过的点。
// 判定「走过」用距离阈值(与玩家距离 < reachRadius 视为已到达)。
func (s *Server) routeForScript(rt *store.MapRoute, acc string) scriptRoute {
	const reachRadius int64 = 150 // 世界单位;约等于一次交互距离

	out := scriptRoute{Route: rt, TotalCount: len(rt.Points), NextIndex: -1}

	s.posMu.Lock()
	pos := s.lastPos[acc]
	s.posMu.Unlock()

	px, py := toI32(pos["x"]), toI32(pos["y"])
	best := int64(-1)
	for i, p := range rt.Points {
		dx, dy := int64(p.X-px), int64(p.Y-py)
		d := isqrt(dx*dx + dy*dy)
		if d <= reachRadius {
			continue // 已到达,跳过
		}
		if best < 0 || d < best {
			best = d
			out.NextIndex = i
			out.NextDist = d
			pp := p
			out.NextPoint = &pp
		}
	}
	// 全部点都到了:指向最后一个点,让脚本知道路线完成
	if out.NextIndex < 0 && len(rt.Points) > 0 {
		out.NextIndex = len(rt.Points) - 1
		pp := rt.Points[out.NextIndex]
		out.NextPoint = &pp
		out.NextDist = 0
	}
	return out
}

// randCode 生成 n 字节随机十六进制分享码。
func randCode(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}
