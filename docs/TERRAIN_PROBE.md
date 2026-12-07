# 地形预判：悬崖 / 水面 / 屏障

> 三类风险的离线数据 + 运行时数据，合并成一个接口。
> 记录数据来源、坐标系、判定阈值、以及**为什么这样定阈值**。

## 一、数据来源

| 数据 | 来源 | 覆盖 | 精度 |
|---|---|---|---|
| 高度场 | `ArtRes/.../L_Bigworld_01_Release/Heightmap/` 380 瓦片 | 全图 5.04×4.79 km | 间距 2m，1 raw LSB = 1.5625 cm |
| 水域掩码 | 同目录瓦片的 `StaticMeshActor(WaterMeshBaker/SplitedWater)` | 全图 | 2m 格 |
| 屏障 | 运行时撞墙探测 | 只覆盖走过的地方 | 精确到坐标 |

三份数据的坐标系完全一致：**世界 x → 网格列 gx，世界 y → 网格行 gy**。

### 为什么 ArtRes 一开始找不到

`scripts/unpack.sh` 的 `defaultExcludes` 里有 `NRC/Content/ArtRes/`（注释写「74G/80G 美术资源」）。
高度图和水体都在这个目录下。加 `--no-exclude` 才出来。

精确解包（不做全量 74G）：

```bash
./scripts/unpack.sh --no-exclude --no-post \
  --filter "NRC/Content/ArtRes/Level/Game/BigWorld/L_Bigworld_01_Release/Heightmap/" \
  --filter "NRC/Content/ArtRes/Asset/PhysicsAsset/" \
  --filter "NRC/Content/ArtRes/Asset/Environment/BigObjects/"
```

380 个瓦片主关卡，3851 项，121 秒解完。

## 二、坐标系

```
原点 (256800, 332400) cm，间距 200 cm
网格 2521 × 2395
高度公式 worldZ_cm = 40000 + (raw - 32768) / 128 * 200
```

瓦片关卡里的 `RootComponent0.RelativeLocation = (256800, 332400, 40000)`，与高度图 origin 完全一致 —— 这是坐标能对上的依据。

**轴向不能反**：世界 x 对应网格列，y 对应行。反过来会差 4406 米（实测）。

## 三、水体判定

### 提取链路

```
HeightMap_x*_y*.umap
  → StaticMeshActor(WaterMeshBaker / SplitedWater)
  → StaticMeshComponent.RelativeLocation   ← 水块世界坐标
  → StaticMesh.ExtendedBounds.BoxExtent     ← 矩形半径
```

关联靠组件的 `Outer` 字段指向所属 Actor。

### 三个坑

**1. Ripple 不是水。** 1158 个水块里 555 个是 `Ripple`（涟漪贴地特效），只是视觉装饰。
判据参照 `PhysicsAsset`：真水体的 `PhysMaterial = PM_Water`、`CollisionProfile = WaterSurface`。

**2. Actor 名 ≠ 网格文件名。** Actor 名带 `PersistentLevel.` 前缀，尾部 `_X<瓦片>_<序号>` 是**实例号**，
而静态网格文件名末尾是**资产号**。同名匹配 0/602 命中。

**3. 坐标要先判绝对还是局部。** 1137/1158 的 `RelLoc` 已是世界坐标，其余 21 个是瓦片局部坐标，需加瓦片原点。

### 连通性验证

52 个连通块，最大 128827 格（成片水域），其余零散小水塘 —— 真实水域形态，不是均匀撒点。

## 四、判定阈值（关键）

### 用瞬时坡度，不用累计落差

这是实测校准出来的结论。玩家站在斜坡上时，30m 内爬升 11m（38% 坡，约 21°）完全正常可走。

若按「相对起点高 8m 就 blocked」判，**站在坡上时四面八方全报走不通**（实测四个方向全 blocked）。

真正的悬崖是相邻两点间骤然下坠：正北 100m 处 5m 内掉 24m（480% 坡）。

### 阈值表

| 常量 | 值 | 含义 |
|---|---|---|
| `probeSlopeBlock` | 1.0（45°） | 超过即 `blocked` |
| `probeSlopeWarn` | 0.577（30°） | 超过即 `caution` |
| `probeWaterRatioWarn` | 0.5 | 周围 50% 是水才算「这片是水」 |
| `probeMinSegCm` | 200 | 算坡度的最小段长（太短噪声大） |

累计落差 `maxDrop` / `maxClimb` 只作参考返回，**不参与 verdict**。

## 五、接口

```
GET /api/terrain/height?x=&y=
  → {z, slope, minz, maxz}

GET /api/terrain/profile?x=&y=&brg=0&dist=3000
  → {samples:[{d,z,drop}], maxDrop, maxDropDist}

GET /api/terrain/water?x=&y=&r=2000
  → {water, ratio}

GET /api/terrain/waterpath?x=&y=&brg=0&dist=3000
  → {hit, at:{x,y}, atDist}

GET /api/terrain/blocked?account=UID:xxx
  → {account, points:[{x,y,z,atMs}]}

GET /api/terrain/probe?x=&y=&tx=&ty=&step=200&account=UID:xxx
  → {verdict, totalDist, maxDrop, maxClimb, worstSlopePct, reasons, samples, hasWaterData}
```

