# 游戏按键映射权威表

> **这是本项目按键的唯一权威文档。** 遇到冲突以本表为准。
>
> 2026-12-09 整合。此前键位散在 `INPUT_SYSTEM.md`（IMC 逆向）、
> `WEGAME_PAD_MAPPING.md`（旧快照）、`AUDIT_PLAYBACK.md` 第 22 节（WeGame 层）三处，
> 且互相矛盾。本文统一，并标注每条的**证据等级**。

---

## 零、裁决规则（重要）

### 0.1 证据等级

| 等级 | 来源 | 可信度 |
|---|---|---|
| **A** | **用户实操确认** | 最高，可推翻任何逆向结果 |
| **B** | dump 数据验证（移动包/协议时序） | 高，客观数据 |
| **C** | 游戏资产逆向（IMC json / RIDE_SKILL_UI_CONF） | 中，可能被简化或遗漏 |
| **D** | WeGame mapping 快照（2026-11） | 低，已确认缺 ChordedPress+LB 与 turbo |

### 0.2 冲突处理

```
用户实操(A)  >  dump 验证(B)  >  资产逆向(C)  >  WeGame 快照(D)
```

**踩过的坑（都是 C/D 与 A 冲突）**：

| 逆向说法 | 实测真相 |
|---------|---------|
| 水中骑乘按 E ¹ | **水中也是 R** |
| 骑乘中按 R 收起 ¹ | **按 R 无效，只能 X** |
| 攀爬有专用键 E ¹ | **无专用键，W 自动触发** |
| WEgame 大世界 North 只是「X 取消乘骑」² | **单击 R = 乘骑，长按 X = 取消** |

¹ 来自 IMC 逆向（C）　² 来自旧快照遗漏长按（D）

### 0.3 按键是数字信号

**原生是键鼠控制，手柄只是映射层。**

- 不存在「满按 / 轻按」—— 一次按键就是一次固定脉冲
- 单次飞行脉冲固定 **1416cm**（17 样本，变异系数 4.22%）
- 早期把脉冲高度离散（159~2709cm）解释成「按得轻重」是**错的**，那是采样混叠

---

## 一、三层映射结构

```
物理手柄/键盘
   ↓  【第一层】WeGame 映射（config.toml，按场景切换）
键盘按键（R / X / Space / F …）
   ↓  【第二层】UE Enhanced Input IMC（按 UI 上下文切换）
InputAction（IA_AbilitySlotOnPet / IA_CanelRideAbility …）
   ↓
游戏动作
```

**任一层错都无效。** 两层都可能因状态变化而切换 —— 这是所有坑的根源。

### 1.1 第一层：WeGame 的 13 个场景

| id | 名称 | 说明 |
|---|---|---|
| 0 | `BigWorld` | 大世界 |
| 1 | `BigWorldHome` | 家园室内 |
| 2 | `Photo` | 拍照 |
| 3 | `PhotoBigWorld` | 拍照-大世界 |
| 4 | `RPAction` | 互动轮盘 |
| 5 | `Map` | 地图 |
| 6 | `HomeDecoration` | 家园装修 |
| 7-10 | `BattleSkill` / `BattleChange` / `BattleCapture` / `BattleBackpack` | 战斗四态（共用一段映射） |
| 11 | `Dialogue` | 剧情对话 |
| 12 | `PureMouse` | 纯鼠标 |

### 1.2 第二层：IMC 按状态切换（坐骑相关）

| 当前状态 | IMC |
|---|---|
| 陆地未骑 | `IMC_PlayerAbilityNormal` |
| 骑乘中 | `IMC_PlayerAbilityOnPet` |
| 水中 | `IMC_PlayerAbilityWater` |
| 空中 | `IMC_PlayerAbilityAir` |
| 攀爬 | `IMC_PlayerAbilityClimb` |

---

## 二、大世界（BigWorld）—— 最常用

### 2.1 手柄 → 键盘（WeGame 层，证据 D）

| 手柄 | 单击 | 长按 |
|---|---|---|
| **South (A)** | **Space** | — |
| **East (B)** | **RButton**（右键） | — |
| **West (X)** | **F** | **WheelDown** |
| **North (Y)** | **R**（乘骑） | **X**（取消） ★ |
| DPadUp | cycle_prev | — |
| DPadDown | cycle_next | — |
| DPadLeft | Q | — |
| DPadRight | E | — |

### 大世界 DpadUp/Down 的真实语义（2026-12-09 实测）

