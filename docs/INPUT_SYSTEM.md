> ⚠️ **本文档部分内容已过时（2026-12-06）**
>
> 本文只讲游戏侧 IMC 映射（键盘→InputAction），**缺少 WeGame 层**（手柄→键盘）。
> 完整的两层映射见 `AUDIT_PLAYBACK.md` 第 22、23 节。
>
> **→ 按键权威文档已搬到 `GAME_KEYMAPPING.md`。**
> 本文保留作为 IMC 层逆向原始记录，与实测冲突时以 `GAME_KEYMAPPING.md` 为准。
>
> **2026-12-09 重要修正**：第二、三节里「水中骑乘 = E」「收起坐骑 = R」是**错的**。
> 已按用户实际操作重写第二节。见下方「实测校正」部分。

# 游戏源码逆向：输入系统全解

> 2026-12-04 逆向产出。来源：`NRC/Content/Input/` 下的 UE Enhanced Input 资产。
> 2026-12-09 按用户实际操着重写骑乘/攀爬/飞行部分。
>
> **对应代码**：`rkcctl/knowledge.py`（`InputAction` / `IMC` / `RideKeys` / `WeGamePad`）
> `scripts/rkc_auto/nav/ride.py`（`ride_key` / `plan_action` / `RideState`）

---

## 零、按键语义权威表（2026-12-09 用户实测校正）

> **这是本文最重要的一节。** 逆向出的 IMC 绑定与实际操作不符, 以本节为准。
> 所有条目均由用户实际操作确认 + dump 数据验证。

### 0.1 核心原则: 按键是数字信号, 没有力度差异

**原生是键鼠控制, 手柄只是映射层。**

所以:
- 不存在「满按 / 轻按」—— 一次按键就是一次固定脉冲
- 单次飞行脉冲固定 **1416cm**(实测 17 个样本, 变异系数 4.22%)
- 早期把脉冲高度的差异(159~2709)解释成「按得轻重」是**错的**, 那是采样混叠

### 0.2 键位全表

| 键 | 作用 | 关键约束 |
|----|------|---------|
| **R** | 乘骑（陆地 / 水中） | **只能上, 不能下** —— 乘骑中按 R **无效** |
| **X** | 取消乘坐 / 取消攀爬 | **唯一的「下来」键** |
| **空格** | 起跳 / 起飞 / 维持飞行 / 缓慢下落 / 攀爬跳跃 | **含义随状态变化**, 见 0.3 |
| **W** | 前进; 靠近墙自动攀爬; 攀爬中继续向上 | 攀爬**没有专用键** |
| **坐骑技能键** | 二段跳精灵的起跳 | 有二段跳就没有空格起跳 |

### 0.3 空格是「状态键」, 不是「召唤键」

**同一个空格在不同状态下含义完全不同**:

| 当前状态 | 空格的作用 |
|---------|-----------|
| 地面骑乘中 | **起跳** |
| 空中（还没切飞行精灵） | **切换乘坐飞行精灵起飞** |
| 空中（已飞） | **维持高度**（每按一次补一次向上力）/ 缓慢下落 |
| 攀爬中 | **跳跃攀爬一段距离**（更快, 额外扣体力） |

所以这不是「键位映射」, 是**状态机**。写死一个映射必然有一半场景失效。

### 0.4 完整操作链（用户原话整理）

**陆地 → 空中**
```
按空格起跳
  * 部分精灵拥有二段跳技能, 就没有空格起跳的能力, 改用坐骑技能键起跳
到空中后**再按一次空格** -> 自动切换乘坐飞行精灵起飞
之后**每隔几秒按空格** -> 触发飞行提供限时向上的力, 维持飞行
```

**水中乘骑 → 空中**
```
按空格起跳到空中
再按一次空格 -> 切飞行精灵起飞
之后同样每隔几秒按空格维持
```

**空中 → 陆地**
```
飞行状态下按空格     -> 缓慢下落
快速落地: 按 X 取消乘坐
快速下落技巧: X 取消 -> 快落地时按 R 或空格重新乘骑, 交替按可快速下落
极端做法: X 取消快速下落, 快落地时 R/空格 乘骑飞行精灵
  **该操作没操作好容易摔死**
```

### 0.5 攀爬（没有专用按键）

| 操作 | 效果 |
|------|------|
| 靠近墙面**按 W 前进** | 自动攀爬 |
| 攀爬中按 **W** | 继续向上 |
| 攀爬中按 **X** | 取消攀爬 |
| 攀爬中按 **空格** | 跳跃攀爬一段距离（更快, 额外扣体力） |

