> ⚠️ **已被 `GAME_KEYMAPPING.md` 取代（2026-12-09）。**
> 本文仅作为 2026-11 快照的历史记录保留。查按键请用 `GAME_KEYMAPPING.md`。
>
> ⚠️ **本文档基于 2026-11 的旧快照 `mapping_full.txt`，已过时（2026-12-06）**
>
> 缺失两个关键信息：
> 1. `ChordedPress` 的修饰键是 **LB**（不是长按前导键）
> 2. 地图缩放 `LongPress` 带 **turbo 80ms**（长按连续触发，不是单次）
>
> 另有实际生效的 `config.toml` 可查（见下）。
> **以 `AUDIT_PLAYBACK.md` 第 23 节为准。**

# WeGame 手柄映射：按场景结构化

> 从 `D:/Portable/wegame-pad-analysis/mapping_full.txt` 整理，便于检索。
> 原始文件 233 行，10 个场景映射 / 13 个场景 ID。

## 一、场景清单（13 个）

| id | 名称 | 说明 |
|---|---|---|
| 0 | `BigWorld` | 大世界 |
| 1 | `BigWorldHome` | 家园室内 |
| 2 | `Photo` | 拍照 |
| 3 | `PhotoBigWorld` | 拍照-大世界 |
| 4 | `RPAction` | 互动轮盘 |
| 5 | `Map` | 地图 |
| 6 | `HomeDecoration` | 家具装修 |
| 7-10 | `BattleSkill` / `BattleChange` / `BattleCapture` / `BattleBackpack` | 战斗四态 |
| 11 | `Dialogue` | 剧情对话 |
| 12 | `PureMouse` | 纯鼠标 |

**注意**：场景 ID 13 个，但映射只有 10 段 —— 战斗四态共用一段映射。

## 二、摇杆模式总表（最重要的速查）

| 场景 | left_stick | right_stick |
|---|---|---|
| 大世界 | **WASD** | **Mouse** (sens=0.2) |
| 家园室内 | WASD | Mouse (0.2) |
| 拍照 | WASD | Mouse (0.2) |
| 拍照-大世界 | WASD | Mouse (0.2) |
| 互动轮盘 | WASD | Mouse (0.2) |
| **地图** | **Mouse (0.2)** | **Arrows** |
| 家具装修 | **Mouse (0.2)** | **Scroll** (sens=0.05, drive=y) |
| 战斗 | **Mouse (0.2)** | **Scroll** (sens=0.1, drive=y) |
| 剧情对话 | Mouse (0.2) | Scroll (0.05, drive=y) |
| 纯鼠标 | Mouse (0.2) | Scroll (0.01, drive=y) |

**四种摇杆模式**：

- `WASD` —— 直接映射为 W/A/S/D 键盘键（角色移动）
- `Mouse` —— 映射为鼠标移动（光标）
- `Arrows` —— 映射为方向键（UI 导航 / 地图平移）
- `Scroll` —— 映射为滚轮（`drive=y` 表示用 Y 轴驱动）

**关键洞察**：

> **同一根左摇杆，在 5 个场景是 WASD（走角色），在 5 个场景是 Mouse（移光标）。**
>
> 这解释了为什么「大世界能走路，进地图后推摇杆角色不动、只动光标」。

## 三、逐个场景映射

### 3.1 大世界 `BigWorld`

```
South      -> Space              跳跃
East       -> RButton            右键
West       -> F / WheelDown(长按) 采集/交互
North      -> R / X(长按)         骑乘
DPadUp     -> cycle_prev          切换精灵上一只
DPadDown   -> cycle_next          切换精灵下一只
DPadLeft   -> Q
DPadRight  -> E
RB         -> V
LT         -> radial_menu(长按)   大世界菜单轮盘
RT         -> LButton            左键
Start      -> M / Tab(长按)       地图
Back       -> Escape             返回
L3         -> G
R3         -> C                  蹲/种子
West       -> F9(ChordedPress)   组合键
North      -> F10(ChordedPress)
South      -> F11(ChordedPress)
East       -> F12(ChordedPress)
```

`left_stick: WASD` `right_stick: Mouse (0.2)`

**注意**：`West/North/South/East` 各有两条映射 —— 普通映射 + `ChordedPress`（组合键）。
组合键大概率和某个修饰键同时按才触发。

### 3.2 地图 `Map`

```
South      -> LButton            点击
East       -> Escape             关地图
LT         -> WheelUp(长按)       滚轮上
RT         -> WheelDown(长按)     滚轮下
```

`left_stick: Mouse (0.2)` `right_stick: Arrows`

**只有 4 个按键**。无 Back 映射（关地图用 East/b）。

**实测确认**（2026-12-04）：
- 左摇杆移动鼠标光标（400ms 满幅 ≈ 520px，非线性）
- **右摇杆平移地图**（rx>0 内容左移/视口右看，ry>0 内容下移/视口上看）
- 平移速率：`rx` 约 0.5 px/ms，`ry` 约 0.375 px/ms

### 3.3 战斗 `BattleSkill/BattleChange/BattleCapture/BattleBackpack`