`DPadUp` → WeGame「循环组 -」→ 上一只出战精灵
`DPadDown` → WeGame「循环组 +」→ 下一只出战精灵
长按 1s → 打开精灵编队界面

实测序列（队伍 slots = [16946, 1, 64, 6, 627, 39167]）：
```
起点       gid=16946 slot=0
down       gid=16946 slot=0   （首次按键可能被吞）
down       gid=1     slot=1
down       gid=64    slot=2
up         gid=1     slot=1
```

**注意**：处于「互访」状态时该操作完全无效，0x18ba 不会发出。
详见 [MAIN_PET.md](MAIN_PET.md)。

| RB | V | — |
| **LT** | — | **radial_menu**（8 项轮盘） |
| **RT** | **LButton**（左键） | — |
| **Start** | **M**（地图） | **Tab**（背包） |
| Back | Escape | — |
| L3 | G | — |
| R3 | C | — |

**★ 关键**：坐骑相关的两个操作都在 North 键上 —— 单击得 `R`（乘骑），长按得 `X`（取消）。
这解释了为什么「按 R 乘骑 / 按 X 取消」是同一个物理键的两种按法。

**组合键（ChordedPress，先长按 LB 再按）**：

```
West  (X) -> F9
North (Y) -> F10
South (A) -> F11
East  (B) -> F12
```

**摇杆（大世界）**：

```
left_stick : mode=WASD  deadzone=0.15  sens=None  exp=None
right_stick: mode=Mouse deadzone=0.15  sens=0.2   exp=1
```

### 2.2 键盘 → InputAction（IMC 层，证据 C，已按实测校正）

| 动作 | IA | 键 | 证据 |
|---|---|---|---|
| 跳跃 | `IA_AbilitySlotJump` | SpaceBar | C |
| **乘骑** | `IA_AbilitySlotOnPet` | **R**（Released，需按住约 120ms） | **A** |
| **取消乘坐** | `IA_CanelRideAbility` | **X** | **A** |
| 交互/采集 | `IA_InteractionStart` | F | C |
| 切换交互目标 | — | 滚轮上下 | C |
| 冲刺 | `IA_PlayerDashStart_Normal` | LeftShift / RButton | C |
| 蹲下 | `IA_AbilitySlotCrouch` | C | C |
| 走/跑切换 | `IA_ChangeWalkRun` | LeftControl（双击） | C |
| 打开地图 | `IA_OpenMapUI` | M | C |
| 打开背包 | — | B | C |
| 打开精灵 | — | P | C |
| 打开任务 | — | J | C |

### 2.3 空地状态键（**最容易搞错的地方**）

**同一个空格，四种含义**：

| 当前状态 | 空格的作用 | 证据 |
|---|---|---|
| 地面骑乘中 | **起跳** | **A** |
| 空中（还没切飞行精灵） | **切换乘坐飞行精灵起飞** | **A** |
| 空中（已飞） | **维持高度**（补向上力）/ 缓慢下落 | **A** |
| 攀爬中 | **跳跃攀爬一段距离**（更快，额外扣体力） | **A** |

**这不是键位映射，是状态机。** 写死一个映射必然有一半场景失效。

### 2.4 坐骑技能：LShift vs 右键 vs 空格（证据 A，用户逐个精灵实测 2026-12-08）

**三条规律**：

```
Space    = 跳跃 / 飞行起飞（所有精灵通用）
LShift   = 主坐骑技能（具体是什么取决于精灵种类）
鼠标右键  = 万能坐骑技能键（飞行/陆地/水行精灵都能触发）
```

**关键洞察：右键是万能键。** LShift 的效果取决于精灵，右键在所有类型上都能触发坐骑技能。

#### 实测样本（用户逐个验证）

| 精灵 | 类型 | Space | LShift | 右键 |
|---|---|---|---|---|
| 岚鸟 | 飞行 | 双击起飞；飞行中按可向上 | 飞行技能 | 飞行技能（向上推力）|
| 火神 | 陆地 | 普通跳跃 | 二段跳 | 二段跳 |
| 蹦蹦花 | 陆地 | 普通跳跃 | 二段跳 | 二段跳 |
| 游蛇魔使 | 水陆 | 普通跳跃 | 持续冲刺加速 | 持续冲刺 |
| 迪莫 | 陆地 | 普通跳跃 | 精灵视野 | 精灵视野 |
| **名古龙类** | **飞行** | 普通跳跃 | **悬停**（持续扣体力）| **飞行**（≠ LShift）|

