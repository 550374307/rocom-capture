# 代码审计报告（2026-12-04）

> 四位审计员并行审计 115K 行 Go + 53 个前端文件，
> 重点：**功能完善程度**、**逻辑错误**、**数据一致性**。
>
> 本文件记录**发现**与**修复状态**，便于后续复查。

---

## 一、审计分工

| 审计员 | 范围 | 规模 |
|---|---|---|
| audit-scene | `internal/scene` + `internal/pet` + `internal/pipeline` | 约 9430 行 |
| audit-store | `internal/store` + `internal/gamedata` | 40 文件 |
| audit-server | `internal/server` + `internal/livecap` | 约 60 文件 |
| audit-frontend | `web/src` | 53 文件 |

---

## 二、已修复（按严重程度）

### [严重] mapmark.go 运算符优先级导致 nil 解引用 panic

```go
// 错误
if mk, ok := parseMarkEntry(body); ok && mk.Pos.X != 0 || mk.Pos.Y != 0 {
// 修复
if mk, ok := parseMarkEntry(body); ok && (mk.Pos.X != 0 || mk.Pos.Y != 0) {
```

`&&` 优先级高于 `||`，原表达式是 `(ok && mk.Pos.X != 0) || (mk.Pos.Y != 0)`。
`parseMarkEntry` 返回 `(nil, false)` 时右侧仍求值 `mk.Pos.Y` → panic。

**致命性**：pipeline 无 `recover()`，`main.go` 是 `go pl.Run(eng)`，
panic 会带走整个进程（抓包 + Web 服务一起挂）。

**触发条件**：任意一条 0x0277 回包里「顶层 field 2 存在但解不出 mark」。

### [严重] position.go data race（pushPos / settleLayer 共享同一 map）

`pushPos` 把同一 map 实例既存进 `acct.lastPos` 又交给 `srv.SetLastPosition`。
之后 `settleLayer` 在 pipeline goroutine 里**原地改写**，而 HTTP handler 在 `posMu` 下读同一个 map。
`posMu` 只保护指针替换，保护不了底层 map 的并发读写。

**修复**：新增 `clonePosMap`，交给 server 的改为副本。

### [严重] 采集点在 AOI 增量路径上从未生效

`observeGathers` 只解析 `ParseSceneActors`（0x014a 快照结构），
唯一调用点在 `onSceneSnapshot`。0x0413/0x0414 分支只调 `observeStars/Wilds/Home`。

**后果**：`gather_point` 只在「进场景那一刻恰好在 AOI 内」才写入。

**修复**：`observeGathers` 加 `snapshot` 参数，两条路径分别用 `ParseSceneActors` / `ParseActorEnter`。

### [严重] toI32 不认 string，5 个脚本接口查询参数全部静默失效

```go
// 错误：没有 case string
switch x := v.(type) { case int32: ... case uint32: ... }
return 0   // string 落到这里
```

| 参数 | 后果 |
|---|---|
| `?radius=50` | 恒 0 → 距离判断变 `d2>0` → **恒返回空** |
| `?scene=10004` | 恒 0 → 去掉 WHERE → **返回全库所有场景** |
| `?x=&y=` | 恒变 (0,0) → 以世界原点为圆心 |
| `?limit=20` | 恒 0 → `limit>0` 为假 → **永不截断** |

### [严重] map_route.share_code 空串占住 UNIQUE 索引

唯一索引是 `WHERE share_code IS NOT NULL`，但**空串不是 NULL**。

实测复现：

```
插入第一条 share_code=''  -> 成功
插入第二条 share_code=''  -> UNIQUE constraint failed
插入两条 NULL             -> 成功
```

**后果**：一个账号只能存一条未分享路线，新建第二条必 500；导入路线 100% 失败。

**修复**：`shareCodeArg(code)`，空串返回 `nil`。

### [严重] handleScriptBattle 的 ok 在兜底循环里从未更新

