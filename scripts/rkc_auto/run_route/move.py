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
from ..nav import safety_client as S
from ..nav import ride as R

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


def ensure_ride(log=print, stamina_min=0.25):
    """需要时自动召唤坐骑（2026-12-09 接入）。

    为什么要做: 纯腿跑图满体力只跑 360m（GAME_MECHANICS.md 实测），
    4km 路线步行 17 分钟，骑火神约 5.5 分钟。

    键位依据 GAME_KEYMAPPING.md:
      陆地/水中召唤 = R（Released 触发，需按住 120ms）
      取消        = X（**按 R 无效**）

    返回 (ok, reason)。
    """
    st = S.state()
    if st.get("riding"):
        return True, "已在骑乘"

    should, why = S.ride_advice(st)
    if not should:
        return False, why

    mode = st.get("moveMode") or 0
    key, hold = R.ride_key(mode)
    if not key:
        return False, "模式 %d 无法召唤" % mode

    log("  [坐骑] 按 %s 召唤（%s）" % (key, why))
    pad.press(key, ms=max(hold, 120))
    time.sleep(0.6)

    st2 = S.state()
    if st2.get("riding"):
        log("  [坐骑] 已上坐骑")
        return True, "召唤成功"
    return False, "召唤后仍未骑乘"


def unride(log=print):
    """下坐骑。**用 X，不是 R** —— 乘骑中按 R 无效（实测）。"""
    st = S.state()
    if not st.get("riding"):
        return True, "未在骑乘"
    log("  [坐骑] 按 X 下坐骑")
    pad.press(R.KEY_X, ms=120)
    time.sleep(0.5)
    return True, "已下坐骑"


def flight_budget(st=None):
    """剩余体力能飞多久（秒）。飞之前先算，别飞一半掉下来。"""
    s = st if st is not None else S.state()
    cur = s.get("staminaCur") or 0
    return R.flight_seconds(cur)


def in_battle():
    return B.in_battle()


def move_to(tx, ty, stop_dist=1500.0, log=print, guard=None, ly=FORWARD_LY,
           max_ms=25000, safety_guard=None, slow_on_danger=True):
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
            # 1b) 地形安全检测(2026-12-09 接入) —— 前方悬崖/水/屏障就停
            #     此前 safety/terrainAhead 服务端已算好但脚本从不读, 等于没用
            if safety_guard is not None and safety_guard.poll():
                log("    [安全] %s" % safety_guard.reason)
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


def move_step(want_deg, log=print, step_cm=1200.0, safety_guard=None):
    """向指定方位走一步（一次短距离移动）。

    为什么需要: route.py 一直调用 M.move_step()，
    但该函数**从未存在** —— cmd_route 一跑就 AttributeError。
    这是 2026-12-09 通读时发现的硬伤。

    与 move_to 的区别: move_to 目标是**坐标**，自己算方位并转向；
    move_step 目标是**方位角**，直接转到那个方向走一段。
    route.py 的绕行逻辑需要后者（只知道要往哪个方向闪）。

    返回 (位移 cm, 是否被中断)。
    """
    p = position()
    if not p.get("x"):
        return 0.0, False
    cx, cy = p.get("x"), p.get("y")
    tx = cx + math.cos(math.radians(want_deg)) * step_cm
    ty = cy + math.sin(math.radians(want_deg)) * step_cm
    d, _rest, interrupted = move_to(tx, ty, stop_dist=200.0, log=log,
                                   max_ms=3000, safety_guard=safety_guard)
    return d, interrupted


def walk_to(tx, ty, stop_dist=1500.0, max_steps=3, log=print, ly=FORWARD_LY,
            safety_guard=None):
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
        _d, rest, interrupted = move_to(tx, ty, stop_dist=stop_dist, log=log, ly=ly,
                                    safety_guard=safety_guard)
        if interrupted:
            log("  被战斗中断")
            return False
        if rest <= stop_dist:
            log("  reach %.0fcm" % rest)
            return True
    return False