> ⚠️ **名古龙是例外**：右键 = 飞行，LShift = 悬停，两者功能不同。
> 因为 LShift（悬停）没有手柄映射，右键走的是飞行主技能。
> 影响不大（飞行够用），但悬停当前无法用手柄触发。

#### 「右键 == LShift」的边界

```
火神 / 蹦蹦花 / 游蛇魔使 / 迪莫:  右键 == LShift（同一技能）
岚鸟:                          右键 == LShift（都是飞行技能）
名古龙:                        右键 = 飞行，LShift = 悬停   ≠  例外
```

#### 手柄怎么按（WeGame 层）

```toml
# config.toml 大世界
source = "East"          # 手柄 B   -> RButton -> IA_PetRiddingSkillStart_OnPet
source = "South"         # 手柄 A   -> Space   -> 跳跃/起飞
source = "North"         # 手柄 Y   -> R       -> 乘骑（短按）/ X 取消（长按）
``'

游戏 IA：`IA_PetRiddingSkillStart_OnPet <- LeftShift / RightMouseButton`
（两个绑定等价，所以手柄 B 能触发坐骑技能）

**实战用途**：`FAST_THROW_new.md`（手柄实现版，`FAST_THROW.md` 是其上游的机制还原版）记录「丢球后必须用坐骑技能键（手柄 B）打断 ThrowBuff 动画，
否则要等约 1 秒，期间连发全被丢弃」。实测最优周期 390ms，2.6 发/秒。

#### 哪些精灵有冲刺技能（2026-12-09 已解决）

完整数据：`navdata/ride_skills.json`（804 只，自动生成）
方法：`docs/RIDE_SKILLS.md`

**判据**：`active_skill_list` → `RIDE_BASIC_MOVEMENT[id].move_param_3` 的曲线路径含 `dash` 就是冲刺。

```
804 只坐骑精灵中：
  142 只（17.7%）  有冲刺技能            <- 真正提速
  662 只（82.3%）  视野/二段跳/滑翔/被动
```

冲刺按曲线分：`ride_dash2_*`（二级，最快）> `ride_dash_*` > `powerdash_*`（蓄力）。

**反向验证 6/6 通过**（用户实测的岚鸟/火神/蹦蹦花/游蛇魔使/迪莫）。

**关键对照**：火神 3006 `[140002, 70001]` = 二段跳；火神（阿布联动） 3899 `[60105, 70001]` = 冲刺（`ride_dash2_curve_5`）。
同一只精灵两个形态，差异直接暴露判据。
冲刺精灵举例：

```
陆蓄力冲刺: 绅士鸡 邪眼巨魔 星光狮 星光狮月光 呼呼猪 徘徊爪爪 陨星虫
           机甲小子 赫拉 慈母鼠 棋骑士(白/黑) 秩序鱿墨 画间沉铁兽 迷迷箱怪
海冲刺:     恶魔狼 鸭吉吉x4 咔咔壳 音速犬 蓝蝶鲨 帕尔萨斯 海盔虫x2
           海枝枝x4 月牙雪熊 水星龙弦 针叶巡林 水蛇锁 加油蟹x2 克莱因龙 呼呼猪
```

---

## 三、完整操作链（证据 A，用户原话整理）

### 3.1 陆地 → 空中

```
按空格起跳
  * 部分精灵拥有二段跳技能, 就没有空格起跳的能力, 改用坐骑技能键起跳
到空中后**再按一次空格** -> 自动切换乘坐飞行精灵起飞
之后**每隔几秒按空格** -> 触发飞行提供限时向上的力, 维持飞行
```

飞行维持间隔实测：玩家按的中位 **3.0 秒**，但那是操作节奏不是游戏强制。
从数据反推「维持高度临界值」= 单次脉冲 1416 ÷ 飞行中下坠 547 ≈ **2.59 秒**。
代码取 **2800ms**（体力是瓶颈时留余量）。

### 3.2 水中乘骑 → 空中

```
按空格起跳到空中
再按一次空格 -> 切飞行精灵起飞
之后同样每隔几秒按空格维持
```

### 3.3 空中 → 陆地

```
飞行状态下按空格     -> 缓慢下落
快速落地: 按 X 取消乘坐
快速下落技巧: X 取消 -> 快落地时按 R 或空格重新乘骑, 交替按可快速下落
极端做法: X 取消快速下落, 快落地时 R/空格 乘骑飞行精灵
  **该操作没操作好容易摔死**
