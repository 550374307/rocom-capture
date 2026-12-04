# 进阶操作：二段跳 / 三段跳 / 蓄力跳 / 乘骑丢球

> 2026-12-04。**全部参数来自游戏配置反推 + 客户端反编译**，非经验猜测。
> 代码：`rkcctl/advanced_ops.py`、`jump_planner.py`。

---

## 一、跳跃类型全表（RIDE_SKILL_UI_CONF）

从 `active_type` 与图标文件名反查出**游戏里所有跳跃形态**：

| type | 图标 | 含义 | 参数样例（RIDE_BASIC_MOVEMENT）|
|---|---|---|---|
| **2** | `btn_lu_tiao` | **陆跳**（火神一段）| `520 / 0 / 1400 / 4800 / 1000 / 125 / 1` |
| **9** | `btn_Leap1` | **Leap**（火神二段）| `0.2 / 65 / 1500 / 45 / 2500 / 1414 / 1414 / 1` |
| **20** | `btn_xulitiaoyue` | **蓄力跳跃**（仙人掌）| `1 / 0.2` + `powerjump_timez_curve` |
| **25** | `btn_ThreeConsecutiveJumps1/2/3` | **三段跳**（陨落星兔）| `400 / 950 / 350 / 1350 / 700 / 1800 / 1300 / 400` |
| 19 | `btn_qitiaoxialuo` | 起跳下落 | `200 / 1.5 / 1500 / 5 / 90 / 3500` |
| 26 | `btn_Suspension` | 悬浮 | `0.8,0.8,0.8` + Idlebreak 曲线 |
| 5 | `btn_lu_panpatiaoyue` | 攀爬跳越 | — |
| 11 / 13 | `WaterJump` / `WaterfallJump` | 水中 / 瀑布跳 | `640/0/1200/6000/1200/0/1` |

**火神的跳跃组合**：`active_skill_list = [140002, 70001]`，
`140002` 对应 `active_type=9 (Leap)`。

---

## 二、Leap 参数语义（反编译 RideAllBuff_Leap.luac 确认）

```lua
secondStageSkillProtectTime = move_param_1   -- 0.2  二段保护时间(秒)
firstSkillStageAngle  = move_param_2 / 180 * pi  -- 65   一段角度
firstSkillStageSpeed  = move_param_3         -- 1500 一段速度
secondSkillStageMaxAngle = move_param_4      -- 45   二段最大角度
secondSkillStageSpeed = move_param_5         -- 2500 二段速度
maxSpeed    = move_param_6                   -- 1414 最大速度
maxUpSpeed  = move_param_7                   -- 1414 最大上升速度
gravityRatio = move_param_8                  -- 1    重力比例

-- 起跳执行：
vectorData = RidePet:GetActorForwardVector()   -- 角色前向
vectorData.Z = 0
vectorData:Normalize()
vectorData.X = cos(firstSkillStageAngle)
vectorData.Y = cos(firstSkillStageAngle)
vectorData.Z = sin(firstSkillStageAngle)
ApplyVelocity(ImpulseAdditive, vectorData * firstSkillStageSpeed)
SetMovementMode(3)  -- MOVE_Falling
SetMovementParam(GravityScale, old * gravityRatio)
SetMovementParam(OverrideMaxSpeed, maxSpeed)
SetMovementParam(OverrideMaxUpSpeed, maxUpSpeed)
```

### 三个关键结论

1. **跳跃方向 = 角色朝向**（`GetActorForwardVector`）
   → 要跳到某个方向，**必须先把角色转向那个方向**。不是摇杆方向，也不是准星方向。

2. **是冲量（ImpulseAdditive）不是设定速度**
   → 起跳前已有的速度会**叠加**。跑动起跳比静止起跳更远。

3. **垂直速度受 `MaxUpSpeed` 截断**（火神 1414 cm/s）
   → 一段 65° 时 vz = 1500×sin65° = 1359 < 1414，未截断；
   二段 45° 时 vz = 2500×sin45° = 1768 > 1414，**被截断到 1414**。
   所以二段角度 **超过 34.5° 后垂直速度不再增长**，只会减少水平分量。

---

## 三、火神飞跃能力表（数值积分，140002 参数）

| 二段角度 | 顶点高度 | 水平射程 | 总滞空 |
|---|---|---|---|
| 5° | 9.6m | 59.4m | 3.01s |
| 10° | 10.3m | 67.3m | 3.28s |
| 20° | 13.1m | 83.4m | 3.89s |
| 30° | 17.3m | 97.0m | 4.54s |
| **35°** | **19.5m** | **100.9m** | 4.82s |
| 45° | 19.5m | 91.3m | 4.82s |
| 60° | 19.5m | 73.5m | 4.82s |
| 90° | 19.5m | 30.6m | 4.82s |

