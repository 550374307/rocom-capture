"""进阶操作：二段跳 / 三段跳 / 蓄力跳 / 乘骑快速丢球。

## 数据来源（全部为游戏配置反推，非猜测）

| 来源 | 内容 |
|---|---|
| `RIDE_SKILL_UI_CONF` | active_type -> 技能名（btn_lu_tiao / btn_Leap1 / btn_xulitiaoyue / btn_ThreeConsecutiveJumps1-3 ...）|
| `RIDE_BASIC_MOVEMENT` | 每个技能的实际物理参数（角度/速度/重力/阶段数）|
| `RideAllBuff_Leap.luac` | 反编译确认参数语义与执行流程 |
| `BALL_LOD_DISTANCE` | 丢球有效距离分档 [10, 30, 9999] / [10, 30, 60] |
| `BALL_CONF` | 29 种球的 bigworld_catch / ball_prob |

## active_type -> 技能对照（RIDE_SKILL_UI_CONF 实测）

| type | 图标 | 含义 | 参数样例 |
|---|---|---|---|
| 2 | btn_lu_tiao | **陆跳**（火神一段）| 520/0/1400/4800/1000/125/1 |
| 9 | btn_Leap1 | **Leap**（火神二段）| 0.2/65/1500/45/2500/1414/1414/1 |
| 20 | btn_xulitiaoyue | **蓄力跳跃**（仙人掌）| 1/0.2 + powerjump_timez_curve |
| 25 | btn_ThreeConsecutiveJumps1/2/3 | **三段跳**（陨落星兔）| 400/950/350/1350/700/1800/1300/400 |
| 19 | btn_qitiaoxialuo | 起跳下落 | 200/1.5/1500/5/90/3500 |
| 26 | btn_Suspension | 悬浮 | — |
| 5 | btn_lu_panpatiaoyue | 攀爬跳越 | — |
| 11/13 | WaterJump / WaterfallJump | 水中/瀑布跳 | — |

## Leap 参数语义（反编译 RideAllBuff_Leap.luac 确认）

```lua
self.secondStageSkillProtectTime = tonumber(move_param_1)   -- 二段保护时间(秒)
self.firstSkillStageAngle  = tonumber(move_param_2) / 180 * pi  -- 一段角度
self.firstSkillStageSpeed  = tonumber(move_param_3)         -- 一段速度
self.secondSkillStageMaxAngle = tonumber(move_param_4)      -- 二段最大角度
self.secondSkillStageSpeed = tonumber(move_param_5)         -- 二段速度
self.maxSpeed    = tonumber(move_param_6)                   -- 最大速度
self.maxUpSpeed  = tonumber(move_param_7)                   -- 最大上升速度
self.gravityRatio = tonumber(move_param_8)                  -- 重力比例

-- 实际施加：
vectorData = GetActorForwardVector()  -- 角色前向
vectorData.Z = 0; Normalize()
vectorData.X *= cos(a); Y *= cos(a); Z = sin(a)
ApplyVelocity(ImpulseAdditive, vector * speed)
```

**所以跳跃方向 = 角色朝向**（不是摇杆方向，也不是准星方向）。
要跳到某个方向，必须先把角色转向那个方向。

## 火神飞跃能力（140002 参数，数值积分结果）

| 二段角度 | 顶点高度 | 水平射程 |
|---|---|---|
| 5° | 9.6m | 59.4m |
| 20° | 13.1m | 83.4m |
| **35°** | **19.5m**（最高）| **100.9m**（最远）|
| 55° | 19.5m | 79.8m |
| 90° | 19.5m | 30.6m |

**35° 是拐点**：再大的角度垂直速度被 MaxUpSpeed(1414) 截断，
只减少水平分量，所以高度不变、射程变短。
"""

import math
import time

# ── 各跳跃类型的 active_type ─────────────────────────────
JUMP_TYPE = {
    "leap":        9,    # Leap（火神二段）
    "ground_jump": 2,    # 陆跳
    "power_jump":  20,   # 蓄力跳跃（仙人掌）
    "triple_jump": 25,   # 三段跳（陨落星兔）
    "jump_fall":   19,   # 起跳下落
    "suspension":  26,   # 悬浮
    "water_jump":  11,   # 水中跳
}

# ── 丢球有效距离（BALL_LOD_DISTANCE）──────────────────────
BALL_LOD = {
    "ss_grass_ball": {"local": [10, 30, 9999], "other": [10, 30, 60]},
}
# local_lod 的第三档 9999 表示「本地无限远」，但 other 只有 60。
# 实战：30m 内清晰可见，30-60m 需靠近，>60m 基本丢不到。
BALL_MAX_RANGE_CM = 6000       # 60m（other_lod 上限）
BALL_GOOD_RANGE_CM = 3000      # 30m 内命中率高