不传 `?account=` 时兜底循环只赋 `acc/st`，`ok` 仍 false，
随后 `if !ok || st == nil` 直接返回 `inBattle:false` —— **兜底分支是死代码**。

**实测**：修复前 `{"inBattle":false}`；修复后 `battleRow:7, battleCfgId:540500005`。

### [严重] SetWorldMapExplore / SetStarZones 事务原子性

DELETE 与 INSERT 不在同一事务 —— 中途失败会让该账号的探索进度**变空表**，
而数据源（0x015c）只有下次进游戏才重发。

同目录 `teleport.go` / `egg.go` / `flower.go` 都是正确写法，唯独这两处漏了。

---

## 三、已修复（中等）

| 问题 | 位置 | 修复 |
|---|---|---|
| SegSpan 的 uint64 下溢 | `scene/parse.go` | `if last < first { return 0 }` |
| explore 的整包候选（历史事故同类风险） | `scene/explore.go` | 删除 `body` 候选 |
| store 读路径误用写连接（14 处） | `progress/maproute/gatherpoint/mapmark` | `s.db.Query` → `s.rdb.Query` |
| BattleByID 丢弃 owner/team | `store/battle.go` | 补赋值 + JSON 解析 team |
| battle_round 无唯一约束 | `store/store.go` | 加 `idx_bround_uniq` + UPSERT |
| battle_row=0 孤儿行永不回填 | `store/battle_round.go` | 新增 `AdoptOrphanRounds` + 接入战斗结束 |
| 背包进度不看数量 | `store/progress.go` | `WHERE ... AND num>0` |
| 背包只增不删 | `store/bag.go` | 新增 `PruneMissingBagItems` |
| gamedata 静默 Unmarshal（10 处） | `gamedata/*.go` | 加日志告警 |
| sync.Once 缓存失败（注释与实现相反） | `server/api_world.go` `api_terrain.go` | 去掉 Once，改 `if x==nil` + `libMu` 锁 |
| 路线接口静默解码 | `server/api_route.go` | 解码失败返回 400 |
| 导入路线未校验 account | `server/api_route.go` | 空串返回 400 |
| struct tag 语法错误 | `server/server.go` | 反引号注释改普通注释 |

---

## 四、未修复（记录待办）

### 高优先级

1. **系别多选被拼成 AND**（`store/query.go:90-93`）
   多个系别用 `AND` 串，与蛋组/盒子的「或」语义相反。
   选「火」+「草」时要求同时是火系和草系 → 结果恒空。
   **前端多选 chips 直接受影响。**

2. **错误响应契约三套并存**（`server/`）
   - 200 + `{"error":...}`（api_battle / api_round / api_terrain / api_world）
   - 4xx/5xx + text/plain（其余 60+ 处）
   前端 `res.json()` 解析纯文本会抛异常。脚本侧无法用状态码分支。

3. **decodeRound 无缓存**（`server/round_decode.go`）
   每条 raw 做 858 次 `proto.Unmarshal`，30 回合 = 2.5 万次，同步在 handler 里。

### 中优先级

4. `paint` 持锁做 43KB base64（`server/paint.go:260`），阻塞抓包消费
5. 实时模式 Ctrl-C 不落盘涂地（`main.go` 无 `os/signal`）
6. `descriptorDB()` 失败后永久 nil，回合解码静默返回 nil
7. `hub.go` 持 `h.mu` 做 `json.Marshal`（wildpets 可达数十 KB）
8. 死代码：`api_gather.go:43` `if list == nil { list = nil }`、
   `api_exraw.go:44` 占位、`ensureGatherKind` 有两份（一份零调用）
9. `PetPage` 为算页码把全部 gid 拉进内存线性扫
10. `ListBattles` 注释说「不带 raw」但实际 `&raw` 全读

### 已知但暂不修

