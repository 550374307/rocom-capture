# 自动化架构 —— 洛克王国

> 2026-12-06 确立。按「功能 → 场景 → 模块」逐个实现, 不做全流程整合。

## 一、设计原则

### 1. 约束归属: 约束只属于它所约束的功能

```
rkc_auto/
  common/        设备与协议事实 —— 只有这一层可被多模块共用
    __init__.py    服务地址、账号检测、摇杆档位、视角偏移
    pad.py         手柄原语(press/stick/rstick/trigger)
    view.py        视角控制(开环转向)
    flee.py        战斗逃跑(模板匹配 + 触摸点击)
    ballselect.py  切球(球列表面板)
  catch_ball/   丢球捕捉 —— 自己的距离门槛/瞄准时长/球种白名单
    target.py      目标选择
    throw.py       投掷动作
    capture.py     一轮捕捉流程
  run_route/    自动跑图 —— 自己的威胁半径/绕行策略/节点容差
    threat.py      威胁感知
    move.py        边走边转的移动原语
    route.py       路线流程(规避 + 战斗处理)
  teleport/     自动传送 —— 自己的节点类型/等待时长
  mining/       自动采矿 —— 自己的采集耗时/忙碌判定/并行数
  plant/        自动花种 —— 自己的操作队列
```

**禁止**: 用某功能的约束去约束别的功能。
例: 「捕捉时距离 <= 2000cm」属于 catch_ball, 不能影响跑图的走位距离;
「跑图时威胁半径 1500cm」属于 run_route, 不能影响捕捉时选目标。

### 2. 只用虚拟手柄

游戏只认真实 HID 输入。合成鼠标事件(SendInput / mouse_event)与触摸注入
(WM_POINTER, 微软官方 API)全部被 UE 忽略 —— 这些实测均失败过, 不再尝试。

### 3. 移动与转向同步

边走边转。视角始终指向行进方向。真人跑图极少用后退移动
(后退时视角是反的, 看不到前进的路)。

### 4. 不做全流程整合

按功能按场景逐个落地。已验证的能力不重复测试。

## 二、已验证的底层事实

### 输入

| 项 | 结论 |
|---|---|
| 有效输入通道 | 仅虚拟手柄(HID 级) |
| 合成鼠标 / 触摸注入 | 无效(UE 忽略) |
| SetCursorPos | 被游戏独占锁定, 光标不动 |
| 光标移动方式 | 右摇杆(大世界 right_stick = Mouse) |
| 左摇杆(大世界) | WASD, 走角色 |
| 前进方向 | **推杆 ly 为负** |
| 摇杆档位 | <18000 死区 / 24000 走路 166cm/s / 32767 跑步 377cm/s |
| 视角转速 | ~103 度/秒 |
| camYaw 语义 | 读数 = ctrl_rot.yaw/10, **真实朝向 = camYaw + 180** |
| camYaw 可靠性 | 移动中会跳变(358→135), **不可作闭环反馈** |
| 朝向权威源 | **位移角**(移动时的真实朝向) |

### 战斗

| 项 | 结论 |
|---|---|
| 逃跑键 | B(WeGame East→Escape) 打开逃跑确认页 |
| 逃跑确认页场景 | 纯鼠标(光标可用) |
| 逃跑操作 | 光标移到「是」→ 按 a(WeGame South→LButton) |
| 实测耗时 | **0.5 秒**退出战斗 |
| 备注 | IA_BattleSure=SpaceBar(West→x), 但纯鼠标页要用 South(a) |
| 兜底 | 打赢(技能 DPad 轮流, 16 秒/场) |

### 投掷

| 项 | 结论 |
|---|---|
| pitch 控制 | **不需要**。瞄准状态客户端自动解算, 松手回弹到弹道姿态 |
| 丢球方向 | 相机真实朝向(camYaw + 180) |
| 瞄准时的转向 | 与长按 RT 并行(不能先转再按) |
| 投掷槽校验 | item_conf_id=0 = 当前是精灵, 丢出去直接进战斗 |
| 切球 | 按住 E 映射键(DPadRight)弹球列表面板 → 选球 → 客户端发 0x0204 |
| 服务端记录 | `selected_ball` 表(账号 → 当前球种), API 已加 |
| 野外可用球 | **100002 普通咕噜球无 bigworld_catch, 野外选不到**;
|  | 100003 高级咕噜球 / 100254 / 100274 调温球 等可用 |

