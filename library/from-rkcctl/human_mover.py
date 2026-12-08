"""拟人化闭环移动器 v5 —— 用真人轨迹数据 + 步/跑二档实测标定。

## 数据来源

1. **真人轨迹**：从 3572 个真实移动包（ROCOM_DUMP_OPS=0x0133）解析出 2655 个地面样本。
2. **摇杆标定**：docs/GAME_MECHANICS.md 2026-12-04 实测（1.5s 持续推杆位移）。

## 真人实测特征（拟人化的黄金基准）

| 指标 | 真人实测 |
|---|---|
| 上报间隔 | p25 0.07s / **中位 0.10s** / p75 0.13s |
| 相邻位移 | p25 23cm / **中位 43cm** / p75 60cm |
| 速度 | p25 411 / **中位 485** / p75 655 cm/s |
| 加速度 | **65% 平稳(|a|<50)** / 19% 加速 / 15% 减速 |
| 转向角速度 | **44% 不转(<10°/s)** / **33% 微调(10-90°/s)** / 23% 大转 |
| 停下比例 | **26.1%** 的包是 stop_move |

## 摇杆实测（关键约束）

| 幅度 | 1.5s 位移 | 含义 |
|---|---|---|
| 10000 / 18000 | 0.00m | 死区，完全不动 |
| 24000 | 2.49m | **走路档**（约 166 cm/s） |
| 30000 | 2.49m | 与 24000 相同（非线性，仍是走路档） |
| 32767 | 5.66m | **跑步档**（约 377 cm/s） |

**这不是连续调速，是「走 / 跑」二档。** 这反而更贴近真人：
真人就是「走一段、跑一段」，而不是无级变速。

## v4 的三个致命问题（对照上表）

1. **SEG_MS=400 + 每段 neutral()** —— 真人 0.1s 一包且**连续不松手**。
   表现为「冲一下→停→再冲一下」，这是"死板"的第一来源。
2. **恒定 32767** —— 真人大量用走路档和微调，我们永远全速跑。
3. **到点才停（tol 3m）** —— 真人 65% 时间加速度平稳，接近目标会减速。

## v5 的改法

1. **连续推杆**：整个移动只在开始推一次、结束松开，中途靠**时长/档位**调整，
   不再每拍 neutral。位置反馈用于修正方向，不重置输入。
2. **走/跑二档**：按「剩余距离 + 偏角」选档。
   远距离跑步档，近距离切走路档（自然减速），微调时用短促走路档。
3. **Arrive 减速**：接近目标按距离降档 + 缩短推杆时长。
4. **起步不纠偏**：前 300ms 用初始方向，等加速度建立。
5. **小碎步收尾**：进入 2m 内切 60ms/20ms（照抄 BetterGI 的 MoveCloseTo）。
6. **卡死用 8 点窗口 + 随机脱困角度**（照抄 BetterGI 的 TrapEscaper）。
7. **人味抖动**：目标点加 ±15cm 随机偏移、脱困角度随机（照抄 RocoPilot input.py 的
   `random.randint(-2,2)` 思路）。

## 保持不变的（已验证正确）

- `world_deg = heading + theta`，每次重算不累加（v4 的核心修正）
- 推杆幅度必须 >= 24000 才有响应
"""

import math
import random
import time

# ── 摇杆档位（实测，不是连续值）────────────────────────────────
MAG_WALK = 27000      # 走路档：1.5s 走 2.49m ≈ 166 cm/s
MAG_RUN = 32767       # 跑步档：1.5s 走 5.66m ≈ 377 cm/s
SPEED_WALK = 166.0    # cm/s
SPEED_RUN = 377.0     # cm/s

# ── 控制节拍（真人中位 0.10s）──────────────────────────────────
TICK_S = 0.12         # 一拍 120ms（含读位置开销）

# ── 到达与减速 ────────────────────────────────────────────────
ARRIVE_CM = 60.0          # 0.6 米（真人位移中位 0.43m，取 1.4 倍）
SLOW_RADIUS_CM = 500.0    # 5 米内从跑切换到走
FINE_RADIUS_CM = 200.0    # 2 米内切小碎步

