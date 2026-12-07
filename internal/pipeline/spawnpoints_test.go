package pipeline

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
)

// newSpawnTestPipeline 建一个只够本文件用的 Pipeline:真库 + 真名称库,不碰抓包引擎。
func newSpawnTestPipeline(t *testing.T) *Pipeline {
	t.Helper()
	gd, err := gamedata.Load()
	if err != nil {
		t.Fatalf("加载名称库: %v", err)
	}
	st, err := store.New(filepath.Join(t.TempDir(), "spawn.db"), gd)
	if err != nil {
		t.Fatalf("打开数据库: %v", err)
	}
	p := &Pipeline{st: st, db: gd, conns: map[string]*connState{}}
	p.spawns = p.newSpawnCollector()
	return p
}

// actor 造一个野生宠实体(身高体重非 0 即 IsWildPet;见 scene.NpcActor)。
func actor(cfg int32, id uint64, x, y, z int32) scene.NpcActor {
	return scene.NpcActor{ActorID: id, CfgID: cfg, Pos: scene.Position{X: x, Y: y, Z: z}, Height: 100, Weight: 5000}
}

// 同一 cfg_id 在 5m 内的反复观测必须并成一行、count 累加;更远的算另一个刷新点。
func TestSpawnMergeWithinFiveMeters(t *testing.T) {
	p := newSpawnTestPipeline(t)
	cs := p.conn("c1")
	cs.res = 10003
	now := time.Unix(1796203242, 0)

	// 三次落在 5m 内的观测:锚点应固定为首次坐标,count 累加到 3。
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 1, 521200, 503100, 5500),
		actor(10265, 2, 521200+400, 503100+300, 5500), // 4m 内
		actor(10265, 3, 521200-200, 503100+200, 5530), // 2.8m,高度差 30cm
	}, now)
	// 另一个 25m 外的点:必须是新的一行。
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 4, 521200+2500, 503100, 5500),
	}, now.Add(time.Second))
	p.FlushSpawn(true)

	ss := p.spawns.scenes[10003]
	if ss == nil {
		t.Fatal("场景锚点表没建起来")
	}
	if len(ss.anchors) != 2 {
		t.Fatalf("锚点数 = %d, 期望 2(5m 内三个应并成一点)", len(ss.anchors))
	}
	first := ss.anchors[0]
	if first.x != 521200 || first.y != 503100 {
		t.Errorf("锚点漂了: (%d,%d), 期望首次观测 (521200,503100)", first.x, first.y)
	}

	pts, err := p.st.QuerySpawnPoints(10003, 0, 1)
	if err != nil {
		t.Fatalf("查库: %v", err)
	}
	if len(pts) != 2 {
		t.Fatalf("库内 %d 行, 期望 2", len(pts))
	}
	var near *store.SpawnPoint
	for i := range pts {
		if pts[i].X == 521200 && pts[i].Y == 503100 {
			near = &pts[i]
		}
	}
	if near == nil {
		t.Fatal("没找到锚点那一行")
	}
	if near.Count != 3 {
		t.Errorf("count = %d, 期望 3", near.Count)
	}
	if near.Name != "哭哭菇" {
		t.Errorf("name = %q, 期望 哭哭菇", near.Name)
	}
}

// 同一坐标重复落库只能有一行(主键即唯一索引 + ON CONFLICT 累加)。
func TestSpawnUpsertIsIdempotentOnSameAnchor(t *testing.T) {
	p := newSpawnTestPipeline(t)
	cs := p.conn("c1")
	cs.res = 10003
	now := time.Unix(1796203242, 0)

	for i := 0; i < 3; i++ { // 三次独立的包,每次同一坐标
		p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
			actor(10265, 1, 521200, 503100, 5500),
		}, now.Add(time.Duration(i)*time.Second))
		p.FlushSpawn(true)
	}
	pts, err := p.st.QuerySpawnPoints(10003, 10265, 1)
	if err != nil {
		t.Fatalf("查库: %v", err)
	}
	if len(pts) != 1 {
		t.Fatalf("库内 %d 行, 期望 1(同锚点只能一行)", len(pts))
	}
	if pts[0].Count != 3 {
		t.Errorf("count = %d, 期望 3", pts[0].Count)
	}
}