### 球种弹道(BALL_ACT.json 逆向, 30 种)

| 球种 | Strength | Gravity | Bounciness | 特点 |
|---|---|---|---|---|
| 100003 高级咕噜球 | 3600 | 1400 | 0.20 | 基准 |
| 100263 好战球 | 4400 | 1400 | 0.20 | 射程最远(~138m) |
| 100285 捕光球 | 4400 | 1400 | 0.20 | 同上 |
| 100261 漂浮球 | 800 | 300 | 0.20 | 滞空久, 可越障 |
| 100275 绝缘球 | 3600 | 1400 | 0.60 | 弹跳较强 |
| 100287 棱镜球 | 3600 | 1400 | 0.80 | 超弹跳 |
| 100984 拼图球 | 3800 | 1400 | 0.40 | 弹跳捕捉实测 |
| 100274 调温球 | 3600 | 1400 | 0.20 | 低平弹道 |

## 三、目标路线图

详见 `ROADMAP.md`(本地 D:/Portable/rkc_ctl/ROADMAP.md)。
五大功能: 自动丢球捕捉 / 自动跑图 / 自动传送 / 自动采矿 / 自动花种。
每项分短期(单点固定)/中期(动态目标·多场景)/长期(全场景集成)。

## 四、当前状态

| 功能 | 短期 | 中期 | 长期 |
|---|---|---|---|
| 自动丢球捕捉 | 已实现 | 未完成 | 未完成 |
| 自动跑图 | 未完成 | 未完成 | 未完成 |
| 自动传送 | 已实现 | 未完成 | 未完成 |
| 自动采矿 | 未完成 | 未完成 | 未完成 |
| 自动花种 | 未完成 | — | — |


## 五、投掷槽类型（球 vs 精灵）

0x0204 CHANGE_SELECTED_THROW_ITEM_REQ 的结构:

```
field1 { field1 = 类型码, field2 = 物品实例 gid }
field2 = 剩余数量
```

- **类型码 1 = 球**, 2 = 精灵/魔法等其它
- field2 是 **物品实例 gid**(不是配置ID), 需查 bag_item.gid -> item_id 得配置ID
- 服务端 `selected_ball` 表记录: (account, item_conf_id, count, at_ms, kind)
- API `/api/script/position` 暴露 selectedBall / selectedBallCount / selectedBallKind

**功能分离(用户明确要求)**:

| 用途 | 投掷物 | 模块 |
|---|---|---|
| 捕捉野生精灵 | **球** | `rkc_auto/catch_ball/` |
| 采集矿物 / 战斗 | **精灵** | `rkc_auto/mining/` |

两个模块各自的 `current_slot()` 都读同一份 selected_ball, 但判定逻辑相反:
catch_ball 要求 kind=球(否则会直接进战斗), mining 要求 kind=精灵。

## 六、模块归属速查

| 常量 | 归属 | 说明 |
|---|---|---|
| CAM_YAW_OFFSET / STICK_* / TURN_RATE | common | 设备事实 |
| RO / PAD | common | 环境地址 |
| MOVE_LY / MOVE_MS / TURN_SEG_MS | run_route | 移动参数 |
| THREAT_RADIUS / EVADE_MAX_STEPS / ROUTE_NODE_TOL | run_route | 威胁与路线 |
| AIM_HOLD_MS / CATCH_MAX_DIST / YAW_TOL_DEG | catch_ball | 捕捉参数 |
| COLLECT_SECONDS / BUSY_SECONDS / MAX_PARALLEL | mining | 采集调度 |
| NODE_TYPES / PICK_RADIUS | teleport | 传送点 |

**规则**: 上表每一行只被自己那一行的模块使用, 不跨模块复用。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


### 转向通道最终结论（2026-12-06 23:13 标定，修正前文）

**大世界转视角 = 右摇杆**（WeGame 的 `right_stick: mode=Mouse` 映射出的鼠标X增量 = UE 的 `IA_Turn`）。