两条硬约束:
- 攀爬**持续消耗体力**
- **乘坐精灵时无法触发攀爬**

### 0.6 乘骑的两条否定结论（容易搞错）

| 错误说法 | 实际 |
|---------|------|
| 「水中骑乘按 E」 | ❌ **水中也是按 R** |
| 「骑乘中再按 R 就是收起」 | ❌ **按 R 无效, 收起只能按 X** |
| 「攀爬有专用键 E」 | ❌ **无专用键, 靠 W 自动触发** |

这三条来自旧版逆向（IMC 绑定表）, 与实操不符, 已废弃。

---
## 一、游戏输入系统的三层结构

```
物理手柄/键盘
   ↓  WeGame 映射（mapping_full.txt）
键盘按键（R / F / Space / M ...）
   ↓  UE Enhanced Input：IMC（场景映射上下文）
InputAction（IA_AbilitySlotOnPet 等）
   ↓  游戏逻辑
实际动作（召唤坐骑 / 交互 / 打开地图）
```

**关键**：中间有**两层**映射，任一层错都无效。

- 第一层（WeGame）：手柄键 → 键盘键
- 第二层（IMC）：键盘键 → InputAction，**且按场景切换**

---

## 二、核心发现：同一个动作在不同场景绑不同键

这是之前一直踩坑的根源。

### 骑乘（`IA_AbilitySlotOnPet`）

| 场景 | IMC | 逆向标签的键 | **实测正确的键** |
|---|---|---|---|
| **陆地** | `IMC_PlayerAbilityNormal` | R (Released) | **R** ✅ |
| **水中** | `IMC_PlayerAbilityWater` | E (Pressed) | **R** ⚠️ 实测 |
| **空中** | `IMC_PlayerAbilityAir` | E (Pressed) | 不能召唤 |
| **攀爬** | `IMC_PlayerAbilityClimb` | E (Pressed) | 不能召唤（且乘坐时无法攀爬）|

**⚠️ 实测修正（2026-12-09 用户确认）**:

- **水中也是按 R**, 不是 E。旧的 IMC 表读出来的 `E` 与实际不符。
- **空中无法召唤坐骑** —— 见 `PREVENT_FALL.md`（高空不能召唤, 必须在地面预骑）。
- 陆地是 `Released` 触发, 需按住约 120ms 才稳。

**正确做法**：`ride_key(move_mode)` 按状态选键（代码已实现）。

### 收起坐骑（`IA_AbilitySlotOffPet`）

逆向显示绑定 **R**（Pressed），但**实测乘骑中按 R 无效**。

**真正的收起键是 X**（`IA_CanelRideAbility` / `IA_AbilitySlotUnHand`）。
这是本项目踩过最久的坑之一 —— 逆向表与实操不符时, 以实操为准。

---

## 三、各场景完整键位

### 陆地大世界（IMC_PlayerAbilityNormal，15 条）

| 动作 | IA | 键 | Trigger |
|---|---|---|---|
| 跳跃 | `IA_AbilitySlotJump` | SpaceBar | Pressed |
| **骑乘** | `IA_AbilitySlotOnPet` | **R** | **Released** |
| 蹲下 | `IA_AbilitySlotCrouch` | C | Pressed |
| 种子 | `IA_AbilitySlotSeedStart` | C | Pressed |
| 冲刺 | `IA_PlayerDashStart_Normal` | LeftShift / RightMouseButton | Pressed |
| 走/跑切换 | `IA_ChangeWalkRun` | LeftControl | **DoubleClick** |
| 放手 | `IA_AbilitySlotUnHand` | X | Released |
| 牵手 | `IA_AbilitySlotHandHold` | NumPadOne | Pressed |
| 感知 | `IA_AbilitySlotPerceptionStart` | R | Pressed |

### 骑乘中（IMC_PlayerAbilityOnPet，19 条）

| 动作 | IA | 键 |
|---|---|---|
| **收起坐骑** | `IA_AbilitySlotOffPet` | **R** |
| 取消骑乘能力 | `IA_CanelRideAbility` | X |
| 坐骑技能 | `IA_PetRiddingSkillStart_OnPet` | LeftShift / RightMouseButton |
| 坐骑技能（空格） | `IA_AbilitySlotShortCut` | SpaceBar |
| 二段主技能 | `IA_AbilitySlot_SecondMainStart` | SpaceBar |
| 收起临时宠物 | `IA_OffTempPet_OnPet` | X |

### 地图（IMC_MapUI，16 条）

