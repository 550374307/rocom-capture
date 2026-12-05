> ⚠️ **本文档部分内容已过时（2026-12-06）**
>
> 本文只讲游戏侧 IMC 映射（键盘→InputAction），**缺少 WeGame 层**（手柄→键盘）。
> 完整的两层映射见 `AUDIT_PLAYBACK.md` 第 22、23 节。
> 本文第 3 节「乘骑键随状态变化」仍然有效；第 2 节的手柄键位表述不含单击/长按区分。

# 游戏源码逆向：输入系统全解

> 2026-12-04 逆向产出。来源：`NRC/Content/Input/` 下的 UE Enhanced Input 资产。
>
> **对应代码**：`rkcctl/knowledge.py`（`InputAction` / `IMC` / `RideKeys` / `WeGamePad`）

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

| 场景 | IMC | 键 | Trigger |
|---|---|---|---|
| **陆地** | `IMC_PlayerAbilityNormal` | **R** | **Released**（松开才触发） |
| **水中** | `IMC_PlayerAbilityWater` | **E** | Pressed |
| **空中** | `IMC_PlayerAbilityAir` | **E** | Pressed |
| **攀爬** | `IMC_PlayerAbilityClimb` | **E** | Pressed |

**推论**：
1. 在水里按 `R`（=WeGame `y`）**无效**，要按 `E`（=WeGame `dpad_right`）
2. 陆地骑乘是 **Released** 触发，短按可能因为按住时间不足而失效
3. **正确做法**：`RideKeys.key_for(move_mode)` 按状态选键

### 收起坐骑（`IA_AbilitySlotOffPet`）

只在 `IMC_PlayerAbilityOnPet` 里绑定 **R**（Pressed）——**骑乘中再按 R 就是收起**。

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
