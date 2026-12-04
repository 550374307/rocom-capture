# 无后摇丢球：机制反编译还原

> 2026-12-04。**从客户端 Lua 反编译还原的真实机制**，不是猜测。
> 源文件：`BP_FastThrowBall_C.luac`、`BP_ThrowBallBase_C.luac`、`ScenePlayerThrowBuff.luac`

---

## 一、核心发现：`isFast` 决定是否等动画

### `ScenePlayerThrowBuff:OnModeChange()`（关键）

```lua
local isFast = ThrowInfo.isFast
self.isFast = false
if isFast then
  self.isFast = true
end
...
if self.isFast then
  self:EndThrow(true)      -- ★ 立即结算，不等动画播完
end
```

**`isFast=true` 时投掷立即结束**，不走「瞄准→抬臂→投出→收回」的完整动画。
这是「无后摇」的服务端/客户端层面开关。

### `BP_ThrowBallBase_C:Start()` 的强制打断

```lua
self.caster:GetAnimComponent():GetAnimInstance():SetRootMotionMode(RootMotionFromMontagesOnly)
self.caster:GetAnimComponent():GetAnimInstance():StopAllMontage(0.1)   -- ★ 0.1s 内停掉所有动画
self:Finish()                                                          -- ★ 不等 montage 结束
```

投掷技能**在任何动画播完之前就 `Finish()`**，动画由 `ThrowBuff` 接管。

---

## 二、跑动丢球 vs 静止丢球（决定能否连丢）

`BP_FastThrowBall_C:Start()`：

```lua
local speed = pawn.CharacterMovement.Velocity:Size2D()
self.IsRunThrow = speed > 0
if not self.IsRunThrow then
  self.caster.inputComponent:SetInputEnable(self, false)   -- ★ 只有静止丢球才**锁输入**
end
```

**这是最关键的机制**：

| 状态 | `IsRunThrow` | 输入锁定 | 能否连丢 |
|---|---|---|---|
| **移动中** | true | **不锁** | **可以连续丢** |
| 静止 | false | **锁输入** | 必须等前摇动画 |

**所以「无后摇丢球」的第一要义：丢球时必须处于移动状态。**

---

## 三、`ThrowBuff` 是唯一的状态锁

```lua
-- BP_ThrowBallBase_C:Start()
if buffComp:HasBuff("ThrowBuff") then
  Base.Finish(self)
  return                 -- ★ 有 buff 就直接返回，不重复投掷
end

-- CanCastAbility()
if buffComp:HasBuff("ThrowBuff") then
  return AbilityErrorCode.ABILITY_IS_CASTING
end
```

**连丢的真正限制是 `ThrowBuff` 何时被移除**，而不是动画时长。
要连丢，必须让 buff 尽快结束 —— 这就是「用技能取消」的着力点。

---

## 四、`EndThrow` 用能力组移除状态

```lua
function ScenePlayerThrowBuff:EndThrow(Success)
  if self.inThrow then return end      -- 幂等保护
  ...
  -- 同步给服务器
  self.owner.statusComponent:RefreshStatus(WPST_AIMTHROWING, 1, REFRESH, customParams)
  -- ★ 用 END_THROW 能力的配置移除一批状态
  local endThrowHelper = AbilityHelperManager.GetHelper(AbilityID.END_THROW)
  for _, v in pairs(endThrowHelper.config.remove_status) do
    statusComponent:RemoveStatus(v, WPST_OPCODE_REMOVE, 1, Success)
  end
end
```

`END_THROW` 是一个**能力**，它的 `config.remove_status` 列出了要清掉的状态。
这就是官方设计的「取消后摇」通道 —— 用能力配置批量移除状态，
比等动画自然结束快得多。

---

## 五、社区描述的机制印证

TapTap 帖子（浇水后摇，同构）：

> 「取消浇水后摇方法：在点击浇水的同时**扔精灵球**，用**扔球动作顶掉浇水后摇**。
> 精灵会因释放空间问题，释放失败不影响下次操作。」

**这与代码完全吻合**：投掷会 `StopAllMontage(0.1)` + `ChangeThrowAnim(0)`，
**用投掷动画覆盖掉当前动作的动画**，从而顶掉后摇。

