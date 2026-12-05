# 采集物识别与采集感知（二开）

> 记录 2026-12-05 的完整定位过程。结论先说：**采集物能识别，采集动作能感知，但过程中发现并修掉了三个真实缺陷。**

## 1. 结论

| 问题 | 答案 | 判据 |
|---|---|---|
| 附近可采集物能分辨吗 | 能 | `GET /api/script/gathers?near=1&kind=gather` |
| 物品被采集能感觉到吗 | 能，两条独立路径 | ① `0x15b7/0x15b8` 采集动作 ② 采集点从 AOI 消失 |
| 背包数量会增加吗 | **矿石不进普通背包**，`/api/bag` 不变 | 实测采集前后 7 组 245 件完全一致 |

## 2. 三条数据链

### 2.1 采集物是什么（配置侧）

```
MEGAMAP_GATHERING_CONF（2667 行，834 种 genre）
  采集类 genre 共 13 种：可可果树/无花果树/魔力果树/黑晶琉璃/黄石榴石/
  蓝晶碧玺/紫莲刚玉/冰晶锥矿/海神花/紫晶菇/结晶花/结晶枝/果实
       ↓ 按 genre 名字匹配
NPC_CONF（19938 行）的采集实体 cfgId
  genre=9/26/27 且 npc_interact_type=2
  例：黄石榴石 50903-50907、海神花 65565/700722/700822/700922
      黑晶琉璃 50333-50337、蓝晶碧玺 50911-50915
       ←→ 但 BAG_ITEM_CONF 里这两个物品的 npcid 是 None（见下）
```

### 2.2 白名单怎么生成（原逻辑的致命缺口）

原逻辑：`BAG_ITEM_CONF.npcid` 反查 → 408 条。

```
BAG_ITEM_CONF:
  id=100101  草系灵石   npcid=50010   ✓ 能反查
  id=100675  黄石榴石   npcid=None    ✗ 反查不到！
  id=100844  海神花     npcid=None    ✗ 反查不到！
```

所以**矿石和花全部漏掉**，库里只剩果树。修法：补上 `MEGAMAP_GATHERING_CONF.genre → NPC_CONF` 这条链，408 + 36 = **444 条**。

### 2.3 采集动作协议（dump 实证）

```
0x15b7 c2s len=24   000000000d5008d3 95b260e9b610f2e6ed1f74736634670d
0x15b8 s2c len=22   0a03088a13 06d9235945d0bf25594af0747366346711
```

- 一次采集 = 1 对，固定长度 24/22 字节
- `0x15b7` field1 fixed32 = 目标 actorId 低 32 位
- `0x15b8` field1 = `0a 03 08 8a 13` → `ret_info.ret_code = 0x138a = 5002`
- 实测 ret_code 恒为 5002（成功采集也是）
- `0x1344`（文档标注的「采集后背包更新」）**一次都没出现**，不要再指望它

## 3. 三个真实缺陷（都修了）

### 缺陷 1：座椅混入采集点库

`/api/script/gathers` 曾返回 16 条「大世界场景座椅-商店街双人长椅」。

根因：`gather_point` 早期入库时**还没有白名单**，把 AOI 下发的全部实体都写了库。

修法：新增 `POST /api/admin/clean_gathers`，在服务内 DELETE（外部只读连接看不到 WAL 里的表）：

```sql
DELETE FROM gather_point WHERE name LIKE '%座椅%' OR name LIKE '%长椅%' OR name LIKE '%长凳%'
DELETE FROM gather_point WHERE name = '' OR name IS NULL
DELETE FROM gather_point WHERE kind = 'teleport'
```

实测删除 43 条（座椅 36 + 传送点 6 + 空名 1），325 → 282。

### 缺陷 2：observeGathers 挂错 opcode（最关键）

```go
// internal/scene/parse.go
OpPlayActsBatchNotify = 0x0413   // 少量
OpPlayActsNotify      = 0x0414   // AOI 主通道

// position.go 原代码：observeGathers 只挂在 0x0413
case m.Opcode == scene.OpPlayActsBatchNotify:   // 0x0413（dump 实测仅 146 次）
    p.observeGathers(m, acc, m.AppBody, false)
case m.Opcode == scene.OpPlayActsNotify:        // 0x0414（dump 实测 6546 次）
    p.onPlayActs(m, acc)
    p.observeHome(m.Session, acc, m.AppBody)     // ← 这里没有 observeGathers！
```

**99% 的采集物实体走 0x0414，但函数挂在 0x0413 上，从来没被调用过。**

诊断证据：

```
[GATHER-DIAG] snapshot=true actors=125 whitelistHit=0   ← 只有快照路径(0x014a)
                                                          0x0414 的 6546 条全被忽略
```

修法：把 `p.observeGathers(m, acc, m.AppBody, false)` 挂到 `OpPlayActsNotify`（0x0414）分支。