| 项 | 实测值 |
|---|---|
| 右摇杆满推 32000 | **101 度/秒**（rx>0 右转，rx<0 左转） |
| 右摇杆半推 16000 | 21 度/秒（近似线性） |
| 方向键 left/right | A/D = **侧移**，不转视角 |
| 转向生效条件 | **必须在移动中**（静止时客户端不发包，视角不动） |

**前提条件（踩坑记录）**：**不能有 UI 面板开着**。
长按选球映射键(DPadRight=E)会弹出球列表面板，游戏切到纯鼠标场景，
此时右摇杆变成「移鼠标」，视角完全转不动 —— 表现为「推右摇杆没反应」。
转向前需确保没有面板打开。

**判读输入是否生效**：看 `ageMs` 是否刷新（位置包在更新），不要只看 `camYaw`
（静止时 camYaw 是旧值，会误判成「转向无效」）。

**实测走位收敛性**（朝目标点走 5 步）：方向误差 +9.9° → +2.4° → +2.5° → +2.9°，
距离 4405cm → 2709cm，单步位移 370~556cm。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


### 转向通道最终结论（2026-12-06 23:13 标定，修正前文）

**大世界转视角 = 右摇杆**（WeGame 的 `right_stick: mode=Mouse` 映射出的鼠标X增量 = UE 的 `IA_Turn`）。

| 项 | 实测值 |
|---|---|
| 右摇杆满推 32000 | **101 度/秒**（rx>0 右转，rx<0 左转） |
| 右摇杆半推 16000 | 21 度/秒（近似线性） |
| 方向键 left/right | A/D = **侧移**，不转视角 |
| 转向生效条件 | **必须在移动中**（静止时客户端不发包，视角不动） |

**前提条件（踩坑记录）**：**不能有 UI 面板开着**。
长按选球映射键(DPadRight=E)会弹出球列表面板，游戏切到纯鼠标场景，
此时右摇杆变成「移鼠标」，视角完全转不动 —— 表现为「推右摇杆没反应」。
转向前需确保没有面板打开。

**判读输入是否生效**：看 `ageMs` 是否刷新（位置包在更新），不要只看 `camYaw`
（静止时 camYaw 是旧值，会误判成「转向无效」）。

**实测走位收敛性**（朝目标点走 5 步）：方向误差 +9.9° → +2.4° → +2.5° → +2.9°，
距离 4405cm → 2709cm，单步位移 370~556cm。


### 威胁感知跑图（2026-12-06 23:2x 实测）

模块: `rkc_auto/run_route/`（threat.py 感知 / move.py 移动 / route.py 流程）

| 项 | 实现 |
|---|---|
| 威胁判定 | `wilds` 接口 + 半径过滤（默认 1500cm）+ 数据龄期过滤（8s） |
| **路径预判** | `path_clear()` 沿目标方向每 200cm 采样，**移动前**判断前方是否有威胁 |
| 绕行方向 | `evade_side()` 取目标方位 ±90° 中威胁权重低的一侧 |
| 清空判定 | 绕行后威胁需清空到 1800cm 才回主线 |
| **战斗中断** | `move_step()` 内置监视线程，**进战斗立即 stop_now()**（回中+停输入） |

**为什么必须立即停**：场景切到战斗时鼠标通道接管，继续推摇杆会让视角/光标四处漂移
（用户实测反馈）。所以移动中每 200ms 查一次 `inBattle`，命中即停。

**实测**：目标点穿过花怨鳗群时 —— 直走 726cm 进入威胁区 → 自动侧移 670cm → 威胁清空 →
全程 `inBattle=False`。

### 场景前置检查

`common.in_world()` 读 pad 服务的场景识别（`/scene`）。
**非「大世界」说明有 UI 面板开着** —— 此时不能移动/转视角：
长按选球键(DPadRight=E)会弹出球列表面板，游戏切纯鼠标场景，右摇杆变移鼠标、视角转不动。
可识别场景: 大世界/地图/战斗/剧情对话/纯鼠标/拍照/家园室内/家具装修/互动轮盘。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


### 转向通道最终结论（2026-12-06 23:13 标定，修正前文）

