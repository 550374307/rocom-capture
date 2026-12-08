package server

// 全图巡检的单元与端到端测试。
//
// 重点不在「能不能跑通」,而在这三件事:
//   1. 聚类是**确定性**的(同输入同输出)—— 前端拿站点序列去跑图,前后两次规划不能给出不同顺序;
//   2. idx 连续、legM 与站点间距一致 —— 前端按下标画折线、按 legM 算里程,对不上就是路线错位;
//   3. 上报 hits 时只把异色/炫彩写进 shiny_found,普通野怪不入库 —— 这是「只发现不捕捉」的落点。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"testing"

	"github.com/whoisnian/rocom-capture/internal/store"
)

// mkAreas 造一片刷新区域:以 (cx,cy) 为中心、边长 span 的方阵上均匀撒 n 个点。
// petbase 按 i 轮转,这样同一个桶里会有多种精灵(聚类的 nPet 才有东西可算)。
func mkAreas(cx, cy, span int32, n, species int) []store.WildArea {
	side := int32(math.Ceil(math.Sqrt(float64(n))))
	out := make([]store.WildArea, 0, n)
	for i := 0; i < n; i++ {
		x := cx + (int32(i%int(side))*span)/side - span/2
		y := cy + (int32(i/int(side))*span)/side - span/2
		out = append(out, store.WildArea{
			AreaID: int64(i + 1), SceneResID: testRes,
			PetbaseID: int32(3000 + i%species), PetName: fmt.Sprintf("怪%d", i%species),
			X: x, Y: y,
		})
	}
	return out
}

// TestPlanPatrolStations 覆盖聚类的三件事:站点数受 limit 约束、idx 连续、legM 与间距一致。
func TestPlanPatrolStations(t *testing.T) {
	areas := mkAreas(400000, 600000, 40000, 200, 5)

	got := planPatrolStations(areas, 15000, 8, 0, 0, false)
	if len(got) != 8 {
		t.Fatalf("站点数 = %d, 想要 8", len(got))
	}
	for i, st := range got {
		if st.Idx != i {
			t.Fatalf("第 %d 个站点的 idx = %d, 应为 %d(前端按下标连折线)", i, st.Idx, i)
		}
		if st.NArea <= 0 {
			t.Fatalf("站点 %d 的 nArea = %d, 至少应覆盖 1 个区域", i, st.NArea)
		}
		// 第一站没有起点信息时 legM 记 0;其余站必须与前站的实际距离对得上(米,保留两位)。
		if i == 0 {
			if st.LegM != 0 {
				t.Fatalf("无起点时首站 legM = %v, 应为 0", st.LegM)
			}
			continue
		}
		prev := got[i-1]
		want := math.Hypot(float64(st.X-prev.X), float64(st.Y-prev.Y)) / 100 // 厘米 -> 米
		if math.Abs(st.LegM-want) > 0.01 {
			t.Fatalf("站点 %d 的 legM = %v, 实测间距 = %v", i, st.LegM, want)
		}
	}
}

// TestPlanPatrolDeterministic 同一批区域连算两次,必须给出完全相同的站点序列。
// 聚类里有 map 遍历,顺序不定,靠产出排序 + 坐标兜底才稳定;这条测试就是盯这件事。
func TestPlanPatrolDeterministic(t *testing.T) {
	areas := mkAreas(400000, 600000, 60000, 300, 7)
	a := planPatrolStations(areas, 15000, 12, 400000, 600000, true)
	b := planPatrolStations(areas, 15000, 12, 400000, 600000, true)
	if len(a) != len(b) {
		t.Fatalf("两次站点数不同: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].X != b[i].X || a[i].Y != b[i].Y {
			t.Fatalf("第 %d 站不稳定: (%d,%d) vs (%d,%d)", i, a[i].X, a[i].Y, b[i].X, b[i].Y)
		}
	}
}

// TestPlanPatrolStartNearest 有起点时,第一站应当是离起点最近的那一站(最近邻走序的定义)。
func TestPlanPatrolStartNearest(t *testing.T) {
	areas := mkAreas(400000, 600000, 40000, 120, 4)
	got := planPatrolStations(areas, 15000, 10, 0, 0, true)
	if len(got) == 0 {
		t.Fatal("没有站点")
	}
	if got[0].LegM == 0 {
		t.Fatal("有起点时首站 legM 应等于起点到该站的距离,不该是 0")
	}
	// 首站到起点的距离,必须是所有站点里最小的(否则起点没起作用)。
	min := math.Inf(1)
	for _, st := range got {
		d := math.Hypot(float64(st.X), float64(st.Y)) / 100
		if d < min {
			min = d
		}
	}
	if math.Abs(got[0].LegM-min) > 0.01 {
		t.Fatalf("首站 legM = %v, 但所有站点里最近的是 %v 米", got[0].LegM, min)
	}
}