修复后：

```
[GATHER-DIAG] snapshot=true actors=129 whitelistHit=6   ← 命中 6 个
/api/gather/stats: 282 → 288
海神花 cfgId=65565 入库 5 条
```

### 缺陷 3：gathers 接口不输出 uv

`agg` 结构体只有 `x/y/z`，没有 `u/v`，前端要自己算 ox/oy/side。

修法：加 `U/V float64`，归并时用 `s.db.Project(sceneResId, x, y)` 补齐。

```
海神花 cfgId=65565  u=0.3301 v=0.6565
                    u=0.3329 v=0.6320
```

## 4. 采集感知的可用信号

### 信号 A：采集动作包（推荐）

`GET /api/script/gather_events?account=UID:xxx`

```json
{
  "account": "UID:436266821",
  "count": 12,
  "events": [
    {"opcode": 5559, "dir": "c2s", "bodyLen": 24, "ageMs": 1939},
    {"opcode": 5560, "dir": "s2c", "bodyLen": 22, "ageMs": 1871}
  ]
}
```

实现：`internal/pipeline/gather_event.go` 记录最近 20 条，`position.go` 在 0x15b7/0x15b8 分支调用 `p.ge.note()` + `p.pushGatherEvents(acc)`。

注意：**只存内存，服务重启即清空**。这是有意的——采集事件是即时信号，不是历史记录。

### 信号 B：采集点从 AOI 消失

服务器采走后**不再下发该实体**（`gather.go` 注释原文：「收到实体 ⇒ 该点还没被采走」）。

所以采集前后各取一次 `/api/script/gathers?near=1`，对比 `(cfgId, x, y)` 集合，消失的那个就是刚采的。

### 信号 C：背包（对矿石无效）

`/api/bag` 返回 7 组 245 件，采集黄石榴石/海神花前后**完全不变**。

矿物可能进独立存储（矿石库/材料库），不在普通背包。要判断矿石数量得另找协议。

## 5. 实测数据

一件事要记住：**服务重启后客户端 TCP 要等 100-140s 才重连**，这期间所有抓包都是空的。今天多次误判「采集没抓到」都是这个原因。

```
收录前 stats: {"10003":184, "30001":56, "30002":42, "total":282}
清理后 stats: {"10003":190, "30001":56, "30002":42, "total":288}

dump 实测（7498 行）：
  0x0414  6546 次   ← AOI 主通道
  0x0413   146 次
  0x15b7     6 次   ← 采集请求（对应用户 6 次采集）
  0x15b8     6 次
  0x1869/0x186a  69 对
  0x02fb/0x02fc  68 对   ← 背包分页
```

## 6. 代码地图

| 文件 | 职责 |
|---|---|
| `internal/gamedata/data/gather_npcs.json` | 444 条采集物白名单（embed） |
| `internal/gamedata/worldmap.go` | `loadGatherNpcs` / `GatherNpcInfo` |
| `internal/pipeline/gather.go` | `observeGathers` 解析 AOI 实体并落库 |
| `internal/pipeline/position.go` | 分发：0x0414 → observeGathers；0x15b7/8 → 采集事件 |
| `internal/pipeline/gather_event.go` | `gatherSeen` 环形缓冲（最近 20 条） |
| `internal/server/api_gather.go` | `/api/script/gathers`（含 u/v/dist） |
| `internal/server/api_script_gather_events.go` | `/api/script/gather_events` |
| `internal/server/api_admin_clean_gathers.go` | `POST /api/admin/clean_gathers` |
| `internal/store/gatherpoint_clean.go` | `DeleteGatherPointsWhere` |

## 7. 复盘：为什么绕了这么久

1. **先怀疑数据，后怀疑代码**。白名单文件、embed、JSON 格式都验证正常，花了大量时间在这上面，而真正的问题是一行 opcode 常量。教训：**加日志比读代码快**。
2. **`strings` 搜中文不可靠**。二进制里中文被分片存储，`strings | grep 黄石榴石` 返回 0，但 `grep -a 黄石榴石 二进制` 返回 11。用后者。
3. **外部连接看不到 WAL 里的表**。`modernc.org/sqlite` 独立打开 `/opt/rocom/rocom.db` 报 `no such table: gather_point`，必须由服务自己执行 DELETE。
4. **`/tmp` 是 tmpfs（3.9G）**。多个 90MB 的 Go 二进制累积到 96% 后，`go build` 链接阶段会失败（`No space left on device`）。部署完立刻 `rm -f /tmp/rc-*`。

## 8. 静态采集点状态（二开，2026-12-05 晚）

YG 提的关键洞察：**矿物和花的点位是固定的**，所以不必等「跑过才知道」，仓库里已经有全量静态点位。

### 8.1 静态数据集已存在