```
South      -> LButton
East       -> Escape             逃跑
West       -> Space
North      -> X
DPadUp     -> 1                  技能1
DPadDown   -> 3                  技能3
DPadLeft   -> 4                  技能4
DPadRight  -> 2                  技能2
LB         -> cycle_prev         切换战斗行为
RB         -> cycle_next
LT         -> 5
RT         -> 6
Start      -> Tab
Back       -> Enter
L3         -> T
R3         -> Z
```

`left_stick: Mouse (0.2)` `right_stick: Scroll (0.1)`

**注意**：技能键是 1/3/4/2 顺序（DPad 上/下/左/右），不是 1/2/3/4。

### 3.4 家园室内 `BigWorldHome`

同大世界，但只有 `East -> F12(ChordedPress)` 一条组合键（缺 West/North/South）。

### 3.5 拍照 `Photo`

```
South      -> Space
East       -> Escape
West       -> Enter
North      -> X(长按)
DPadUp/Down/Left/Right -> Up/Down/Left/Right   方向键
LB/RB      -> cycle_prev/next
LT/RT      -> WheelUp/WheelDown(长按)
Start      -> F3 / F2(长按)
Back       -> F1
L3         -> cycle_next
R3         -> C
```

`left_stick: WASD` `right_stick: Mouse (0.2)`

**注意**：这是唯一 `DPad` 映射为方向键而非数字键的场景。

### 3.6 拍照-大世界 `PhotoBigWorld`

```
South      -> Space
East       -> RButton / Escape(长按)    短按右键、长按Esc
West       -> F / WheelDown(长按)
North      -> R / X(长按)
DPad*      -> 同大世界
RT         -> LButton
Start      -> F3 / Tab(长按)
L3         -> cycle_next
R3         -> C
```

### 3.7 互动轮盘 `RPAction`

```
South      -> Space
East       -> Escape
West       -> Tab / WheelDown(长按)
North      -> R / X(长按)
DPad*      -> 同大世界
RB         -> V
RT         -> LButton
L3         -> G
R3         -> C
```

### 3.8 家具装修 `HomeDecoration`

```
South      -> LButton
East       -> Escape
North      -> Tab
DPadUp     -> W
DPadDown   -> S
DPadLeft   -> A
DPadRight  -> D
LB         -> Q
RB         -> E
LT/RT      -> WheelUp/WheelDown(长按)
```

`left_stick: Mouse (0.2)` `right_stick: Scroll (0.05)`

**注意**：这是唯一 `DPad` 映射为 WASD 的场景。

### 3.9 剧情对话 `Dialogue`

```
South      -> LButton
East       -> Escape
North      -> Tab
DPadUp     -> 1
DPadDown   -> 3
DPadLeft   -> 4
DPadRight  -> 2
LT         -> 5
RT         -> 6
```

`left_stick: Mouse (0.2)` `right_stick: Scroll (0.05)`

### 3.10 纯鼠标 `PureMouse`

```
South      -> LButton
East       -> Escape
```

`left_stick: Mouse (0.2)` `right_stick: Scroll (0.01)`

## 四、循环组（按一次切下一项）

| 组 | 项 |
|---|---|
| 切换精灵 | `1 2 3 4 5 6` |
| 切换战斗行为 | `Q W E R` |
| 切换拍照/大世界模式 | `T Y` |
| 相机模式 | `1 2 3` |

## 五、轮盘菜单（右摇杆推 + 长按 300ms）

| 大世界菜单 | 键 | 家园菜单 | 键 |
|---|---|---|---|
| 赛季 | F1 | 家具图鉴 | F7 |
| 活动 | F2 | 摆放家具 | F8 |
| 手册 | F3 | 任务 | J |
| 图鉴 | F4 | 精灵 | P |
| 任务 | J | 背包 | B |
| 精灵 | P | 好友 | O |
| 拍照 | I | 拍照 | I |
| 时装 | K | 时装 | K |

触发器：`stick=right deadzone=0.4 hold=300ms`

## 六、后缀语义

| 后缀 | 含义 | 实现要点 |
|---|---|---|
| `(LongPress)` | 长按触发 | 需保持按压一段时间；可能有渐变要求 |
| `(ChordedPress)` | 组合键 | 需与其他键同按才触发 |
| `A / B` | 短按 A，长按 B | 时长区分 |

## 七、编程时必须注意的坑

1. **同一键在不同场景语义完全不同**
   - `South(a)`：大世界=跳跃，地图=左键，战斗=左键
   - `East(b)`：大世界=右键，地图=Esc，战斗=Esc
   - `West(x)`：大世界=采集F，战斗=空格

2. **左摇杆模式会切换**
   - 大世界 WASD（走角色）↔ 地图 Mouse（移光标）
   - 代码必须按当前场景选模式，不能硬编码

3. **地图场景没有 Back 映射**
   - 用 `back` 关地图无效，必须用 `East(b)`

4. **战斗技能键顺序是 1/3/4/2**
   - DPad 上/下/左/右 → 1/3/4/2，不是直觉的 1/2/3/4

5. **`(LongPress)` 的长按阈值未标定**
   - 实测 LT/RT 350ms 无效果，800/1500/2500ms 也未见缩放变化
   - 可能 WeGame 要求扳机值渐变（0→255 逐步），而瞬时 255 不满足
   - **待标定**