B 站标题也印证了这套机制存在：
- 「一个视频教会你洛克王国世界取消后摇丢球」
- 「无后摇丢球」
- 「1秒4球教学 空中超级无后摇球」
- 「一键无后摇丢球，8分钟速刷异色」

**「1秒4球」= 250ms 一个**，这给出了连丢节奏的目标值。

---

## 六、推断出的操作手法（待真机验证）

综合代码与社区描述，可操作的手法有三类：

### 手法 A：移动丢球（最稳，代码层面确定有效）

```
按住前进 → 连续按丢球键
```

**依据**：`IsRunThrow = speed > 0` → 不锁输入。这是代码里的硬逻辑，
只要角色在动，丢球就不会锁输入。

### 手法 B：丢球 + 技能交替（社区常用）

```
丢球 → 立刻按坐骑技能 → 再丢球
```

**依据**：技能施放会触发 `OnModeChange` / 状态切换，
可能提前结束 `ThrowBuff`。**具体哪个技能最有效需要实测。**

### 手法 C：空中丢球（1秒4球的关键）

```
跳跃/二段跳 → 空中连丢
```

**依据**：B 站标题「空中超级无后摇球」。
空中没有地面移动的输入限制，且 `CharacterMovement.Velocity` 非零，
`IsRunThrow=true` 不会锁输入。

---

## 七、投掷物物理参数（可用于预判落点）

`BALL_ACT`（`solid_ball_act` 指向它）：

```json
{"id": 100001, "Strength": 3600, "Gravity": 1400,
 "projectile_friction": 0.6, "beyond_fly_distance": 1500,
 "fly_growth_coefficient": 100, "fly_growth_max": 150000,
 "ball_catch_speed_min": 100, "sneak_modify": 150000}
```

| 字段 | 值 | 含义 |
|---|---|---|
| `Strength` | 3600 | 初速 |
| `Gravity` | 1400 | 重力（比角色 980 更重，球下落快）|
| `beyond_fly_distance` | 1500 | 超过此距离开始衰减 |
| `fly_growth_coefficient` | 100 | 距离增长的系数 |
| `ball_catch_speed_min` | 100 | 低于此速度不算命中 |

**可以用这些参数预判抛物线落点**，配合 `DrawDebugTrajectory` 的逻辑
（`PredictProjectilePath_ByTraceChannel`）做自动瞄准。

---

## 八、待真机验证清单（已记录，等一次开机）

| # | 项目 | 怎么测 | 预期 |
|---|---|---|---|
| 1 | 大世界丢球是哪个键 | 手柄逐个试 | 未知 |
| 2 | 移动中丢球是否真不锁输入 | 按住前进连按丢球 5 次 | 5 次都成功 |
| 3 | 静止丢球是否锁输入 | 站定连按丢球 5 次 | 只能成功 1-2 次 |
| 4 | 最快连丢间隔 | 计时连丢 10 次 | 目标 250ms（1秒4球）|
| 5 | 哪个技能能最快结束 ThrowBuff | 丢球后立刻按各技能 | 找到最短间隔 |
| 6 | 空中丢球是否可连 | 跳跃中连按 | 可连 |
| 7 | 骑乘丢球与步行丢球差异 | 两种状态各测 | 骑乘可能更快 |
| 8 | 丢球是否需要瞄准 | 背对目标丢球 | 可能自动索敌 |

**测法**：用 `ROCOM_DUMP_OPS` 抓 `WPST_AIMTHROWING` 状态的 Refresh/Remove 包，
从时间戳直接量出每次投掷的真实间隔 —— 比肉眼看动画准得多。

建议抓的 opcode：
- `0x0133`（移动，判断 IsRunThrow）
- 投掷状态同步包（需先 dump 全部 opcode 找出对应 id）

---

## 九、实现计划（等标定后）

```python
# rkcctl/fast_throw.py（待真机标定后实现）
class FastThrower:
    def throw_burst(self, n=4, interval_ms=250):
        # 前提：角色必须处于移动状态（IsRunThrow=true）
        self.hold_forward(True)
        for i in range(n):
            self.press(THROW_KEY, 60)
            self.sleep(interval_ms / 1000)
        self.hold_forward(False)
```

关键参数 `interval_ms` 与 `THROW_KEY` **必须真机标定**，不能猜。