// 水位之前(含相等)的包必须整条跳过:重喂同一份 pcap 不该把 count 再加一遍。
func TestSpawnWatermarkSkipsReplay(t *testing.T) {
	p := newSpawnTestPipeline(t)
	cs := p.conn("c1")
	cs.res = 10003
	now := time.Unix(1796203242, 0)

	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 1, 521200, 503100, 5500),
	}, now)
	p.FlushSpawn(true)

	// 同一时刻(等于水位)再喂一遍:应被跳过。
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 1, 521200, 503100, 5500),
	}, now)
	// 更早的包也应跳过。
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 1, 521200, 503100, 5500),
	}, now.Add(-time.Minute))
	p.FlushSpawn(true)

	pts, err := p.st.QuerySpawnPoints(10003, 10265, 1)
	if err != nil {
		t.Fatalf("查库: %v", err)
	}
	if len(pts) != 1 || pts[0].Count != 1 {
		t.Fatalf("重放后 = %d 行 count=%v, 期望 1 行 count=1", len(pts), pts)
	}
	if wm := p.spawns.marks["c1"]; wm == nil || wm.Skipped < 2 {
		t.Errorf("水位没记跳过的条数: %+v", wm)
	}
}

// 家园里摆着的宠物(带身高体重但不在可捕捉清单)不能当刷新点。
func TestSpawnIgnoresNonCatchable(t *testing.T) {
	p := newSpawnTestPipeline(t)
	cs := p.conn("c1")
	cs.res = 30001 // 家园室内
	now := time.Unix(1796203242, 0)

	// 710231 是家园宠物 NPC:IsWildPet 为真,但 NpcPetBase 里没有它。
	home := actor(710231, 9, -282, 1245, 61)
	if !home.IsWildPet() {
		t.Skip("该 NPC 已不在野生宠判据内,用例前提变了")
	}
	if _, ok := p.db.NpcPetBase(710231); ok {
		t.Skip("710231 已进可捕捉清单,用例前提变了")
	}
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{home}, now)
	p.FlushSpawn(true)

	if n, _ := p.st.CountSpawnPoints(); n != 0 {
		t.Errorf("家园宠物被记成了刷新点: %d 行", n)
	}
}

// 没拿到场景 res 时不该落任何坐标(无处归属)。
func TestSpawnNeedsSceneRes(t *testing.T) {
	p := newSpawnTestPipeline(t)
	cs := p.conn("c1")
	cs.res = 0
	p.HarvestSpawn("c1", "UID:1", []scene.NpcActor{
		actor(10265, 1, 521200, 503100, 5500),
	}, time.Unix(1796203242, 0))
	p.FlushSpawn(true)
	if n, _ := p.st.CountSpawnPoints(); n != 0 {
		t.Errorf("无场景时仍落库 %d 行", n)
	}
}

// 归并半径判据:5m 内算同一点(只看水平距离),20m 的高度差否决。
func TestSpawnNear(t *testing.T) {
	a := &spawnAnchor{x: 1000, y: 1000, z: 500}
	cases := []struct {
		name string
		pos  scene.Position
		want bool
	}{
		{"正上方 1.5m", scene.Position{X: 1000, Y: 1000, Z: 650}, true},
		{"水平 4.9m", scene.Position{X: 1490, Y: 1000, Z: 500}, true},
		{"水平恰好 5m", scene.Position{X: 1500, Y: 1000, Z: 500}, true},
		{"水平 5.1m", scene.Position{X: 1510, Y: 1000, Z: 500}, false},
		{"斜向 5.6m", scene.Position{X: 1400, Y: 1400, Z: 500}, false},
		{"高度差 30m", scene.Position{X: 1000, Y: 1000, Z: 3500}, false},
	}
	for _, c := range cases {
		if got := spawnNear(c.pos, a); got != c.want {
			t.Errorf("%s: spawnNear = %v, 期望 %v", c.name, got, c.want)
		}
	}
}

// 量化格向下取整:负坐标必须与正坐标同样归并(Go 的 / 向零取整会算错格)。
func TestFloorDivI32(t *testing.T) {
	cases := []struct{ v, d, want int32 }{
		{0, 500, 0}, {499, 500, 0}, {500, 500, 1}, {-1, 500, -1},
		{-499, 500, -1}, {-500, 500, -1}, {-501, 500, -2},
	}
	for _, c := range cases {
		if got := floorDivI32(c.v, c.d); got != c.want {
			t.Errorf("floorDivI32(%d,%d) = %d, 期望 %d", c.v, c.d, got, c.want)
		}
	}
}