**35° 是拐点**（上面第 3 条结论的直接体现）。

---

## 四、抛物线求解器（jump_planner.py）

### 为什么用数值积分而不是解析解

解析解在「目标比一段顶点低」「目标高度为 0」等边界容易出符号错误，
而真机里这些都是常见情况（平地起跳、往下跳）。逐帧积分 5ms 步长、
8 秒上限只要 1600 步，完全够快。

### 判定逻辑（踩过的坑）

**错误做法 1**：`reach_x < dx` 判定 → 把「3m 外 5m 高」误判为不可达
（上升段到 5m 高时水平已飞出很远）。

**错误做法 2**：三维最近距离 → 把「8m 平跳」误判为不可达
（斜抛到 8m 水平时高度必然 9.3m，三维距离 9.3m，但这实际可达）。

**正确做法**：两个条件 —— 轨迹在某个时刻水平距离 ≥ dx（能越过），
且那一刻的竖直位置满足目标需求（`z >= dz - 0.5m`）。

### 求解结果示例

| 目标 | 解得方案 |
|---|---|
| 3m 外 5m 高平台 | 二段 5°，偏差 0.0m |
| 8m 平跳 | 二段 49°，偏差 0.0m |
| 30m 平跳 | 二段 15°，偏差 0.0m |
| 5m 外 15m 高 | 二段 89°，偏差 2.3m |
| 原地跳到 18m | 二段 89°，顶点 29.4m |

**注意**：`5m 外 15m 高` 偏差 2.3m 是斜抛的几何限制（到 15m 高时水平必然已飞出 7.1m），
实战中需要配合空中滑翔微调。

---

## 五、你说的「提前规划多起点抛物线」

**已经在做了**，就是 `solve_to()`：

- 扫描二段角度 5°~90°（步长 2°）
- 扫描二段时机（一段顶点的 0.5~1.3 倍）
- 共 44 × 6 = 264 种组合，每种积分一次轨迹
- 取「越过目标时偏差最小」的方案

输出 `(s2_deg, s2_delay_s, apex, land_x)`，其中 `s2_delay_s` 就是二段触发的精确时刻。

---

## 六、乘骑快速丢球（BALL_LOD_DISTANCE + BALL_CONF）

### 距离分档（实测配置）

```json
{"key": "ss_grass_ball",
 "local_lod_distance": [10, 30, 9999],
 "other_lod_distance": [10, 30, 60]}
```

- `local_lod`：自己看到的渲染距离，超过 30m 仍可见
- `other_lod`：别人看到的距离，**上限 60m**

**实战含义**：30m 内命中率高，30-60m 需靠近，**超过 60m 丢不到**。

### 球种（BALL_CONF，29 种）

关键字段：`bigworld_catch`（能否大世界丢）、`ball_prob`（捕捉概率基数）、
`static_catch_rate`、`Noeffect_ball_prob`（无效球概率）。

- `100002` 普通咕噜球：`ball_prob: 20000`
- `100003` 高级咕噜球：`ball_prob: 30000`，`bigworld_catch: true`

---

## 七、还没做到的（需要游戏在线标定）

1. **转向精度**：`face_to()` 只是占位实现。真机上角色朝向由摇杆方向决定，
   需要标定「推杆多久 = 转多少度」。
2. **骑乘状态的跳跃键**：WeGame 大世界 `South -> Space` 是跳跃，
   但骑乘时 `IA_AbilitySlotShortCut` 也绑 SpaceBar —— 需要在游戏里实测。
3. **二段触发键**：空中再按一次跳跃键，还是另一个键？
4. **三段跳参数语义**：`290002` 的 8 个参数含义未确认。
5. **蓄力跳曲线**：`powerjump_timez_curve_1` 在 .uasset 里，需要从 pak 提取。
6. **丢球键位**：大世界丢球是哪个键？
7. **空中滑翔衔接**：二段到顶点后切飞行精灵减速，需要切换+飞行键时序标定。

---

## 八、数学本质

**可以，而且已经做了。** 整套跳跃是标准抛体运动：

```
vz(t) = vz0 + sum(impulses) - g*t
z(t)  = integral(vz) dt
x(t)  = integral(vx) dt
```

唯一的非线性来自两处：
- **垂直速度截断**（`MaxUpSpeed`）→ 分段函数
- **二段时机的自由度** → 二维搜索空间

所以求解 = **二维参数搜索 + 逐帧积分**，不需要高深算法；
关键是**参数要对**（来自游戏配置，不是猜）。