# ── 起步保护 ──────────────────────────────────────────────────
STARTUP_S = 0.30          # 前 300ms 不纠偏

# ── 卡死检测（照抄 BetterGI：8 点窗口）──────────────────────────
STUCK_WINDOW = 8
STUCK_MIN_MOVE_CM = 25.0
STUCK_TRIGGER = 3

# ── 脱困（照抄 BetterGI TrapEscaper）────────────────────────────
UNSTUCK_ANGLES = [90, -90, 135, -135, 180]

MAX_TICK_ITER = 1200

# 人味抖动（照抄 RocoPilot input.py 的随机偏移思路）
JITTER_CM = 15


def _norm180(a):
    while a > 180:
        a -= 360
    while a < -180:
        a += 360
    return a


class HumanMover:
    """拟人化移动器。

    与 v4 的本质区别：**整个移动过程只在开始推一次杆**，中途只切档位，
    不松开。v4 每 400ms 推一次 + neutral 一次，造成"一顿一顿"。
    """

    def __init__(self, get_pos, stick_fn, neutral_fn, log=print, fast=False):
        # fast=True 时跳过所有 sleep，仅用于离线仿真（不碰真实游戏）
        self.fast = fast
        self._vnow = 0.0   # fast 模式的虚拟时钟
        self.get_pos = get_pos
        self.stick = stick_fn
        self.neutral = neutral_fn
        self.log = log
        self._hist = []
        self._stuck = 0
        self._wander = Wander()

    # ── 底层 ──────────────────────────────────────────────────

    @staticmethod
    def _vec(theta_deg, mag):
        r = math.radians(theta_deg)
        return int(mag * math.sin(r)), int(-mag * math.cos(r))

    def _push(self, theta_deg, mag, ms):
        lx, ly = self._vec(theta_deg, mag)
        self.stick(lx, ly, ms)

    def _sleep(self, s):
        """仿真模式下跳过真实等待（离线测试用）。

        注意：跳过等待后 time.time() 不推进，依赖 elapsed 的逻辑（起步保护）会失效。
        所以 fast 模式改用虚拟时钟 self._vnow 累加。
        """
        if getattr(self, 'fast', False):
            self._vnow += s
        else:
            time.sleep(s)

    def _clock(self):
        """当前时间：fast 用虚拟时钟，否则真实时钟。"""
        if getattr(self, 'fast', False):
            return self._vnow
        return time.time()

    def _choose_gear(self, dist_cm, angle_diff):
        """走/跑二档选择。

        - 远 + 偏角小 -> 跑步档
        - 近距离     -> 走路档（自然减速）
        - 偏角大     -> 先用走路档原地转向，避免边跑边绕大圈
        """
        if abs(angle_diff) > 60:
            return MAG_WALK, "转向"
        if dist_cm > SLOW_RADIUS_CM:
            return MAG_RUN, "跑"
        return MAG_WALK, "走"

    # ── 主循环 ────────────────────────────────────────────────

    def walk_to(self, tx, ty, tol_cm=None, verbose=True):
        """走到 (tx, ty)，返回 (ok, iters, total_cm)。"""
        tol = tol_cm if tol_cm is not None else ARRIVE_CM

        # 人味：目标点加轻微随机偏移（真人不会每次都踩同一个点）
        tx += random.randint(-JITTER_CM, JITTER_CM)
        ty += random.randint(-JITTER_CM, JITTER_CM)

        total = 0.0
        self._hist = []
        self._stuck = 0
        self._wander.reset()
        t0 = self._clock()
        start_heading = None

        for i in range(MAX_TICK_ITER):
            p = self.get_pos()
            if not p:
                self._sleep(0.08)
                continue

            dx, dy = tx - p["x"], ty - p["y"]
            dist = math.hypot(dx, dy)
            if dist <= tol:
                self.neutral()
                if verbose:
                    self.log("    到达（%d 拍 %.1fs 累计 %.1fm）" % (i, self._clock() - t0, total / 100))
                return True, i, total

            want = math.degrees(math.atan2(dy, dx))
            heading = p.get("heading", 0.0)
            if start_heading is None:
                start_heading = heading
            theta = _norm180(want - heading)

            elapsed = self._clock() - t0
            # 起步保护：前 300ms 不纠偏，用初始方向持续推进
            if elapsed < STARTUP_S:
                theta = _norm180(want - start_heading)

            # Wander：偏角小时叠加游移，模拟真人准星的自然抖动。
            # 偏角大时不加 —— 那时需要的是果断转向，不是抖。
            if abs(theta) < 35 and elapsed >= STARTUP_S:
                theta = _norm180(theta + self._wander.next())

            mag, gear = self._choose_gear(dist, theta)
            # 单拍推杆时长：接近目标时缩短，实现平滑收敛
            ms = int(TICK_S * 1000 * 0.85)
            if dist < FINE_RADIUS_CM:
                # 小碎步：短促推杆（照抄 BetterGI MoveCloseTo 的 60ms）
                ms = 60
                mag = MAG_WALK

            self._push(theta, mag, ms)
            self._sleep(TICK_S)

            # ── 观测 ──
            p1 = self.get_pos()
            if not p1:
                continue
            moved = math.hypot(p1["x"] - p["x"], p1["y"] - p["y"])
            total += moved

            self._hist.append((p1["x"], p1["y"]))
            if len(self._hist) > STUCK_WINDOW:
                self._hist.pop(0)

            if len(self._hist) == STUCK_WINDOW:
                d8x = self._hist[-1][0] - self._hist[0][0]
                d8y = self._hist[-1][1] - self._hist[0][1]
                if abs(d8x) + abs(d8y) < STUCK_MIN_MOVE_CM:
                    self._stuck += 1
                    if self._stuck >= STUCK_TRIGGER:
                        if verbose:
                            self.log("    [!] 8 拍位移<%.0fcm -> 脱困" % STUCK_MIN_MOVE_CM)
                        self._unstuck(want)
                        self._stuck = 0
                        self._hist = []
                else:
                    self._stuck = 0

            if verbose and i % 15 == 0:
                self.log("    [%d] %s θ=%.0f° 剩%.1fm" % (i, gear, theta, dist / 100))

        self.neutral()
        if verbose:
            self.log("    超时（%d 拍 %.1fm）" % (MAX_TICK_ITER, total / 100))
        return False, MAX_TICK_ITER, total

    def _unstuck(self, want_deg):
        """脱困：随机角度偏转后继续（照抄 BetterGI TrapEscaper）。"""
        self.neutral()
        self._sleep(0.08)
        ang = random.choice(UNSTUCK_ANGLES)
        self._push(_norm180(want_deg + ang), MAG_RUN, 200)
        self._sleep(0.12)