**大世界转视角 = 右摇杆**（WeGame 的 `right_stick: mode=Mouse` 映射出的鼠标X增量 = UE 的 `IA_Turn`）。

| 项 | 实测值 |
|---|---|
| 右摇杆满推 32000 | **101 度/秒**（rx>0 右转，rx<0 左转） |
| 右摇杆半推 16000 | 21 度/秒（近似线性） |
| 方向键 left/right | A/D = **侧移**，不转视角 |
| 转向生效条件 | **必须在移动中**（静止时客户端不发包，视角不动） |

**前提条件（踩坑记录）**：**不能有 UI 面板开着**。
长按选球映射键(DPadRight=E)会弹出球列表面板，游戏切到纯鼠标场景，
此时右摇杆变成「移鼠标」，视角完全转不动 —— 表现为「推右摇杆没反应」。
转向前需确保没有面板打开。

**判读输入是否生效**：看 `ageMs` 是否刷新（位置包在更新），不要只看 `camYaw`
（静止时 camYaw 是旧值，会误判成「转向无效」）。

**实测走位收敛性**（朝目标点走 5 步）：方向误差 +9.9° → +2.4° → +2.5° → +2.9°，
距离 4405cm → 2709cm，单步位移 370~556cm。


### 威胁感知跑图（2026-12-06 23:2x 实测）

模块: `rkc_auto/run_route/`（threat.py 感知 / move.py 移动 / route.py 流程）

| 项 | 实现 |
|---|---|
| 威胁判定 | `wilds` 接口 + 半径过滤（默认 1500cm）+ 数据龄期过滤（8s） |
| **路径预判** | `path_clear()` 沿目标方向每 200cm 采样，**移动前**判断前方是否有威胁 |
| 绕行方向 | `evade_side()` 取目标方位 ±90° 中威胁权重低的一侧 |
| 清空判定 | 绕行后威胁需清空到 1800cm 才回主线 |
| **战斗中断** | `move_step()` 内置监视线程，**进战斗立即 stop_now()**（回中+停输入） |

**为什么必须立即停**：场景切到战斗时鼠标通道接管，继续推摇杆会让视角/光标四处漂移
（用户实测反馈）。所以移动中每 200ms 查一次 `inBattle`，命中即停。

**实测**：目标点穿过花怨鳗群时 —— 直走 726cm 进入威胁区 → 自动侧移 670cm → 威胁清空 →
全程 `inBattle=False`。

### 场景前置检查

`common.in_world()` 读 pad 服务的场景识别（`/scene`）。
**非「大世界」说明有 UI 面板开着** —— 此时不能移动/转视角：
长按选球键(DPadRight=E)会弹出球列表面板，游戏切纯鼠标场景，右摇杆变移鼠标、视角转不动。
可识别场景: 大世界/地图/战斗/剧情对话/纯鼠标/拍照/家园室内/家具装修/互动轮盘。


### 连续移动与战斗中断（2026-12-06 23:3x 实施）

用户要求：
1. 行动要**连续**，走走停停不合适
2. 战斗时停止移动和转动视角，通过**检测成员变量的赋值**实现
   （不是"发现已经在战斗了才反应"，而是"赋值发生的那一刻就响应"）
3. 该约束**仅限于大世界场景下的该移动功能**，不影响其他功能

实现（`run_route/move.py`）：

```python
class MotionGuard:
    def __init__(self):
        self.in_battle = False   # 上一次读到的成员变量值
        self.stopped = False

    def poll(self):
        cur = bool(player_state().get("inBattle"))
        if cur and not self.in_battle:   # 赋值跳变 False -> True
            self.in_battle = True
            self.stopped = True
            return True
        self.in_battle = cur
        return False
```

`move_to()` 一次推杆保持到底（HOLD_MS=60s），循环里只做
「战斗检测 → 到达检测 → 转向」，**不回中、不分段重启**。

| 实测 | 结果 |
|---|---|
| 连续移动 | 一次推杆 8.8s 走 **3309cm**（376 cm/s ≈ 跑步档），41 次轮询 |
| 战斗中断 | 走向锤头鹳，**赋值跳变瞬间**停止移动与转向，停在距目标 108cm |
| 中断耗时 | 19.1s（67 次轮询，间隔 120ms） |