`internal/gamedata/data/wiki_poi.json` 的 `points` 共 7275 条，其中 `wt_gather` **3932 个**（卡洛西亚大陆），
带世界坐标与名称，54 种类型。矿/花类 1031 个：

```
伞伞菌 206   睡铃 176    可可果树 153   石耳 153
中型黑晶琉璃 150   藻羽花 141   幽幽草 139   结晶花 133
向阳花 130   小型黑晶琉璃 114   雪菇 112   恶魔雪茄 102
海神花 89    中型黄石榴石 84    火焰花 84   流星兰 83
小型黄石榴石 64 ...
```

样本：`{"k":"wt_gather","x":442560,"y":643651,"n":"小型黑晶琉璃"}`

### 8.2 状态推断（照搬眠枭之星那套）

`internal/pipeline/gather_track.go`。判据与星星同源：**未采集时服务器在 AOI 内下发 NPC 实体，采走后不再下发。**

| 现象 | 结论 |
|---|---|
| 收到该点实体 | `GatherUnpicked = 1`（未采集） |
| 走进判定圈却无实体 | `GatherCollected = 2`（已采集） |
| 没走到过 | `GatherUnknown = 0` |

参数（比星星小得多，因为采集点密度高）：

```go
gatherSweepRadius = 1200   // 判定半径 12m（星星是 50m）
gatherCommitNear = 400    // 贴脸结账 4m（采集交互约 3-5m）
gatherCommitBack = 600    // 回撤迟滞 6m
gatherLayerDz    = 800    // 洞穴层守卫
```

**12m 而不是 50m 的理由**：3932 个点散布在 4080m×4080m 上，平均间距约 45m，
用星星的 50m 圈会把邻点全卷进来，误判成「已采集」。

**与星星的第二个差异**：采集点会**重新刷新**（花会再长出来），所以「已采集」不是永久结论。
表里保留 `updated_at`，接口可给 `ageMs`，脚本自行决定多久算过期。星星是永久收集物，没这个问题。

### 8.3 新表

```sql
CREATE TABLE IF NOT EXISTS gather_point_state (
  account TEXT NOT NULL,
  scene_res_id INTEGER NOT NULL,
  cfg_id INTEGER,
  x INTEGER NOT NULL,
  y INTEGER NOT NULL,
  state INTEGER,
  updated_at INTEGER,
  PRIMARY KEY(account, scene_res_id, x, y)
);
```

键用坐标而非 id：wiki 点位**没有稳定 id**，只能用自己的世界坐标做身份（厘米整数，天然唯一）。

### 8.4 接口

```
GET /api/script/gather_points?account=UID:xxx&res=10003&near=1&limit=50&state=1
```

| 参数 | 说明 |
|---|---|
| `near=1` | 按距离升序，且**未采集的排最前**（脚本最关心「下一个能采的」） |
| `state=1` | 只看未采集；`state=2` 看已采集；省略看全部 |
| `limit=N` | 截断 |

响应：

```json
{
  "account": "UID:436266821", "res": 10003,
  "total": 3932, "unpicked": 0, "collected": 0, "unknown": 3932,
  "returned": 8,
  "points": [
    {"x":521092,"y":544029,"u":0.5272,"v":0.3334,"name":"向阳花","state":0,"priority":1}
  ]
}
```

### 8.5 两个采集接口的分工

| 接口 | 数据 | 用途 |
|---|---|---|
| `/api/script/gather_points` | 静态全集 3932 + 状态 | 知道**哪里有点、有没有被采**（规划路线用这个） |
| `/api/script/gathers` | 动态累积（含 actorId） | 知道**当前 AOI 里实际有哪些实体**（贴近操作时用） |

### 8.6 地图渲染

前端 `useGathers` 从「只画 SSE 推来的动态点」改成读静态全集：

```js
// 旧: 只画当前会话收到过的实体, 换场景就空
// 新: 读 /api/script/gather_points, 换场景仍有全集, 状态随之更新
const marks = on ? pts : []
```

渲染与眠枭之星同一口径（`web/src/styles/map.css`）：

```css
.map-gather.got { opacity: .35; filter: grayscale(.7); }  /* 已采集:半透明+灰度 */
.map-gather.unk { opacity: .55; }                          /* 未确认:再淡一档 */
```

### 8.7 踩过的坑

**SQL 里不能写 `//` 注释。** 我把 Go 风格的 `// === 静态采集点状态 ===` 直接写进了 `store.go` 的 SQL 字符串，
服务启动立刻报 `SQL logic error: near "/": syntax error`，`Restart=always` 让它循环重启了 27 次。
SQL 只认 `--`。

**改 api.js 要避开函数定义的等号。** 我用「找 anchor 字符串结尾插入」的方式加导出，
结果 anchor 落在 `export const getPois`（函数名中间），把下一行拼成了语法错误。
插入导出语句时，锚点必须选**完整的一行**。

