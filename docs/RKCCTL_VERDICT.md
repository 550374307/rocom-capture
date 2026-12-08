# rkcctl 归档 — 49 个文件保留/淘汰判定

> 2026-12-09。来源：`bingyang1/rkc-ctl`（分叉仓库，已归档到 `/opt/merge/rkc-ctl-archive/`）。
> 判定基准：223 主线 `/opt/src/rocom-capture/scripts/rkc_auto`（54 文件）。

## 结论速览

| 分类 | 数量 | 行数 |
|---|---|---|
| **A. 保留**（223 无，独特能力） | **29** | 6000 |
| **B. 淘汰**（被更强实现取代 / 迭代中间产物） | 17 | 3829 |
| **C. 并入**（与 223 互补，需合并而非覆盖） | 3 | 692 |

**关键发现：49 个文件里 41 个零依赖** —— 移植成本极低。

---

## A. 保留 29 个（按主题分组）

### A1. 地图与传送（12 个，核心价值）

| 文件 | 行 | 功能 |
|---|---|---|
| `teleport_v4.py` | 371 | **传送最新版**：模板匹配 20 档穷举求 S/uc/vc，**消除「缩到最小」这个丢精灵风险环节** |
| `map_ops.py` | 679 | 地图操作方法类：摇杆/触摸/缩放/平移 |
| `map_calib.py` | 256 | 地图坐标换算标定 |
| `map_transform.py` | 175 | 从截图反解缩放倍率与视口位置 |
| `point_register.py` | 123 | 点集配准：全量 POI uv + 图标像素 → (uc, vc, S) |
| `iconname.py` | 136 | 图标名字匹配，直点真实像素 |
| `iconloc.py` | 95 | 在预测位置附近搜图标，校正点击坐标 |
| `zoomtouch.py` | 108 | 触摸拖动滑块控缩放（实测最可靠） |
| `zoomctl.py` | 91 | 缩放控制 + 点集配准验证 |
| `slider.py` | 132 | 缩放条滑块检测 v3，兼容昼夜 |
| `visdetect.py` | 129 | 自动检测地图可视区 |
| `mapdetect.py` | 93 | 地图判据 v3 |

**这组是 223 的空白。** 223 只有 `teleport_quick.py`（HSV 找橙黄圆环），不如 v4 稳。

### A2. 知识与场景（3 个）

| 文件 | 行 | 功能 |
|---|---|---|
| `knowledge.py` | 520 | **游戏知识库**：逆向解包的输入映射与机制，全部固化成代码 |
| `scene_ops.py` | 484 | 场景感知操作层：按场景自动匹配手柄映射，用语义名操作 |
| `gamestate.py` | 198 | 一次调用拿人物/场景/战斗/体力状态 |

### A3. 采集与投掷（4 个）

| 文件 | 行 | 功能 |
|---|---|---|
| `pet_gather.py` | 208 | 精灵采集：按能力表丢精灵，多精灵并行 |
| `gather_loop.py` | 209 | 采集闭环：丢 → 判定成功 → 回收再丢 |
| `mouse_throw.py` | 135 | 鼠标注入丢球，绕开虚拟手柄转换延迟 |
| `pad_guard.py` | 106 | 扳机保护：默认禁 RT，丢球可显式授权 |

### A4. 地形与几何（3 个）

| 文件 | 行 | 功能 |
|---|---|---|
| `terrain.py` | 222 | 轨迹累积地形：从抓包轨迹还原真实高度 |
| `heightfield.py` | 196 | Python 侧地形高度查询（直接读 UE Landscape） |
| `geo.py` | 161 | 几何与地图边界工具 |

### A5. 坐骑与进阶操作（3 个）

| 文件 | 行 | 功能 |
|---|---|---|
| `advanced_ops.py` | 268 | 二段跳 / 三段跳 / 蓄力跳 / 乘骑快速丢球 |
| `jump.py` | 187 | 坐骑跳跃：二连跳、体力消耗、方向控制 |
| `mount.py` | 167 | 坐骑选择器：按环境自动选合适出战精灵 |