```

**安全约束**：离地 > 15m 时禁止 X 取消（见「五、落体伤害」）。

### 3.4 攀爬（没有专用按键）

| 操作 | 效果 |
|---|---|
| 靠近墙面**按 W 前进** | 自动攀爬 |
| 攀爬中按 **W** | 继续向上 |
| 攀爬中按 **X** | 取消攀爬 |
| 攀爬中按 **空格** | 跳跃攀爬一段距离（更快，额外扣体力） |

两条硬约束：
- 攀爬**持续消耗体力**
- **乘坐精灵时无法触发攀爬**

---

## 四、其他场景键位

### 4.1 地图（Map）

| 手柄 | 单击 | 长按 |
|---|---|---|
| South (A) | **LButton**（虚拟光标确认） | — |
| East (B) | Escape（关地图） | — |
| LT | — | **WheelUp**（放大） |
| RT | — | **WheelDown**（缩小） |

**摇杆参数与其它场景不同**：

```
left_stick : mode=Mouse  deadzone=0.15  sens=0.2  exp=1
right_stick: mode=Arrows deadzone=0.15  sens=None exp=None   <- 方向键!
```

**地图里右摇杆 = 方向键**（`mode=Arrows`），不是鼠标。
实测：方向键移图速度固定、与缩放无关，以窗口中心为锚点沿边缘推进，能画出矩形轨迹。

### 4.2 战斗（四态共用）

| 手柄 | 映射 | 用途 |
|---|---|---|
| South (A) | LButton | 确认 |
| East (B) | **Escape** | **逃跑** |
| West (X) | Space | 跳跃/闪避 |
| North (Y) | X | 捕获/更多 |
| DPadUp/Down/Left/Right | 1 / 3 / 4 / 2 | 技能 1-4 |
| LB / RB | cycle_prev / cycle_next | 切换战斗行为 |
| LT / RT | 5 / 6 | 技能 5-6 |
| Start | Tab | 背包 |
| Back | Enter | 确认 |
| L3 | T | 换宠 |
| R3 | Z | — |

```
left_stick : mode=Mouse  deadzone=0.15  sens=0.2  exp=1
right_stick: mode=Scroll deadzone=0.15  sens=0.1  exp=0.5  drive=y
```

### 4.3 主界面（IMC_MainUIDefault，84 条）

| 动作 | 键 |
|---|---|
| 地图 | M |
| 背包 | B |
| 精灵 | P |
| 任务 | J |
| 图鉴 | F4 |
| 好友 | O |
| 攻略 | H |
| 魔法手册 | F3 |
| 活动 | F2 |
| 菜单 | Escape |
| 选精灵 1-5 | One..Five |
| **交互/采集** | **F**（`IA_InteractionStart`） |
| **切换交互目标** | **滚轮上下** |

### 4.4 大世界轮盘（LT 长按 300ms，8 项）

| 方向项 | 映射键 |
|---|---|
| 赛季 | F1 |
| 活动 | F2 |
| 手册 | F3 |
| 图鉴 | F4 |
| 任务 | J |
| 精灵 | P |
| 拍照 | I |
| 时装 | K |

---

## 五、落体伤害与安全高度（证据 A+B）

### 5.1 伤害模型

```
落差 < 15m      不扣血
15 ~ 17m        扣 1（开始扣血）
17 ~ 42m        线性 1 → 4
42 ~ 47m        线性 4 → 6
>= 47m          扣满 6 = 摔死
```

样本（dump 回溯 8 个事件 + 用户受控实验）：

| 落差 | 扣血 | 来源 |
|---|---|---|
| 9.7m / 9.9m | 0 | dump |
| 17.0m | 1 | **用户实操 3050→1350** |
| 42.3m | 4 | dump |
| 47.6m | 6（摔死） | dump |
| 49.5m | 6（摔死） | **用户实操 6300→1350** |

### 5.2 按键安全约束

**离地 > 15m 时禁止 X 取消**，只能按空格缓慢下落。

原因：X 取消是自由落体，从高处取消就是摔死。用户明确说过
「X 取消 + 重新乘骑交替下落，**没操作好容易摔死**」。

代码：`SAFE_CANCEL_HEIGHT_CM = 1500`。

---

## 六、代码映射

### 6.1 `scripts/rkc_auto/nav/ride.py`

```python
KEY_R = "r"          # 乘骑(只能上, 不能下 —— 乘骑中按 R 无效)
KEY_SPACE = " "      # 起跳 / 起飞 / 维持 / 下落
KEY_X = "x"          # 取消乘坐 / 取消攀爬(唯一的「下来」键)
KEY_SKILL = "shift"  # 坐骑技能键(二段跳精灵起跳用)

