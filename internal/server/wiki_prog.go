package server

// wiki POI 的进度判定（二开）。
//
// 原生 POI（眠枭之星/不咕钟零件）有「刷新点 id」，靠服务器下发的实体反推收集状态。
// wiki 的点位没有刷新点 id，改用**账号进度表**判断该点「做过没有」：
//
//   采集物     backpack 里有同名物品        -> 已采集
//   精灵生态   pets 里有该物种              -> 已捕捉
//   对战NPC    有战斗记录（数量级）          -> 已战斗（近似）
//   奖励资源   眠枭之星看 stars 集合；宝箱类暂无精确判定
//   商店/特殊玩法/首领战  暂无判定，保持正常显示
//
// 返回 2 = 已完成（前端半透明），0 = 未完成/未知。
// 原则：**只标记能确证的**，判不了的一律返回 0（宁可多显示，不能误藏）。

// wikiProgCache 是一次请求内复用的进度集合，避免每个点都查库。
type wikiProgCache struct {
	items map[string]bool // 背包物品名
	pets  map[string]bool // 已捕捉物种
	bags  int             // 战斗次数
	stars map[string]bool // 眠枭之星 id
}

func (s *Server) loadWikiProgCache(acc string) *wikiProgCache {
	c := &wikiProgCache{
		items: map[string]bool{},
		pets:  map[string]bool{},
		stars: map[string]bool{},
	}
	if acc == "" {
		return c
	}
	if d, err := s.store.LoadProgress(acc); err == nil && d != nil {
		for _, n := range d.Items {
			c.items[n] = true
		}
		for _, n := range d.Pets {
			c.pets[n] = true
		}
		c.bags = d.Battles
		for _, id := range d.Stars {
			c.stars[itoa(id)] = true
		}
	}
	return c
}

// 判断一个 wiki 点位是否已完成。
func (s *Server) wikiPOIProgress(acc, kind, name string, c *wikiProgCache) int {
	if acc == "" || c == nil || name == "" {
		return 0
	}
	switch kind {
	case "wt_gather":
		// 背包有同名物品（含前缀差异，如「小型黑晶琉璃」vs「黑晶琉璃」）
		if c.items[name] {
			return 2
		}
		for k := range c.items {
			if contains(k, name) || contains(name, k) {
				return 2
			}
		}
	case "wt_pet":
		// 注意：wiki 的 wt_pet 点位名是「区域 · 精灵栖息地」，**不是精灵名**，
		// 所以无法按「是否捕捉过某物种」判定。
		// 这里只做精确同名匹配（万一以后数据变成精灵名也能生效），
		// 判不了就返回 0（正常显示），不臆断。
		if c.pets[name] {
			return 2
		}
	case "wt_reward":
		// 只有眠枭之星能做精确判定（其余宝箱/魔法石没有点级记录）
		if contains(name, "眠枭之星") && c.stars[name] {
			return 2
		}
	}
	return 0
}

func contains(s, sub string) bool {
	if sub == "" || len(sub) > len(s) {
		return false
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