**作用域**：`MotionGuard` 只在 `run_route/move.py` 内使用，
`catch_ball`（丢球）、`mining`（采矿）等模块不受此约束影响。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


### 转向通道最终结论（2026-12-06 23:13 标定，修正前文）

**大世界转视角 = 右摇杆**（WeGame 的 `right_stick: mode=Mouse` 映射出的鼠标X增量 = UE 的 `IA_Turn`）。

| 项 | 实测值 |
|---|---|
| 右摇杆满推 32000 | **101 度/秒**（rx>0 右转，rx<0 左转） |
| 右摇杆半推 16000 | 21 度/秒（近似线性） |
| 方向键 left/right | A/D = **侧移**，不转视角 |
| 转向生效条件 | **必须在移动中**（静止时客户端不发包，视角不动） |

**前提条件（踩坑记录）**：**不能有 UI 面板开着**。
长按选球映射键(DPadRight=E)会弹出球列表面板，游戏切到纯鼠标场景，
此时右摇杆变成「移鼠标」，视角完全转不动 —— 表现为「推右摇杆没反应」。
转向前需确保没有面板打开。

**判读输入是否生效**：看 `ageMs` 是否刷新（位置包在更新），不要只看 `camYaw`
（静止时 camYaw 是旧值，会误判成「转向无效」）。

**实测走位收敛性**（朝目标点走 5 步）：方向误差 +9.9° → +2.4° → +2.5° → +2.9°，
距离 4405cm → 2709cm，单步位移 370~556cm。


### 威胁感知跑图（2026-12-06 23:2x 实测）

模块: `rkc_auto/run_route/`（threat.py 感知 / move.py 移动 / route.py 流程）

| 项 | 实现 |
|---|---|
| 威胁判定 | `wilds` 接口 + 半径过滤（默认 1500cm）+ 数据龄期过滤（8s） |
| **路径预判** | `path_clear()` 沿目标方向每 200cm 采样，**移动前**判断前方是否有威胁 |
| 绕行方向 | `evade_side()` 取目标方位 ±90° 中威胁权重低的一侧 |
| 清空判定 | 绕行后威胁需清空到 1800cm 才回主线 |
| **战斗中断** | `move_step()` 内置监视线程，**进战斗立即 stop_now()**（回中+停输入） |

**为什么必须立即停**：场景切到战斗时鼠标通道接管，继续推摇杆会让视角/光标四处漂移
（用户实测反馈）。所以移动中每 200ms 查一次 `inBattle`，命中即停。

**实测**：目标点穿过花怨鳗群时 —— 直走 726cm 进入威胁区 → 自动侧移 670cm → 威胁清空 →
全程 `inBattle=False`。

### 场景前置检查

`common.in_world()` 读 pad 服务的场景识别（`/scene`）。
**非「大世界」说明有 UI 面板开着** —— 此时不能移动/转视角：
长按选球键(DPadRight=E)会弹出球列表面板，游戏切纯鼠标场景，右摇杆变移鼠标、视角转不动。
可识别场景: 大世界/地图/战斗/剧情对话/纯鼠标/拍照/家园室内/家具装修/互动轮盘。


### 连续移动与战斗中断（2026-12-06 23:3x 实施）

用户要求：
1. 行动要**连续**，走走停停不合适
2. 战斗时停止移动和转动视角，通过**检测成员变量的赋值**实现
   （不是"发现已经在战斗了才反应"，而是"赋值发生的那一刻就响应"）
3. 该约束**仅限于大世界场景下的该移动功能**，不影响其他功能

实现（`run_route/move.py`）：

```python
class MotionGuard:
    def __init__(self):
        self.in_battle = False   # 上一次读到的成员变量值
        self.stopped = False

    def poll(self):
        cur = bool(player_state().get("inBattle"))
        if cur and not self.in_battle:   # 赋值跳变 False -> True
            self.in_battle = True
            self.stopped = True
            return True
        self.in_battle = cur
        return False
```

`move_to()` 一次推杆保持到底（HOLD_MS=60s），循环里只做
「战斗检测 → 到达检测 → 转向」，**不回中、不分段重启**。