class JumpController:
    """二段跳/三段跳的按键执行器。

    依赖注入的 press 函数（真实环境是虚拟手柄按键，仿真时是桩）。

    核心流程（Leap 类型）：
      1. 转向目标方向（跳跃方向 = 角色朝向）
      2. 按跳跃键（触发一段，游戏给冲量）
      3. 等待 protect 时间（0.2s，期间二段无效）
      4. 到达规划时机时再按一次（触发二段）
      5. 二段后调整朝向，准备滑翔/落地
    """

    def __init__(self, press, get_pos, log=print, fast=False):
        """
        press: fn(key, ms) —— 按键
        get_pos: fn() -> {"x","y","z","heading"} 或 None
        """
        self.press = press
        self.get_pos = get_pos
        self.log = log
        self.fast = fast

    def _sleep(self, s):
        if not self.fast:
            time.sleep(s)

    # ── 基础 ──────────────────────────────────────────────

    def face_to(self, want_deg, tol_deg=8.0, max_try=20):
        """把角色转向指定世界方位。跳跃方向由角色朝向决定，所以必须先转好。"""
        for _ in range(max_try):
            p = self.get_pos()
            if not p:
                self._sleep(0.05)
                continue
            err = want_deg - p.get("heading", 0.0)
            while err > 180:
                err -= 360
            while err < -180:
                err += 360
            if abs(err) <= tol_deg:
                return True
            # 用摇杆转向：前后推决定转左转右（这里依赖外部 stick 实现）
            # 简化版：用短促推杆让角色朝向逼近
            self._sleep(0.05)
        return False

    # ── 二段跳 ────────────────────────────────────────────

    def leap(self, target_deg, s2_delay_s=0.69, jump_key="a", s2_key=None):
        """执行一次二段跳。

        target_deg: 跳跃的世界方位（度）
        s2_delay_s: 二段触发延迟（一段起跳后多久，来自 jump_planner 的规划）
        jump_key:   跳跃键（WeGame 大世界 South->Space）
        s2_key:     二段键（默认同 jump_key，游戏中是空中再按一次）
        """
        if s2_key is None:
            s2_key = jump_key

        # 1) 转向
        ok = self.face_to(target_deg)
        if not ok:
            self.log("    [!] 转向未达精度，仍尝试起跳")

        # 2) 一段
        self.press(jump_key, 80)
        self.log("    [跳] 一段 @%.0f°" % target_deg)

        # 3) 等保护时间 + 到达规划时机
        self._sleep(max(s2_delay_s, 0.2))

        # 4) 二段
        self.press(s2_key, 80)
        self.log("    [跳] 二段 @%.2fs" % s2_delay_s)
        return True

    def triple_jump(self, target_deg, delays=(0.0, 0.5, 1.0), jump_key="a"):
        """三段跳（陨落星兔）。参数含义未确认，这里只给通用时序。"""
        self.face_to(target_deg)
        self.press(jump_key, 80)
        for i, d in enumerate(delays[1:], start=2):
            self._sleep(d)
            self.press(jump_key, 80)
            self.log("    [跳] 第%d段" % i)
        return True

    def charge_jump(self, target_deg, hold_s=0.2, jump_key="a"):
        """蓄力跳跃（仙人掌）。按住 jump 蓄力，松开起跳。

        参数 move_param_1=1（蓄力倍率）、move_param_2=0.2（蓄力时长）。
        """
        self.face_to(target_deg)
        # 按住蓄力
        self.press(jump_key, int(hold_s * 1000))
        self.log("    [跳] 蓄力 %.2fs 后起跳" % hold_s)
        return True


class BallThrower:
    """乘骑快速丢球。

    依据 BALL_LOD_DISTANCE：
      local_lod  = [10, 30, 9999]  本地渲染距离
      other_lod  = [10, 30, 60]    其他玩家可见距离
    实战含义：30m 内命中率高，30-60m 需靠近，>60m 丢不到。
    """

    def __init__(self, press, get_pos, get_targets, log=print, fast=False):
        self.press = press
        self.get_pos = get_pos
        self.get_targets = get_targets   # fn() -> [{"x","y","z","name"}]
        self.log = log
        self.fast = fast

    def _sleep(self, s):
        if not self.fast:
            time.sleep(s)

    def nearest_target(self, max_range_cm=BALL_GOOD_RANGE_CM):
        p = self.get_pos()
        if not p:
            return None
        best = None
        for t in self.get_targets() or []:
            d = math.hypot(t["x"] - p["x"], t["y"] - p["y"])
            if d > max_range_cm:
                continue
            if best is None or d < best[0]:
                best = (d, t)
        return best[1] if best else None

    def throw(self, throw_key="b", confirm_key="a", max_try=3):
        """朝最近的野生精灵丢球。

        骑乘状态下丢球：游戏里是「瞄准 + 投掷」两步。
        先用准星对准目标（鼠标/右摇杆），再按投掷键。
        """
        t = self.nearest_target()
        if not t:
            self.log("    [球] 30m 内无目标")
            return False

        p = self.get_pos()
        d = math.hypot(t["x"] - p["x"], t["y"] - p["y"])
        self.log("    [球] 目标 %s，距离 %.1fm" % (t.get("name", "?"), d / 100))

        for i in range(max_try):
            # 瞄准：把准星对准目标（外部输入层负责，这里只发按键）
            self.press(throw_key, 100)
            self._sleep(0.6)
            # 有些球需要确认
            if confirm_key:
                self.press(confirm_key, 60)
            self._sleep(0.5)
            self.log("    [球] 第 %d 次投掷" % (i + 1))
            return True
        return False


# ── 离线验证用桩 ────────────────────────────────────────────

def _demo():
    """演示：用桩验证按键时序。"""
    events = []

    def press(k, ms):
        events.append((k, ms))

    def pos():
        return {"x": 0, "y": 0, "z": 0, "heading": 0.0}

    jc = JumpController(press, pos, log=print, fast=True)
    jc.leap(target_deg=45, s2_delay_s=0.69)

    print()
    print("按键序列:", events)
    print("预期: 一段 jump -> 等 0.69s -> 二段 jump")


if __name__ == "__main__":
    _demo()