# ══════════════════════════════════════════════════════════════════
# 以下是第二版增强：Wander（游荡）+ 转向惯性
#
# 第一版仿真暴露的问题：不转占比 84%（真人 44%）、微调仅 8%（真人 33%）。
# 原因：控制律每次精确对准目标，方向几乎是常数，缺少真人的自然抖动。
#
# 修法（Steering Behaviors 的 Wander）：
#   每拍给期望方向加一个**有惯性的**随机游走偏移，
#   而不是每拍独立随机（那样会抖成筛子）。
#   真人走路时准星也是在轻微游移的。
# ══════════════════════════════════════════════════════════════════

WANDER_RADIUS_DEG = 12.0   # 游荡偏移的最大幅度（度）
WANDER_JITTER_DEG = 4.0    # 每拍的随机增量幅度


class Wander:
    """有惯性的方向游移（Steering Behaviors: Wander）。

    不用「每拍随机」，而是维护一个偏移量，每拍小幅随机加减并夹在范围内。
    这样方向会缓慢漂移，产生真人那种"准星轻微游移"的观感。
    """

    def __init__(self, radius_deg=WANDER_RADIUS_DEG, jitter_deg=WANDER_JITTER_DEG):
        self.offset = 0.0
        self.radius = radius_deg
        self.jitter = jitter_deg

    def next(self):
        self.offset += random.uniform(-self.jitter, self.jitter)
        if self.offset > self.radius:
            self.offset = self.radius
        if self.offset < -self.radius:
            self.offset = -self.radius
        return self.offset

    def reset(self):
        self.offset = 0.0