RIDE_HOLD_MS = 120   # 陆地乘骑是 Released 触发，需按住
```

核心函数：

```python
ride_key(move_mode)        # 陆地/水中都是 R，空中/攀爬返回 None
plan_action(st, move_mode, ...)  # 返回 ride/unride/jump/takeoff/flap/descend/cancel/none
RideState                  # 跟踪 riding/kind/airborne + 两个静默期
```

### 6.2 状态机动作表

| action | 键 | 触发条件 |
|---|---|---|
| `ride` | R | 地面/水中未骑 |
| `unride` | **X** | 骑乘中体力 < 25% |
| `jump` | 空格（或技能键） | 骑乘中要飞 |
| `takeoff` | 空格 | 空中未切飞行精灵 |
| `flap` | 空格 | 飞行中，距上次 > 2800ms |
| `descend` | 空格 | 要落地且高度 > 15m |
| `cancel` | X | 要落地且高度 <= 15m；或攀爬中体力 < 15% |
| `climb` | 无 | 攀爬中（W 自己走） |
| `climb_jump` | 空格 | 攀爬中要快且体力 > 40% |

**陆地骑乘的鼠标/键盘真值**：`R` 是 Released 触发，短按可能失效，需按住 120ms。

---

## 七、待验证

| 项 | 现状 | 怎么验 |
|---|---|---|
| 二段跳精灵的技能键 | 代码用 LeftShift，未实测 | 骑二段跳精灵按 Shift 看是否起跳 |
| 飞行维持最优间隔 | 2800ms（体力预算推算） | 长距离飞行看是否够用 |
| 水中切换坐骑的细节 | 只知道按 R | 水里按 R 后如何切飞行精灵 |
| 地图虚拟光标 u/v → 像素 | 机制已懂，映射未标定 | 传送选点时校准 |

---

## 七点五、键位表是怎么 join 出来的（含一个致命偏移）

### 三个数据源

```
源A  动作定义（功能名 + numList 索引）
     NRC/Content/ScriptC/Data/Bin/BinDataCompressed/BUTTON_SETTING_CONF.json
     -> RocoDataRows{ id: {id, sort_id, button_action_name, numList[]} }

源B  当前绑定（实际按键）
     C:/Users/<用户名>/AppData/Local/NRC/Saved/NrcCustomKeyMapping.json
     -> Mapping[225]  索引 0 起

源C  功能描述文本（中文）
     NRC/Content/ScriptC/Data/Bin/BinLocalize/zh_Hans/BUTTON_SETTING_CONF.json
     -> LocalizationStrings{ id: 描述 }
