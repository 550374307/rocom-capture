package pipeline

// 静态采集点状态推断(二开新增)。
//
// 采集点与眠枭之星是同一类东西: 静态刷新, 未采集时服务器在 AOI 内下发 NPC 实体,
// 采走后不再下发。所以判断「这个点被采过没有」不需要 OCR, 也不需要背包, 只看两件事:
//
//   1. 收到过该点实体        => 未采集(GatherUnpicked)
//   2. 走进判定圈却无实体    => 已采集(GatherCollected)
//
// 判定圈友好地比星星小: wiki 采集点密度高(3932 个点/3932 种位置), 用星星的 50m 圈
// 会把邻点全卷进来。这里用 12m —— 实测采集交互距离约 3-5m, 12m 足够覆盖
// 「走到点边但还没触发交互」的情形, 又不会误判临近的另一丛花。
//
// 与星星的第二个差异: 采集点会**重新刷新**(花会再长出来), 所以「已采集」不是永久结论。
// 保留 updated_at, 由接口侧给出 ageMs, 脚本可自行决定多久算过期。

import (
	"math"
	"sync"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/store"
)

const (
	gatherSweepRadius = 1200                    // 判定半径(厘米): 走进来却没收到实体 ⇒ 已采集
	gatherCommitNear  = 400                     // 贴脸结账距离: 采集交互半径约 3-5m
	gatherCommitBack  = 600                     // 回撤迟滞: 距离回升超过最近点这么多 ⇒ 接近段结束
	gatherLayerDz     = 800                     // 洞穴层守卫: 平面距离近不等于同层
	gatherSettle      = 1500 * time.Millisecond // 进场景后等快照到齐再判定
)

// gatherTrack 是每个连接的采集点扫描状态。
type gatherTrack struct {
	mu    sync.Mutex
	seen  map[string]bool    // key -> 收到过实体
	minD  map[string]float64 // key -> 历史最近距离
	setAt time.Time
}

func newGatherTrack() *gatherTrack {
	return &gatherTrack{
		seen: make(map[string]bool),
		minD: make(map[string]float64),
	}
}

// gatherKey 用坐标做点位身份(wiki 点无稳定 id)。
func gatherKey(x, y int32) string {
	b := make([]byte, 0, 24)
	b = appendInt(b, x)
	b = append(b, '_')
	b = appendInt(b, y)
	return string(b)
}

func appendInt(b []byte, v int32) []byte {
	if v == 0 {
		return append(b, '0')
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var tmp [12]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		tmp[i] = '-'
	}
	return append(b, tmp[i:]...)
}

// markGatherSeen 记录某坐标的采集物实体已被下发。
func (t *gatherTrack) markSeen(x, y int32, posX, posY int32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	k := gatherKey(x, y)
	t.seen[k] = true
	d := math.Hypot(float64(posX-x), float64(posY-y))
	if cur, ok := t.minD[k]; !ok || d < cur {
		t.minD[k] = d
	}
}

// sweepGathers 按玩家当前位置推断周围静态采集点的采集状态。
//
// 只在真正走过一段之后调用(移动包触发), 避免每个坐标点都刷一遍库。
func (p *Pipeline) sweepGathers(conn, acc string, res int32, x, y, z int32) {
	if p == nil || acc == "" || p.st == nil {
		return
	}
	ct := p.gatherTrack(conn)
	if ct == nil {
		return
	}
	pts := p.staticGatherPoints(res)
	if len(pts) == 0 {
		return
	}
	ct.mu.Lock()
	defer ct.mu.Unlock()
	now := time.Now()
	var out []store.GatherPointState
	for _, g := range pts {
		d := math.Hypot(float64(x-g.X), float64(y-g.Y))
		if d > gatherSweepRadius {
			continue
		}
		k := gatherKey(g.X, g.Y)
		if ct.seen[k] {
			out = append(out, store.GatherPointState{
				SceneResID: res, X: g.X, Y: g.Y, State: store.GatherUnpicked,
			})
			continue
		}
		// 没收到实体: 要等「贴脸」或「已过最近点回撤」才结账, 否则实体可能还在路上。
		md, entered := ct.minD[k]
		if !entered || d < md {
			ct.minD[k], md, entered = d, d, true
		}
		_ = z // 高度差守卫留待有 z 数据时启用
		if d <= gatherCommitNear || (entered && d >= md+gatherCommitBack) {
			out = append(out, store.GatherPointState{
				SceneResID: res, X: g.X, Y: g.Y, State: store.GatherCollected,
			})
		}
	}
	_ = now
	if len(out) > 0 {
		_ = p.st.SetGatherPointStates(acc, out)
	}
}

// staticGatherPoints 返回某场景的静态采集点(wiki wt_gather)。
// 缓存一份在 gamedata, 避免每次扫描都遍历 3932 条。
func (p *Pipeline) staticGatherPoints(res int32) []gamedata.GatherStatic {
	return p.db.GatherStaticPoints(uint32(res))
}