func postJSONBody(t *testing.T, s *Server, path string, body any) map[string]any {
	t.Helper()
	raw, _ := json.Marshal(body)
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest("POST", path, bytes.NewReader(raw)))
	if rr.Code != 200 {
		t.Fatalf("%s -> %d: %s", path, rr.Code, rr.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
		t.Fatalf("%s 回包不是 JSON: %v (%s)", path, err, rr.Body)
	}
	return out
}

func getJSONBody(t *testing.T, s *Server, path string, out any) {
	t.Helper()
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest("GET", path, nil))
	if rr.Code != 200 {
		t.Fatalf("%s -> %d: %s", path, rr.Code, rr.Body)
	}
	if err := json.Unmarshal(rr.Body.Bytes(), out); err != nil {
		t.Fatalf("%s 回包不是 JSON: %v (%s)", path, err, rr.Body)
	}
}

// TestPatrolRunLifecycle 走一遍完整批次:begin -> station -> end -> runs/run/stats。
// 顺带验「只有异色/炫彩入库」:三个 hits 里两个该记、一个普通怪不该记。
func TestPatrolRunLifecycle(t *testing.T) {
	s := newTestServer(t)

	begin := postJSONBody(t, s, "/api/script/patrol/begin", map[string]any{
		"radiusM": 150, "sceneResId": testRes,
		"stations": []map[string]any{
			{"x": testX, "y": testY, "nArea": 3, "nPet": 2, "legM": 0},
			{"x": testX + 20000, "y": testY, "nArea": 1, "nPet": 1, "legM": 200},
		},
	})
	runID := int64(begin["runId"].(float64))
	if runID <= 0 {
		t.Fatalf("runId = %v", begin["runId"])
	}

	hits := map[string]any{"pets": []map[string]any{
		{"species": "甲", "lv": 12, "x": testX, "y": testY, "shiny": 1},
		{"species": "乙", "lv": 9, "x": testX, "y": testY, "glassType": 2, "glassValue": 7},
		{"species": "普通", "lv": 5, "x": testX, "y": testY}, // 既不是异色也不炫彩:不该入库
	}}
	r := postJSONBody(t, s, "/api/script/patrol/station", map[string]any{
		"runId": runID, "idx": 0, "status": "found", "hitsJson": mustJSON(t, hits),
	})
	if n := int(r["recorded"].(float64)); n != 2 {
		t.Fatalf("recorded = %d, 想要 2(异色 + 炫彩,普通怪不算)", n)
	}

	// 第二站没有发现,报 done。
	postJSONBody(t, s, "/api/script/patrol/station", map[string]any{
		"runId": runID, "idx": 1, "status": "done", "hitsJson": "",
	})
	postJSONBody(t, s, "/api/script/patrol/end", map[string]any{"runId": runID, "status": "done"})

	var runs struct {
		Runs []store.PatrolRun `json:"runs"`
	}
	getJSONBody(t, s, "/api/script/patrol/runs?limit=5", &runs)
	if len(runs.Runs) != 1 {
		t.Fatalf("批次列表 = %d 条, 想要 1", len(runs.Runs))
	}
	got := runs.Runs[0]
	if got.NDone != 2 || got.NFound != 2 || got.Status != "done" {
		t.Fatalf("批次计数 = done:%d found:%d status:%s, 想要 2/2/done", got.NDone, got.NFound, got.Status)
	}

	var detail struct {
		Run struct {
			ID int64 `json:"id"`
		} `json:"run"`
		Stations []struct {
			Idx    int             `json:"idx"`
			Status string          `json:"status"`
			Hits   json.RawMessage `json:"hits"`
			U      float64         `json:"u"`
			V      float64         `json:"v"`
		} `json:"stations"`
		Found []store.ShinyFound `json:"found"`
		Map   struct {
			Side int32 `json:"side"`
		} `json:"map"`
	}
	getJSONBody(t, s, fmt.Sprintf("/api/script/patrol/run?id=%d", runID), &detail)
	if len(detail.Stations) != 2 {
		t.Fatalf("站点详情 = %d 条, 想要 2", len(detail.Stations))
	}
	// 站点必须带底图投影,前端才能画;10003 有底图。
	if detail.Stations[0].U == 0 && detail.Stations[0].V == 0 {
		t.Fatal("站点缺少 u/v 投影")
	}
	if detail.Map.Side == 0 {
		t.Fatal("回包缺少底图参数 map.side")
	}
	// hits 原样透出(前端 tooltip 要按原结构读),不能只是字符串。
	if len(detail.Stations[0].Hits) == 0 {
		t.Fatal("站点没有透出 hits")
	}
	if len(detail.Found) != 2 {
		t.Fatalf("异色记录 = %d 条, 想要 2", len(detail.Found))
	}

	var stats struct {
		TotalRuns  int                        `json:"totalRuns"`
		TotalShiny int                        `json:"totalShiny"`
		TotalGlass int                        `json:"totalGlass"`
		Found      []store.ShinyFound         `json:"found"`
		BySpecies  []store.PatrolSpeciesCount `json:"bySpecies"`
	}
	getJSONBody(t, s, "/api/script/patrol/stats", &stats)
	if stats.TotalRuns != 1 || stats.TotalShiny != 1 || stats.TotalGlass != 1 {
		t.Fatalf("汇总 = runs:%d shiny:%d glass:%d, 想要 1/1/1",
			stats.TotalRuns, stats.TotalShiny, stats.TotalGlass)
	}
	if len(stats.Found) != 2 {
		t.Fatalf("stats 里的发现记录 = %d 条, 想要 2(异色画廊的数据源)", len(stats.Found))
	}
	if len(stats.BySpecies) != 2 {
		t.Fatalf("按种族分组 = %d 组, 想要 2", len(stats.BySpecies))
	}
}

