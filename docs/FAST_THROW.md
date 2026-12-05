# 无后摇丢球：机制还原与手柄实现

> 2026-12-04 反编译还原机制，2026-12-06 手柄实测标定。
> **知识本体在 `rkcctl/knowledge.py` 的 `Throw` 类，本文是它的说明书。**

---

## 一、一句话结论

丢球后必须用**坐骑技能键（手柄 B = 鼠标右键）在球离手后打断动画**，
否则 `ThrowBuff` 要等约 1 秒才自然消失，期间连发的请求全被丢弃。

实测最优：**周期 390ms，约 2.6 发/秒**。

---

## 二、键位（大世界）

| 动作 | 手柄 | 转换后 | 游戏 IA |
|---|---|---|---|
| 丢球 | RT | LButton | 投掷 |
| 打断动画 | B | RButton（= RightMouseButton = LeftShift）| 骑乘时 `IA_PetRiddingSkillStart_OnPet` |
| 选中球 | DPadRight | E | — |

来源：`docs/AUDIT_PLAYBACK.md` 23.4 大世界完整映射表，以及
`rail_files/rail_gamepad_config/<wegame_id>/Xbox/config.toml`。

**注意大世界 RT 是 `RegularPress -> LButton`，没有 turbo。**
turbo 80ms 只在地图场景（`LT/RT` 长按 → `WheelUp/WheelDown`），与丢球无关。

---

## 三、为什么必须按 B：`ThrowBuff` 是唯一的状态锁

`BP_ThrowBallBase_C:Start()` 开头：

```lua
local buffComp = self.caster.buffComponent
if buffComp:HasBuff("ThrowBuff") then
  Base.Finish(self)
  return          -- ★ 直接 return，连 0x0200 都不发
end
```

而 `ScenePlayerThrowBuff:OnModeChange()` 只在 `isFast` 时才提前结束：

```lua
if self.isFast then
  self:EndThrow(true)
end
```

`isFast=false` 时 buff 只能等动画自然播完。实测 `BEGIN -> END` 间隔：

    BEGIN+0  END+365 ms      <- 第一发（快路径）
    BEGIN+0  END+1091 ms     <- 后续各发 1000~1160ms

**这就是不带 B 时每两发只能成功一发的原因。**
B 在球离手后按下，打乱当前动作，使 buff 提前失效。

### 不带 B 的实测对照（6 发连投）

    周期 600ms  =>  3/6   ← 每隔一发被挡
    周期 450ms  =>  3/6
    周期 400ms  =>  3/6

---

## 四、B 的时机：球离手是关键分界

实测（RT 按住 h -> 等 d -> B 25ms，看该发是否被接受）：

| hold | 结果 |
|---|---|
| 120ms（任意 delay） | ✗ 全被取消 |
| 160ms + delay≥120ms | ✓ |
| 175ms + delay≥120ms | ✓ |

**球离手约在 RT 按下后 160~175ms。**
- 离手**前**按 B → 整发投掷被取消，连 `0x0200` 都不产生
- 离手**后**按 B → 打断后摇，可以立即下一发

---

## 五、最终参数（2026-12-06 实测）

```python
HOLD_MS   = 175    # RT 按住（须 >=160）
GAP_MS    = 140    # RT 松手后到 B（实测 140~150 最稳）
DASH_MS   = 25     # B 按住
CYCLE_MS  = 390    # 两次 RT 起点间隔
MIN_CYCLE = 380    # 硬下限
```

实测周期中位 372ms，约 **2.6 发/秒**。

### 周期对照

| 周期 | 结果 |
|---|---|
| 390ms | 8/8 三轮（最优） |
| 370ms | 6/8 ~ 8/8（波动） |
| 340ms | 6/8 |
| 320ms | 2/8 ~ 6/8（不可用） |

**390ms 是稳定最优点，但不是 100%**——手柄转换层（XInput → WeGame → 键盘）
有抖动，比不上真实鼠标宏的精度。

---

## 六、踩过的两个大坑

### 坑 1：用 `grep` 数 dump 文件判成功率

`/tmp/*.dump` 是**异步追加写**的，有延迟和丢失。同一轮实测对比：

    /api/debug/opcodes   BEGIN +9/10   ✓
    grep -c dump         +0            ✗