| 实测 | 结果 |
|---|---|
| 连续移动 | 一次推杆 8.8s 走 **3309cm**（376 cm/s ≈ 跑步档），41 次轮询 |
| 战斗中断 | 走向锤头鹳，**赋值跳变瞬间**停止移动与转向，停在距目标 108cm |
| 中断耗时 | 19.1s（67 次轮询，间隔 120ms） |

**作用域**：`MotionGuard` 只在 `run_route/move.py` 内使用，
`catch_ball`（丢球）、`mining`（采矿）等模块不受此约束影响。


### 战斗检测：抓包 + 图像双源交叉（2026-12-07 实施）

**为什么需要双源**（用户反馈「经常出现明明是战斗界面，状态却是空闲」）：

| 源 | 数据 | 优点 | 缺点 |
|---|---|---|---|
| 抓包 `/api/script/battle` | 0x1316 进 / 0x132c 出 | 精确、带 canFlee/round | **漏结束包会卡在 True**（实测 ageMs 已 90s 仍报战斗）；特殊战斗可能不发 0x1316 导致漏报 |
| 图像 `pad /scene` | 场景识别 | 直接看画面，不受丢包影响 | 识别可能失败或抖动（实测连续两次：家园室内 → 大世界） |

**交叉规则**（`rkc_auto/common/battle.py`）：

1. **任一为 True 即判战斗** —— 宁可多停一步，不可漏停（漏停会继续推杆，战斗场景切换导致鼠标漂移）
2. 抓包 True 但图像 False 且 `ageMs > 180s` → 视为**陈旧状态**，图像优先判非战斗
3. 图像多帧确认（默认 3 帧，任一帧为战斗即算战斗，否则多数票），消除抖动
4. 冲突记录到 `last_conflict` 供诊断

`detail()` 返回完整诊断：`{inBattle, reason, packet, screen, screenConfident, scene, ageSec, canFlee, round}`

`flee.py` 与 `run_route/move.py`（MotionGuard）均已改用 `battle.in_battle()`。


## 七、输入映射全表（源码逆向 2026-12-06）

### UE 侧绑定（IMC_MainUIDefault）

| InputAction | 键 |
|---|---|
| IA_Turn | MouseX（水平转视角） |
| IA_LookUp | MouseY（俯仰） |
| IA_LookAt | Gamepad_Right2D（右摇杆） |
| IA_MouseMove | Mouse2D |

### WeGame 大世界场景映射

```
left_stick  = WASD（走角色）
right_stick = Mouse (sens=0.2)（移光标）
方向键 left/right = A/D（侧移，不是转视角）
DPadRight = E    DPadLeft = Q
RT = LButton     LT = radial_menu(长按)   Start = M/Tab(长按)
```

### 实测结论（当日多次对照）

| 项 | 结论 |
|---|---|
| 前进 | 摇杆**上推 ly=+28000**（W） |
| 位移方向 | **= camYaw 读数**，无 180 度偏差 |
| camYaw 上报时机 | 只随 0x0133 移动包；静止时读数是旧值 |
| 判断输入是否生效 | 看 **ageMs 是否刷新**，不能只看 camYaw |
| 方向键 | A/D = **侧移**，不转视角 |
| 右摇杆 | 映射为 Mouse（移光标），**不改变 camYaw** |
| 转视角通道 | 大世界只能靠**鼠标X**，但游戏独占光标 → **手柄无可靠转向通道** |

**阻塞点**：自动跑图的「边走边转」依赖转向能力。三条候选路径待验证：
1. WeGame 映射配置能否让某键直发 MouseX（改 WeGame 映射文件）
2. 鼠标注入能否被游戏接受（此前 SetCursorPos 被拒，需确认是否独占导致）
3. 移动时角色朝向是否自动跟随位移方向（若是，可放弃转向）

### 焦点与输入

| 项 | 结论 |
|---|---|
| 失焦 | 输入全部被吞；必须 SetForegroundWindow |
| Alt 技巧 | **会让游戏卡死**（用户实测），禁止使用 |
| 黑屏 | 抓屏全黑 = 窗口被挂起（游戏在后台/过剧情），此时输入无效 |