### A6. 其他（4 个）

| 文件 | 行 | 功能 |
|---|---|---|
| `control.py` | 277 | 用户接管：暂停 / 停止 / 急停 |
| `create_magic.py` | 141 | 创造魔法实体识别 + 传送网络构建 |
| `humanize.py` | 89 | 拟人化：让操作不像机器 |
| `client.py` | 44 | HTTP 客户端封装（虚拟手柄 + 场景识别） |

---

## B. 淘汰 17 个

### B1. 传送旧版 6 个（被 v4 完全取代）

`teleport.py`(146) `teleport_flow.py`(874) `teleport_live.py`(270)
`teleport_map.py`(329) `teleport_v2.py`(311) `teleport_v3.py`(453)

**v4 的改进**：跳过「缩到最小」，直接模板匹配。旧版都要先归零缩放，
而「连按 RT 缩到最小」在大世界误执行会**丢精灵**。

### B2. 移动旧版 3 个（被 223 move.py 取代）

`mover.py`(149) `mover2.py`(100) `human_mover.py`(297)

**223 的 `run_route/move.py` 有 485 行**，合并后含：
分块续期（解决阻塞）+ 悬崖前瞻 + 卡住脱困 + 跳跃脱困 + 坐骑召唤 + 安全守卫。

`human_mover` 的「真人轨迹拟人化」思想有价值，但已体现在 223 的参数标定里。

### B3. 导航与跑图 4 个（被 223 更强实现取代）

`navigator.py`(297) `state_nav.py`(284) `runner.py`(177) `runner2.py`(209)

### B4. 其他 4 个

`route.py`(124) — 随机路线，223 `planner.py` 有 A*+阻挡+传送接驳
`state.py`(94) — 状态识别，`player_state()` 已有
`probe.py`(244) — 前瞻探测，`terrainAhead` API 已有
`controller.py`(173) — 主控制器，`cli.py` 已有

---

## C. 并入 3 个（互补，不是覆盖）

### C1. `safety.py`（267 行）— 四级风险模型

**两边的函数完全不重叠：**

```
rkcctl/safety.py:
  Risk                       结构化风险对象
  assess                     总评估
  check_battle               战斗中
  check_blocked              被卡住
  check_cliff_ahead          前方悬崖
  check_falling              下落中
  check_flight_budget        飞行体力预算
  check_route_deviation      偏离路线
  check_stamina              体力
  check_water_ahead          前方水
  check_water_here           已在水里
  check_wild_pets            野怪
  flight_seconds_left        剩余滞空
  worst                      最严重项

223/nav/safety_client.py:
  SafetyGuard                聚合守卫（带去抖）
  danger_level               0~3 分级
  ride_advice                骑乘建议
  should_stop                该不该停
  stamina_ok                 体力检查
  state / terrain_ahead / safety / top_action
```

**方案**：`safety.py` 提供**单项检查**（细粒度、可单测），
`safety_client.py` 提供**聚合决策**（跑图循环直接用）。
把 `check_*` 系列并入 `safety_client.py` 作为底层，`SafetyGuard` 调用它们。

### C2. `fast_throw.py`（156 行）— 快速丢球执行器

`FastThrower` 类，带封禁风险约束的拟人化实现。
223 的 `catch_ball/throw.py` 是`throw_at()` 这种动作级 API。
**抽象层次不同**：前者管「怎么丢得像人」，后者管「丢到哪」。

### C3. `pad_throw.py`（269 行）— 手柄丢球实现

`PadThrower` 类 + 扳机保护集成。
223 已有 FAST_THROW 文档与协议时序，但代码实现可互补。

---

## 数据来源

- rkcctl 归档：`/opt/merge/rkc-ctl-archive/rkcctl/`（49 文件）
- 223 主线：`/opt/src/rocom-capture/scripts/rkc_auto/`（54 文件）
- 判定方法：AST 解析函数签名 + 与 223 现有模块逐一对照