- 迁移无版本化（靠幂等 ALTER + 吞错误）
- `Store` 无 `Close()`，WAL 不 checkpoint
- 硬编码 `30` 格 / `10003` 场景 id / `/opt/rocom/pbdesc`

---

## 五、验证记录

| 项 | 结果 |
|---|---|
| `go build` | 通过 |
| `go vet ./internal/...` | **零告警** |
| `go test ./internal/...` | 5 个包全部 ok |
| 回放 12-02 段（17 份 pcap） | 战斗 7 场 / 78 回合 / 采集点 32 / 背包 2692 / 宠物 1914 |
| 回放 12-03 段（19 份 pcap） | 传送点 360 / POI 7948 / 探索 43 区域 |

---

## 六、审计方法（可复用）

1. **分工**：按 `internal/` 子目录切分，每人一个域
2. **要求**：必须实际读代码，每个发现给 `文件:行号` + 代码片段
3. **交叉验证**：多个审计员报同一问题时，自己能独立复现才算确认
4. **复现优先**：SQL 约束类问题用内存 SQLite 实测，不靠推理
5. **修复后必测**：`go build` + `go vet` + `go test` + 回放

---

## 七、前端审计（audit-frontend，53 文件全量阅读）

### [严重] 路线落点世界坐标反解公式错误（偏 600 多米）

```js
const side = pos.u ? (pos.x / pos.u) : 0   // 声称是近似反解
```

后端定义 `u = (x - ox) / side`，所以 `x/u = x*side/(x-ox)`，**只有 ox=0 时才等于 side**。

10003 实测 `ox=306000, side=408000`：玩家在 (510000,612000) 时 u=0.5，
算得 side=1020000（2.5 倍），点地图 0.6 处的真实坐标 550800 会算成 612000，**偏 612 米**。
`/api/script/route` 直接用这串 x/y 导航 —— 等于跑错地方。

**修复**：后端 `buildPos` 下发 `ox/oy/side`（新增 `gamedata.MapOX/MapOY/MapSide`），前端直接用，不再反解。

### [严重] Terrain3D 贴图到货后从不重绘

`Image.onload` 里只设 `st.needRender = true`，而**全仓 grep 只有这一处赋值，无任何读取方**。
重绘只由 `useEffect(() => { draw() }, [draw])` 驱动，贴图异步到货时没有 state 变化 → 不重绘 →
画布永久空白，直到用户拖鼠标（yaw 变）才出现地形。

**修复**：加 `texVer` state，onload 时 bump，并加进 draw 依赖。

### [中等] 其余 5 项

| 问题 | 位置 | 修复 |
|---|---|---|
| Terrain3D 从未收到 playerPos（死代码分支） | `MapPage.jsx` | 传 `playerPos={pos}` |
| POI 详情卡读不存在的 x/y/g，显示 NaN | `MapPage.jsx` + `api_map.go` | 后端补 X/Y/Z，前端改读 k |
| `id >= 400 || id >= 300` 死条件 | `Battles.jsx` | 改为 `id >= 300` |
| usePanZoom 原生 wheel 兜底从未挂载（依赖漏 active） | `usePanZoom.js` | 依赖加 `active` |
| 无 ErrorBoundary + 36 处静默 catch | `web/src` 全仓 | **未修**（见待办） |

### 前端未修复待办

1. **无 ErrorBoundary**，任一页面渲染期抛错即整站白屏；36 处 `.catch(() => {})` 让接口失败表现为空列表
2. `PetList.jsx` SSE 防抖定时器与筛选请求无竞态保护，卸载不清理
3. `Battles.jsx` 每条消息新建 300ms 定时器，从不清理
4. `EggList.jsx` 全页每秒重渲染只为驱动进度条
5. `WorldLibPanel` 组件被 import 却从未渲染，但仍白打两个请求
6. `WorldLibPanel.jsx:121` 的 `>\u25be<` 在 JSX 文本节点里是字面量反斜杠