// TestPatrolStationNotFound 报一个不存在的批次/站点下标时要报错,而不是静默成功。
func TestPatrolStationNotFound(t *testing.T) {
	s := newTestServer(t)
	raw, _ := json.Marshal(map[string]any{"runId": 999, "idx": 0, "status": "done"})
	rr := httptest.NewRecorder()
	s.mux.ServeHTTP(rr, httptest.NewRequest("POST", "/api/script/patrol/station", bytes.NewReader(raw)))
	if rr.Code == 200 {
		t.Fatalf("更新不存在的站点竟然成功了: %s", rr.Body)
	}
}

// TestPatrolPlanShape 验 /plan 的回包骨架:空表也要给全字段(前端据此渲染空态),
// 有数据时 stations 的 u/v 必须在 [0,1] 内(越界的点画到地图外,看起来像页面坏了)。
func TestPatrolPlanShape(t *testing.T) {
	s := newTestServer(t)
	var plan struct {
		OK        bool    `json:"ok"`
		NAreas    int     `json:"nAreas"`
		NStations int     `json:"nStations"`
		RadiusM   float64 `json:"radiusM"`
		TotalKm   float64 `json:"totalKm"`
		Stations  []struct {
			Idx   int     `json:"idx"`
			U     float64 `json:"u"`
			V     float64 `json:"v"`
			NArea int     `json:"nArea"`
			LegM  float64 `json:"legM"`
		} `json:"stations"`
		Scenes []store.WildAreaScene `json:"scenes"`
		Map    struct {
			Side int32 `json:"side"`
		} `json:"map"`
	}
	getJSONBody(t, s, "/api/script/patrol/plan?radius=150&limit=5", &plan)
	if !plan.OK {
		t.Fatal("plan.ok = false")
	}
	if plan.RadiusM != 150 {
		t.Fatalf("radiusM = %v", plan.RadiusM)
	}
	// 测试库在临时目录,wild_area 可能是空表(导入源存在时会灌进去)。两种情况都要能返回:
	// 有数据就按站点校验,没有数据就只验骨架(空表也必须带底图参数,前端要据此渲染空态)。
	if plan.NStations == 0 {
		if plan.Map.Side != 408000 {
			t.Fatalf("空表时仍应带上底图参数, map.side = %d", plan.Map.Side)
		}
		return
	}
	if len(plan.Stations) != plan.NStations {
		t.Fatalf("nStations = %d, 但 stations 有 %d 条", plan.NStations, len(plan.Stations))
	}
	for i, st := range plan.Stations {
		if st.U < 0 || st.U > 1 || st.V < 0 || st.V > 1 {
			t.Fatalf("站点 %d 投影越界: u=%v v=%v", i, st.U, st.V)
		}
		if st.NArea <= 0 {
			t.Fatalf("站点 %d 的 nArea = %d", i, st.NArea)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败: %v", err)
	}
	return string(raw)
}