曾据此误判「B 键无效」「END 恒为 0」「600ms 以下全灭」，全部不成立。
**判据必须用 `GET /api/debug/opcodes` 的 `0x0200` c2s 计数。**

### 坑 2：SendInput 鼠标注入无效

试过 `SendInput` / `mouse_event` 发真实鼠标事件（想复刻鼠标宏）：

    A) 鼠标左键点击 200ms:  0x0200 +0    ✗
    B) 手柄 RT 80ms:        0x0200 +1    ✓

同时在 `ClientToScreen` 设光标到 (656,867) 后，`GetCursorPos` 读回 (655,918)——
游戏每帧强制锁光标（`ClipCursor` 返回窗口区域）。
**合成鼠标事件被游戏屏蔽，手柄是唯一可行通道。**

---

## 七、协议时序（供抓包核对）

每发固定 4 个包：

    c2s 0x0200  BEGIN_THROW_REQ  len=40   {throw_type,gid,throw_id,item_conf_id,...}
    s2c 0x0201  BEGIN_THROW_RSP  len=22   ret_code=0
    c2s 0x0202  END_THROW_REQ    len=88   含落点/目标参数
    s2c 0x0203  END_THROW_RSP    len=22

- `throw_id` 从 544 起单调递增，连续无缺号 = 每发都成功
- `item_conf_id` = 球种。实测 100274 = 调温球（`BAG_ITEM_CONF`）
- 没实际捕获时不会出现 `0x0206 PROCESS_THROW_REQ`

选球包（手柄 DPadRight → E）：

    c2s 0x0204  ZONE_CHANGE_SELECTED_THROW_ITEM_REQ  len=24
        field1 { field1=2, field2=100274 }   选中物品
        field2 = 37                          剩余数量

---

## 八、使用方法

```python
from rkcctl.pad_throw import PadThrower

pt = PadThrower(account="UID:436266821")
pt.burst(8)          # 自动选球 -> 连丢 8 球 -> 用 API 计数检测丢包
```

返回 `{sent, accepted, dropped, cycles}`。有丢弃时自动告警，
提示检查 `GAP_MS` 或 `CYCLE_MS`。

命令行测试：

```bash
python -m rkcctl.pad_throw 8
```

---

---

## 九、与其他文档的关系

| 文档 | 内容 |
|---|---|
| `AUDIT_PLAYBACK.md` 23.4 | 手柄映射权威表（本文键位的来源） |
| `GAME_MECHANICS.md` | 移动速度/体力，判断球的有效距离 |
| `CALIBRATION_TODO.md` | C 组「快速丢球」项目，本文完成后可划掉 |

本文取代 `FAST_THROW.md` 旧版的「六、推断出的操作手法（待验证）」
与「八、待真机验证清单」——那些已全部实测完成。

## 十、与 pad_guard 的关系：大世界 RT 为什么能用了

`rkcctl/pad_guard.py` 原本有一条硬规则：

```python
TRIGGER_ALLOWED_SCENES = {"map"}     # 扳机只允许地图场景
DANGEROUS_IN_WORLD = {"lt", "rt"}     # 大世界禁用
```

它来自 2026-12-05 的事故：测试传送时误在大世界连按 RT，导致角色连续丢球。
但**大世界的 RT 功能就是投掷**（`RT | RegularPress | LButton`），
快速丢球必须用它，一刀切禁掉会让功能无法实现。

### 改法：显式授权

```python
def guard_trigger(flow, side, scene=None, allow_throw=False):
    if side not in DANGEROUS_IN_WORLD:
        return True
    # 丢球授权：只放行 RT（LButton=投掷）
    if allow_throw and side == "rt":
        return True
    ...
```

| 场景 | 参数 | 行为 |
|---|---|---|
| 大世界 RT | 默认 | 拒绝（防止传送/地图流程误按） |
| 大世界 RT | `allow_throw=True` | **放行**（丢球） |
| 大世界 LT | 任意 | 始终拒绝（LT = 轮盘菜单，会误开菜单） |
| 地图 RT/LT | 默认 | 放行 |

`rkcctl/pad_throw.py` 的 `_one_throw()` 每次丢球前调 `_guard_throw()`，
走这条授权通道 —— 两套逻辑统一，不再一个绕过另一个。

**注意 `D:\Portable
kc_ctl` 不是 git 仓库**，工具库改动不进本仓库版本控制，
所以这里的规则变更以本节文字为准。