### 投掷槽类型码（权威枚举）

```lua
MainUIModuleEnum.MainUIChooseType = { ITEM = 0, PET = 1, MAGIC = 2 }
```

0x0204 切包 `field1.field1` 就是这个值；`field1.field2` 是物品实例 gid
（球与精灵混用同一条包，需用 gid 查 bag_item/pet_team 区分）。


### 转向通道最终结论（2026-12-06 23:13 标定，修正前文）

**大世界转视角 = 右摇杆**（WeGame 的 `right_stick: mode=Mouse` 映射出的鼠标X增量 = UE 的 `IA_Turn`）。

| 项 | 实测值 |
|---|---|
| 右摇杆满推 32000 | **101 度/秒**（rx>0 右转，rx<0 左转） |
| 右摇杆半推 16000 | 21 度/秒（近似线性） |
| 方向键 left/right | A/D = **侧移**，不转视角 |
| 转向生效条件 | **必须在移动中**（静止时客户端不发包，视角不动） |

**前提条件（踩坑记录）**：**不能有 UI 面板开着**。
长按选球映射键(DPadRight=E)会弹出球列表面板，游戏切到纯鼠标场景，
此时右摇杆变成「移鼠标」，视角完全转不动 —— 表现为「推右摇杆没反应」。
转向前需确保没有面板打开。

**判读输入是否生效**：看 `ageMs` 是否刷新（位置包在更新），不要只看 `camYaw`
（静止时 camYaw 是旧值，会误判成「转向无效」）。

**实测走位收敛性**（朝目标点走 5 步）：方向误差 +9.9° → +2.4° → +2.5° → +2.9°，
距离 4405cm → 2709cm，单步位移 370~556cm。


### 威胁感知跑图（2026-12-06 23:2x 实测）

模块: `rkc_auto/run_route/`（threat.py 感知 / move.py 移动 / route.py 流程）

| 项 | 实现 |
|---|---|
| 威胁判定 | `wilds` 接口 + 半径过滤（默认 1500cm）+ 数据龄期过滤（8s） |
| **路径预判** | `path_clear()` 沿目标方向每 200cm 采样，**移动前**判断前方是否有威胁 |
| 绕行方向 | `evade_side()` 取目标方位 ±90° 中威胁权重低的一侧 |
| 清空判定 | 绕行后威胁需清空到 1800cm 才回主线 |
| **战斗中断** | `move_step()` 内置监视线程，**进战斗立即 stop_now()**（回中+停输入） |

**为什么必须立即停**：场景切到战斗时鼠标通道接管，继续推摇杆会让视角/光标四处漂移
（用户实测反馈）。所以移动中每 200ms 查一次 `inBattle`，命中即停。

**实测**：目标点穿过花怨鳗群时 —— 直走 726cm 进入威胁区 → 自动侧移 670cm → 威胁清空 →
全程 `inBattle=False`。

### 场景前置检查

`common.in_world()` 读 pad 服务的场景识别（`/scene`）。
**非「大世界」说明有 UI 面板开着** —— 此时不能移动/转视角：
长按选球键(DPadRight=E)会弹出球列表面板，游戏切纯鼠标场景，右摇杆变移鼠标、视角转不动。
可识别场景: 大世界/地图/战斗/剧情对话/纯鼠标/拍照/家园室内/家具装修/互动轮盘。


### 连续移动与战斗中断（2026-12-06 23:3x 实施）

用户要求：
1. 行动要**连续**，走走停停不合适
2. 战斗时停止移动和转动视角，通过**检测成员变量的赋值**实现
   （不是"发现已经在战斗了才反应"，而是"赋值发生的那一刻就响应"）
3. 该约束**仅限于大世界场景下的该移动功能**，不影响其他功能

实现（`run_route/move.py`）：

```python
class MotionGuard:
    def __init__(self):
        self.in_battle = False   # 上一次读到的成员变量值
        self.stopped = False

    def poll(self):
        cur = bool(player_state().get("inBattle"))
        if cur and not self.in_battle:   # 赋值跳变 False -> True
            self.in_battle = True
            self.stopped = True
            return True
        self.in_battle = cur
        return False
```