### `verdict` 含义

- `blocked` —— 路段有坡度 >45°，或撞过墙，不能直走
- `caution` —— 有 30~45° 陡坡，或有水（要游泳/绕开）
- `ok` —— 没发现问题

**`ok` ≠ 一定安全**：屏障只对撞过的点确定，其余是未知。未知不等于安全。

## 六、实测样例

从玩家位置 (602861, 557643, z=4661cm) 出发：

```
方向    verdict   worstSlope   maxDrop   maxClimb   风险
  0°    caution        70%       0.00m     7.39m    slope×1
 45°    caution        78%       0.00m    11.39m    slope×5
 90°    caution        62%       0.00m    10.00m    slope×3 water×5
135°    ok             30%       0.73m     0.00m    —
180°    caution        70%       6.14m     0.00m    slope×2
225°    caution        88%       8.61m     0.00m    slope×4
270°    ok             55%       4.61m     0.00m    —
315°    ok             54%       0.00m     3.39m    —
```

正北 100m：`blocked`，`worstSlope=624%`，`maxDrop=30.27m` —— 真实的 24m 断崖。

## 七、屏障（运行时）

屏障无法离线预计算 —— UE 的碰撞是运行时 `LineTrace`，只存在于客户端进程内。

判据（实测 53240 个移动包）：

```
主动停下 → stop_move=1 且 speed=0     ← 不算被挡
被挡住   → stop_move=0 但位置连续多包不变, speed 持续非零
```

只用「位置不变」会误判：站着不动时客户端持续发 `stop=1` 心跳包（实测 387 段）。

阈值：`blockMinSpeed=30cm/s`、`blockStuckMs=500ms`、`blockRadiusCm=5cm`。

## 八、代码位置

| 文件 | 作用 |
|---|---|
| `internal/gamedata/heightfield.go` | 高度场（双线性插值、坡度、剖面、最大落差） |
| `internal/gamedata/waterfield.go` | 水域掩码（每格 1 bit） |
| `internal/pipeline/block.go` | 运行时阻挡检测 |
| `internal/server/api_height.go` | 高度/剖面接口 |
| `internal/server/api_water.go` | 水域接口 |
| `internal/server/api_blocked.go` | 阻挡点接口 |
| `internal/server/api_probe.go` | **统一预判** |

数据文件（部署在 222 的 `/opt/rocom/`）：

| 文件 | 大小 |
|---|---|
| `heightfield.raw` | 12.1 MB |
| `heightfield.json` | 470 B |
| `waterfield.raw` | 740 KB |
| `waterfield.json` | 290 B |
## 九、合并进玩家状态(2026-12-07)

之前 `NearbyThreats` 只列野怪实体，地形风险要另调 `/api/terrain/probe`。
现在合并进 `/api/script/player_state`，一次调用拿全。

```
GET /api/script/player_state?account=UID:xxx&tx=&ty=
  → {..., nearbyThreats: [...], terrainAhead: {
       lookM, bearing, towardTarget, verdict,
       dropM, climbM, worstSlopePct, firstRisk, riskCount
     }}
```

- 不传 `tx`/`ty`：按角色当前 `heading` 向前探 30m
- 传 `tx`/`ty`：按朝目标方向探（那才是真正要走的路），`towardTarget=true`
- `terrainAhead` 为 null 表示地形数据没装或坐标越界 —— 前端应显示「无地形数据」，**不能当 ok**

### 判定逻辑只有一份

`ProbePath` 是唯一实现，HTTP 接口与本地脚本都调它。

`terrainAhead` 走 `ProbePathBearing`（方位+距离）而不是自己换算终点 —— 因为取整误差会让两边的采样点集合不同。实测同样的「向北 100m」：

| 做法 | 最陡段 | 最大落差 |
|---|---|---|
| 自己换算终点再调 ProbePath | 999.50% | 38.61m |
| 统一走 ProbePathBearing | 623.50% | 30.27m |

差 8 米落差、376 个百分点。换算必须收在一处。

### 判据对齐 NAV_SAFETY.md

悬崖沿用 `docs/NAV_SAFETY.md` 的既有定义：**落差 > 5m 且陡降**。同时保留单段坡度判据 —— 两者取或。

为什么不能只用累计落差：玩家站在斜坡上时，30m 内爬升 11m（38% 坡，21°）完全正常，按累计落差判会导致**四面八方全报走不通**（实测）。

### 测试

```bash
ROCOM_TERRAIN_DIR=/root/hm/out go test ./internal/server/ -run TerrainAhead -v -count=1
```

`ROCOM_TERRAIN_DIR` 是数据目录覆盖（测试与非常规部署用，见 `heightfield.go`）。测试不依赖运行中的客户端，直接给坐标和方位验证。

实测结果：

```
北向 30m: verdict=caution climb=7.39m slope=70%
东向 30m: verdict=caution slope=62%
北向 100m: verdict=blocked slope=1000% drop=38.61m
```