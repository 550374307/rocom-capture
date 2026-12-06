"""移动 —— run_route 模块内部。

本模块专属约束:
  FORWARD_LY    摇杆上推值(W=前进)。**正数**
  MOVE_MS      单次移动时长
  RUN_LY       跑步档(实测 ~377 cm/s)
  WALK_LY      走路档(实测 ~166 cm/s)
  TURN_SEG_MS  单次转向分段上限
  ALIGN_TOL    对准容差(度)
  HOLD_MS      推杆持续时长(一次推到底, 避免走走停停)

原则(用户明确要求):
  - **连续移动**: 一次推杆保持到底, 中途只转向不回中, 不走走停停。
  - 视角始终指向行进方向; 极少用后退移动。
  - **进战斗立即停止移动与转向**: 通过检测 player_state.inBattle 的
    **赋值跳变**(False -> True) 实现, 发现后立即回中并跳过后续移动/转向。
    该约束仅限本模块(大世界场景下的移动功能), 不影响其他功能。

实测(2026-12-06):
  - 摇杆上推(ly 正) = W = 前进; 位移方向与 camYaw 读数完全一致。
  - **右摇杆** = 转视角(满推 32000 = 101 度/秒)。
  - 方向键 left/right = A/D = 侧移, 不是转向。
  - 转向必须在移动中(静止时客户端不发包, 视角不动)。
  - 不能有 UI 面板开着(长按选球键会弹球列表面板, 抢占鼠标通道)。
"""

import math, time, threading

from ..common import (position, player_state, to180, real_heading, TURN_RATE,
                     STICK_RUN, STICK_WALK)
from ..common import battle as B
from ..common import pad

# ── 本模块专属常量 ──────────────────────────────
FORWARD_LY = 28000      # 正 = 上推 = W = 前进
MOVE_MS = 2000
RUN_LY = STICK_RUN
WALK_LY = STICK_WALK
TURN_SEG_MS = 500       # 单次转向分段上限
ALIGN_TOL = 8.0         # 对准容差(度)
HOLD_MS = 60000         # 推杆持续时长(一次推到底)
POLL_MS = 120           # 状态轮询间隔


class MotionGuard:
    """运动守卫 —— 检测成员变量赋值跳变来中断移动。

    原理: 持续轮询 player_state, 检测 inBattle 从 False 变成 True 的
    **赋值跳变**瞬间判定进入战斗, 立即置位 stopped 并回中。
    不用"发现已经在战斗了才反应", 而是"赋值发生的那一刻就响应"。

    该约束仅作用于本模块的移动功能, 不影响其他功能模块。
    """

    def __init__(self):
        self.in_battle = False   # 上一次读到的成员变量值
        self.stopped = False      # 中断标志
        self.reason = ""
        self.polls = 0

    def poll(self):
        """检测一次。返回是否刚检测到进战斗。"""
        cur = B.in_battle()
        self.polls += 1
        if cur and not self.in_battle:
            # 赋值跳变: False -> True
            self.in_battle = True
            self.stopped = True
            self.reason = "进战斗"
            return True
        self.in_battle = cur
        return False


def stop_now():
    """立刻停掉所有输入并回中。进战斗/场景切换时必须调用。"""
    pad.stick(lx=0, ly=0, ms=60)
    pad.rstick(rx=0, ry=0, ms=60)
    pad.neutral()


def in_battle():
    return B.in_battle()


def move_to(tx, ty, stop_dist=1500.0, log=print, guard=None, ly=FORWARD_LY,
           max_ms=25000):
    """**连续**走到 (tx,ty)。

    一次推杆保持到底(HOLD_MS), 循环里只做转向/到达检测/战斗检测,
    不回中、不分段重启 —— 连续不走走停停。

    返回 (位移cm, 最终距离cm, 是否被中断)。
    """
    g = guard if guard is not None else MotionGuard()
    p0 = position()
    cx0, cy0 = p0.get("x") or 0, p0.get("y") or 0

    # 一次推到底
    walker = threading.Thread(
        target=lambda: pad.stick(lx=0, ly=ly, ms=HOLD_MS))
    walker.start()
    time.sleep(0.15)

    t_end = time.time() + max_ms / 1000.0
    interrupted = False
    try:
        while time.time() < t_end:
            # 1) 战斗检测(赋值跳变) —— 命中立即跳过后续移动与转向
            if g.poll():
                log("    [中断] %s, 停止移动与转向" % g.reason)
                interrupted = True
                break
            # 2) 到达检测
            p = position()
            if p.get("x"):
                cx, cy = p.get("x"), p.get("y")
                dist = math.hypot(tx - cx, ty - cy)
                if dist <= stop_dist:
                    break
                want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360
            else:
                continue
            # 3) 转向(与移动并行, 连续)
            cur = real_heading(position().get("camYaw") or 0)
            need = ((want - cur + 180) % 360) - 180
            if abs(need) > ALIGN_TOL:
                rx = 32000 if need > 0 else -32000
                seg = int(min(TURN_SEG_MS, max(60, abs(need) / TURN_RATE * 1000)))
                pad.rstick(rx=rx, ry=0, ms=seg)
                time.sleep(seg / 1000.0 + 0.05)
            else:
                time.sleep(POLL_MS / 1000.0)
    finally:
        stop_now()

    p1 = position()
    dx = (p1.get("x") or 0) - cx0
    dy = (p1.get("y") or 0) - cy0
    d = math.hypot(dx, dy)
    dist = math.hypot(tx - (p1.get("x") or 0), ty - (p1.get("y") or 0))
    log("    moved %.0fcm, 距目标 %.0fcm%s" % (
        d, dist, " (被中断)" if interrupted else ""))
    return d, dist, interrupted


def walk_to(tx, ty, stop_dist=1500.0, max_steps=3, log=print, ly=FORWARD_LY):
    """走到 (tx,ty)。连续移动, 最多重试 max_steps 次。"""
    for step in range(max_steps):
        p = position()
        if not p.get("x"):
            time.sleep(1)
            continue
        cx, cy = p.get("x"), p.get("y")
        dist = math.hypot(tx - cx, ty - cy)
        if dist <= stop_dist:
            log("  reach %.0fcm" % dist)
            return True
        want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360
        log("  step%d dist %.0fcm target %.0f" % (step + 1, dist, want))
        _d, rest, interrupted = move_to(tx, ty, stop_dist=stop_dist, log=log, ly=ly)
        if interrupted:
            log("  被战斗中断")
            return False
        if rest <= stop_dist:
            log("  reach %.0fcm" % rest)
            return True
    return False