`move_to()` 一次推杆保持到底（HOLD_MS=60s），循环里只做
「战斗检测 → 到达检测 → 转向」，**不回中、不分段重启**。

| 实测 | 结果 |
|---|---|
| 连续移动 | 一次推杆 8.8s 走 **3309cm**（376 cm/s ≈ 跑步档），41 次轮询 |
| 战斗中断 | 走向锤头鹳，**赋值跳变瞬间**停止移动与转向，停在距目标 108cm |
| 中断耗时 | 19.1s（67 次轮询，间隔 120ms） |

**作用域**：`MotionGuard` 只在 `run_route/move.py` 内使用，
`catch_ball`（丢球）、`mining`（采矿）等模块不受此约束影响。


### 战斗检测：抓包 + 图像双源交叉（2026-12-07 实施）

**为什么需要双源**（用户反馈「经常出现明明是战斗界面，状态却是空闲」）：

| 源 | 数据 | 优点 | 缺点 |
|---|---|---|---|
| 抓包 `/api/script/battle` | 0x1316 进 / 0x132c 出 | 精确、带 canFlee/round | **漏结束包会卡在 True**（实测 ageMs 已 90s 仍报战斗）；特殊战斗可能不发 0x1316 导致漏报 |
| 图像 `pad /scene` | 场景识别 | 直接看画面，不受丢包影响 | 识别可能失败或抖动（实测连续两次：家园室内 → 大世界） |

**交叉规则**（`rkc_auto/common/battle.py`）：

1. **任一为 True 即判战斗** —— 宁可多停一步，不可漏停（漏停会继续推杆，战斗场景切换导致鼠标漂移）
2. 抓包 True 但图像 False 且 `ageMs > 180s` → 视为**陈旧状态**，图像优先判非战斗
3. 图像多帧确认（默认 3 帧，任一帧为战斗即算战斗，否则多数票），消除抖动
4. 冲突记录到 `last_conflict` 供诊断

`detail()` 返回完整诊断：`{inBattle, reason, packet, screen, screenConfident, scene, ageSec, canFlee, round}`

`flee.py` 与 `run_route/move.py`（MotionGuard）均已改用 `battle.in_battle()`。


### 战斗逃跑优化到 1.69 秒（2026-12-07 实测）

**目标 <5s，实测 1.69s。**

**优化项**：

| 项 | 优化前 | 优化后 | 说明 |
|---|---|---|---|
| 模板匹配范围 | 全屏 4K（0.29s/次） | **区域匹配 0.055s/次** | 只匹配按钮所在区域 |
| 弹窗检测 | 固定 sleep 1.7s | 轮询，上限 0.9s | 先等 0.15s 再测，命中即返回 |
| 光标移动 | 多步逼近（每步 0.32s） | 一步到位（按距离算时长） | 实测 0.53 px/ms |
| 战斗结束判定 | 固定等待 | 轮询 0.1s | 命中即返回 |
| 不可逃战斗 | 白等到超时 | **`canFlee` 前置判断，立即返回** | 关键修复 |

**关键发现 1：匹配区域必须覆盖按钮实际位置**

实测「是」按钮在全屏的 **x=0.315 / y=0.668**（屏宽高比例）。
最初把区域设成 `x>0.42, y>0.42` 完全错过按钮，导致 18 秒白等。
现在区域：`X=0.25, Y=0.52, W=0.45, H=0.30`，匹配耗时 0.055s、score 0.9968。

**关键发现 2：不是所有战斗都能逃**

服务端 `/api/script/battle` 的 `canFlee` 只在 `battleMode == 1`（普通 PVE）时为 True。
实测遇到的 `battleMode=27`（活动/特殊玩法）**界面上根本没有逃跑按钮**，
之前按 B 无弹窗就是这个原因，不是速度问题。

`flee()` 现在先查 `can_flee()`，不可逃直接返回 False，不白跑。

**完整链路耗时分布**：
```
focus_game          0.25s
open_dialog         1.40s   (B键 + 轮询检测)
move_cursor         ~0.1s   (一步到位)
press a             ~0.2s
battle_end 轮询      ~0.1s
─────────────────────────
总计                1.69s
```