| 动作 | IA | 键 |
|---|---|---|
| 关闭 | `IA_CloseMapUI` | Escape |
| 快速关闭 | `IA_CloseMapQuick` | M |
| 放大/缩小 | `IA_MapScaleUp/Down` | 滚轮 |
| **虚拟光标确认** | `IA_VirtualCursorConfirm` | **Gamepad_FaceButton_Bottom（A 键）** |
| 虚拟光标移动 | `IA_VirtualCursorMoveForward/Right` | Gamepad_LeftY / LeftX |
| 地图平移 | `IA_MapMoveUp/Down/Left/Right` | 方向键 |

**这是传送选点的关键**：地图用**虚拟光标**，左摇杆移动光标，A 键确认。

### 战斗（IMC_Battle，39 条）

| 动作 | IA | 键 |
|---|---|---|
| **技能** | `IA_BattleSkillStart` | **R** |
| **捕捉** | `IA_BattleCatchStart` | **W** |
| **背包** | `IA_BattleBagStart` | **Q** |
| **换宠** | `IA_BattleChangeStart` | **E** |
| **逃跑** | `IA_BattleRunAwayStart` | **Escape** |
| 更多 | `IA_BattleMoreStart` | X |
| 战报 | `IA_BattleRecord` | Tab |
| 道具 1-6 | `IA_BattleSelectItemStart_1..6` | One..Six |

### 主界面（IMC_MainUIDefault，84 条）

| 动作 | 键 |
|---|---|
| 打开地图 | M |
| 打开背包 | B |
| 打开精灵 | P |
| 打开任务 | J |
| 打开图鉴 | F4 |
| 打开好友 | O |
| 打开攻略 | H |
| 打开魔法手册 | F3 |
| 打开活动 | F2 |
| 打开菜单 | Escape |
| 选精灵 1-5 | One..Five |
| **交互/采集** | **F**（`IA_InteractionStart`） |
| **切换交互目标** | **滚轮上下** |

### 移动（IMC_PlayerControll）

| 动作 | 键 |
|---|---|
| 前后左右 | W / S / A / D |
| 显示光标 | LeftAlt |
| 摇杆移动 | Gamepad_Left2D |
| 摇杆视角 | Gamepad_Right2D |
| 弹出 | Gamepad_LeftThumbstick |

### 对话（IMC_Dialogue）

| 动作 | 键 |
|---|---|
| 下一句 | SpaceBar |
| 选项 1-6 | One..Six |
| 退出 | Escape |

---

## 四、与 WeGame 映射的对接

| 游戏动作 | IA | 游戏键 | WeGame 手柄键 | 虚拟手柄键 |
|---|---|---|---|---|
| 跳跃 | `IA_AbilitySlotJump` | Space | South | `a` |
| **交互/采集** | `IA_InteractionStart` | **F** | **West** | **`x`** |
| **陆地骑乘** | `IA_AbilitySlotOnPet` | **R** | **North** | **`y`** |
| **水中骑乘** | `IA_AbilitySlotOnPet` | **E** | **DPadRight** | **`right`** |
| 打开地图 | `IA_OpenMapUI` | M | Start | `start` |
| 取消 | `IA_CloseUI` | Escape | Back | `back` |
| 蹲/种子 | `IA_AbilitySlotCrouch` | C | R3 | `rthumb` |
| 切换精灵 | `IA_SelectPetStart_N` | 1-5 | DPadUp/Down | `up`/`down` |

---

## 五、查证方法（下次照这个走）

1. **InputAction 清单** → `Input/IA_Lib.json`（409 个）
2. **场景映射清单** → `Input/IMC_Lib.json`（115 个）
3. **具体键位** → `Input/Mappings/IMC_<场景>.json`
   - 读 `Properties.Mappings[]`，每条含 `Action` / `Key.KeyName` / `Triggers`
4. **Trigger 类型含义**：
   - `InputTriggerPressed` —— 按下触发
   - `InputTriggerReleased` —— **松开触发**（容易漏）
   - `InputTriggerDoubleClick` —— 双击触发
5. **配置表** → `ScriptC/Data/Bin/BinDataCompressed/*.json`（910 个）
   - 注意 `GUIDE_CONF` 是 3D 引导箭头，**不是**教学手册

---

## 六、仍未验证

| 项 | 现状 | 下一步 |
|---|---|---|
| 骑乘实际效果 | 键位已逆向（陆地 R/Released，水空攀 E/Pressed） | 虚拟手柄 8765 恢复后实测 |
| 传送选点 | 开地图已通，虚拟光标机制已逆向 | 校准 u/v → 屏幕像素 |
| 采集实际效果 | 键位已确认（F + 滚轮） | 陆地采集点实测背包变化 |
| 二连跳 | `DoubleJumpCD` 未标定 | 实测跳跃间隔 |