```

### ★ 致命偏移：numList 是 1-based，Mapping 是 0-based

```python
功能 = 源A.button_action_name
键   = 源B.Mapping[ numList[i] - 1 ]     # 必须减 1
```

**不减 1 的后果**：

```
用 Mapping[n]   -> id=2 向前移动 得到 S   （整体移一位，WASD 全乱）
用 Mapping[n-1] -> id=2 向前移动 得到 W   （正确）
```

已固化的 join 结果：`navdata/keybinding_resolved.json`（63 个动作）

> 该文件与本仓库同目录（`/opt/src/rocom-capture/navdata/`），已提交 git。
> 同目录还有 `button_setting_conf.json`（原始动作定义）与 `game_keymapping.json`（原始 Mapping[225]）。

### 已确认的关键动作（与设置界面截图交叉验证）

| 动作id | 功能 | 键 |
|---|---|---|
| 2-5 | 前/后/左/右移动 | W / S / A / D |
| **6** | 跳跃；快捷骑乘；飞行骑乘技能 | **SpaceBar** |
| **7** | 冲刺；使用骑乘技能 | **LeftShift** |
| 8 | 切换行走/跑步 | LeftControl（双击）|
| **10** | 交互；拾取 | **F** |
| **11** | **取消骑乘**/攀爬/变形 | **X** |
| 12 | 选择咕噜球/装备食物 | E |
| 13 | 选择魔法 | Q |
| **14** | **进入骑乘状态**；骑乘技能 | **R** |
| 15 | 下蹲/呼唤/铲除植物 | C |
| 23 | 打开菜单界面/退出 | Escape |
| 26 | 打开地图界面 | M |
| 29 | 打开背包界面 | B |
| 27 | 打开精灵界面 | P |
| 28 | 打开任务界面 | J |

### 已知数据瑕疵

```
动作7（冲刺）的 numList 里有 226，但 Mapping 长度只有 225（最大索引 224）
=> 越界。说明游戏的 numList 与 Mapping 数组不完全对齐，个别动作可能失效。
```

---

## 八、数据来源

| 层 | 源文件 | 状态 |
|---|---|---|
| WeGame | `rail_files/rail_gamepad_config/<id>/Xbox/config.toml` | **权威**（用户本机，2026-12 生效版） |
| WeGame（旧） | `D:\Portable\wegame-pad-analysis\mapping_full.txt` | ⚠️ 2026-11 快照，缺 ChordedPress+LB 与 turbo |
| IMC | `NRC/Content/Input/Mappings/IMC_*.json`（111 个） | 可查，但**与实测有出入** |
| 跳跃参数 | `RIDE_SKILL_UI_CONF` / `RIDE_BASIC_MOVEMENT` | 可查 |
| 实操 | 用户确认 + dump 数据 | **最高优先级** |

---

## 八点五、踩过的坑（全部真实发生过）

### 坑 0：没先查项目已有文档（最严重，浪费最多时间）

```
INPUT_SYSTEM.md      已写完整按键表（含骑乘中 19 条绑定）
FAST_THROW_new.md    已写「B = 坐骑技能」及打断动画机制（FAST_THROW.md 是其机制还原上游）
AUDIT_PLAYBACK.md    第 22/23 节有完整大世界映射表

我却在重新逆向 IMC_*.json + WeGame config.toml，
并得出「坐骑技能无法用手柄触发」的错误结论。
```

**改按键相关代码前，先 grep 这几个文件。**

#### ⚠️ 但「先查文档」不等于「直接信文档」

**已有文档也可能是错的。**查到了还要看证据等级（见第零节）。

实例（2026-12-09）：同一份 `INPUT_SYSTEM.md` 里有两条硬错误，
都是逆向 IMC 绑定表得出、与实操不符：

| 文档写的 | 实际（用户实操）|
|---|---|
| 水中骑乘按 E | **水中也是 R** |
| 骑乘中再按 R 就是收起 | **按 R 无效，只能 X** |

所以正确的顺序是：

```
1. 先查现有文档（避免重复劳动）
2. 看该文档的证据等级（A/B/C/D）
3. 不是 A 级的，实测确认后再用
4. 发现错误，回去修文档（而不是另写一份）
```

### 坑 1：只看 WeGame 映射，不看游戏键位

```
错：查 config.toml 看到 North->R，就直接说「上坐骑=R」
缺：还要确认游戏里 R 真的绑到「进入骑乘状态」
对：查 BUTTON_SETTING_CONF.json 的动作id=14 确认
```

### 坑 2：numList 是 1-based（见七点五）

### 坑 3：OCR 长截图会臆断

```
从长截图 OCR 读出「V = 进入骑乘」，实际是「R = 进入骑乘」。
OCR 调用超时后没看清结果就下了结论。
长截图拼接后字很小，优先用局部高清图。
```

### 坑 4：DLL 里没有内嵌映射表

```
pad_map_tool64.dll 只有 toml++ 解析器和错误串，
真正的表在游戏目录的 rail_gamepad_config/<wegame_id>/Xbox/config.toml。
```

### 坑 5：LB 不存在于 WeGame 大世界 source 列表

```
实测大世界 action_set 的 source 全集:
  East West North South DPadUp/Down/Left/Right RB LT RT Start Back L3 R3

没有 LB！LT 是左扳机（长按呼出径向菜单），不是 LB。
曾错误地写成 lb -> LT 并试图用它映射冲刺。
```

---

## 九、相关文档

| 文档 | 关系 |
|---|---|
| `SESSION_2026_12_09.md` | 今日实测汇总（飞行/伤害/魔力值/惯性） |
| `MAGIC_HP.md` | 魔力值协议与摔死判据 |
| `AUDIT_PLAYBACK.md` 第 22/23 节 | WeGame 层原始逆向记录 |
| `INPUT_SYSTEM.md` | IMC 层原始逆向记录（第零节已指向本文） |
| `WEGAME_PAD_MAPPING.md` | 旧快照，已被本文取代 |
| `PREVENT_FALL.md` | 防摔死的策略与体力预算 |