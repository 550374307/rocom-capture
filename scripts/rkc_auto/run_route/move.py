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

实测事实汇总(2026-12-07 本轮踩坑):
  1. **转向对同一次推杆不生效** —— 位移方向由推杆开始那一刻的朝向决定。
     实测: 走1.5s后推rstick右1s(camYaw +30度), 再走1.5s,
     第二段位移方向仍是第一段的 105.6 度, 没有跟着转到 135.9 度。
     所以必须 **先转向对准, 再推杆**。
  2. **推 rstick 后 camYaw 会跳变两次** —— 实测推完 800ms 后:
     +0.2s 仍是旧值, +0.4s 跳到 101.4, +0.8s 跳到 123.7(最终值)。
     所以转向后要等约 0.3~0.5s 再读 camYaw, 或直接用开环估算。
  3. **长推杆请求会与转向请求互相阻塞** —— pad.stick(ms=60000) 会在服务端
     阻塞该 HTTP 请求, 与 rstick 请求在线程池排队, 导致移动和转向都卡死。
     必须用 chunk_ms(默认 1200ms) 的短请求循环续期。
  4. **被地形卡住时推杆无位移但不报错** —— 实测卡在墙脚时四个方向只有
     121~219cm(正常 1.2s 应 450cm+)。需要卡住检测 + 侧向脱困。
  5. **进程被 kill 时 stop_now() 不会执行** —— 摇杆会一直保持推杆状态
     (实测 pad_state 显示 ly=28000 rx=32000 卡住)。任务开始前应先 neutral()。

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
from ..nav import climb as CL

# ── 本模块专属常量 ──────────────────────────────
# 2026-12-08 修正: 原来 FORWARD_LY=28000 是「走路与跑步之间的中间档」，
# 实测 309cm/s（既非走路 166 也非跑步 377），所有调用方又都没传 ly，
# 于是全程都在用这个不上不下的速度。
# 现在默认改成满档跑步 (STICK_RUN=32767, 实测 377cm/s)，
# 需要慢走时显式传 ly=WALK_LY。
FORWARD_LY = STICK_RUN  # 正 = 上推 = W = 前进（满档跑步 ~377cm/s）
MOVE_MS = 2000
RUN_LY = STICK_RUN      # ~377 cm/s
WALK_LY = STICK_WALK    # ~166 cm/s
# 冲刺（Dash）: **手柄无法触发**，2026-12-08 实测确认。
#
# 官方绑定（IMC_PlayerAbilityNormal.json）:
#   [6] IA_PlayerDashStart_Normal <- LeftShift   （按住）
#   [8] IA_PlayerDashEnd_Normal   <- LeftShift   （松开）
# 但 IMC_PlayerControll.json 里 7 个手柄键没有一个绑到 Dash，
# 实测组合键（RT/LT/RB/LB/A）全部无效，且扳机反而拖慢：
#   仅满推 608cm  |  +RT 102cm  |  +LT 98cm
# 因为 [6][7] 把两个扳机轴绑成了 IA_Move，与左摇杆抢同一动作。
#
# 结论: 手柄只能到跑步（mode=100, ~294~405cm/s），冲刺要用键盘 LeftShift。
SPRINT_AVAILABLE_VIA_GAMEPAD = False
TURN_SEG_MS = 500       # 单次转向分段上限
ALIGN_TOL = 8.0         # 对准容差(度)
HOLD_MS = 60000         # 已废弃: 长请求会与转向请求互相阻塞, 改用 chunk_ms 续期
POLL_MS = 120           # 状态轮询间隔

# ── 卡住检测(本模块专属) ──────────────────────
# 实测 2026-12-07: 角色被建筑/山体挡住时, 推杆无位移但输入仍在发,
# 会一直空转到 max_ms 超时。连续 STUCK_ROUNDS 轮位移 < STUCK_MIN_CM
# 就判定卡住, 自动侧向脱困。
# 地形缓存（判断是否在水里用；首次访问时懒加载 Grid）
_GRID_CACHE = {}

# 悬崖前瞻检查频率（每 N 轮查一次；Grid 查询不便宜，且 200cm 格下
# 每轮 1.2s 推杆约走 4.5m，每 2 轮查一次足够）
CLIFF_CHECK_EVERY = 2

STUCK_ROUNDS = 3        # 连续几轮无位移算卡住
STUCK_MIN_CM = 60.0     # 单轮位移低于此值算没动
UNSTUCK_TRIES = 4       # 脱困最多尝试几个方向
UNSTUCK_MS = 1200       # 每个方向的推杆时长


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
        # 高频轮询(120ms)必须用 fast(只查抓包 0.015s)。
        # 用完整 in_battle() 会调 3 帧图像识别(2.3s), 既拖慢又会误判。
        cur = B.in_battle_fast()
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


def ensure_ride(log=print):
    """需要时自动召唤坐骑(2026-12-09 接入)。

    纯腿跑图满体力只跑 360m(GAME_MECHANICS.md 实测),
    4km 路线步行 17 分钟, 骑火神约 5.5 分钟。

    键位(GAME_KEYMAPPING.md): 陆地/水中召唤=R(Released, 按住120ms), 取消=X。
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
    log("  [坐骑] 按 %s 召唤(%s)" % (key, why))
    pad.press(key, ms=max(hold, 120))
    time.sleep(0.6)
    if S.state().get("riding"):
        log("  [坐骑] 已上坐骑")
        return True, "召唤成功"
    return False, "召唤后仍未骑乘"


def unride(log=print):
    """下坐骑。用 X 不是 R —— 乘骑中按 R 无效(实测)。"""
    if not S.state().get("riding"):
        return True, "未在骑乘"
    log("  [坐骑] 按 X 下坐骑")
    pad.press(R.KEY_X, ms=120)
    time.sleep(0.5)
    return True, "已下坐骑"


def flight_budget(st=None):
    """剩余体力能飞多久(秒)。飞之前先算, 别飞一半掉下来。"""
    s = st if st is not None else S.state()
    return R.flight_seconds(s.get("staminaCur") or 0)


def in_battle():
    return B.in_battle_fast()


def move_to(tx, ty, stop_dist=1500.0, log=print, guard=None, ly=FORWARD_LY,
           max_ms=25000, chunk_ms=1200, safety_guard=None):
    """**连续**走到 (tx,ty)。

    关键约束(实测 2026-12-07):
      **不能用一次 60 秒的长推杆请求** —— 服务端 pad.stick() 内部会
      time.sleep(ms) 阻塞该 HTTP 请求, 与转向用的 rstick 请求在同一线程池
      排队, 结果是移动和转向互相卡死(表现为角色不动、位置包停止刷新)。

      改为: 把推杆切成 chunk_ms 的短请求循环续期。每段之间立刻发转向,
      两者都是短请求, 不会互相阻塞。摇杆状态在服务端是持久的(report 复用),
      所以短请求续期在语义上等价于一直按住。

    返回 (位移cm, 最终距离cm, 是否被中断)。
    """
    g = guard if guard is not None else MotionGuard()
    p0 = position()
    cx0, cy0 = p0.get("x") or 0, p0.get("y") or 0

    t_end = time.time() + max_ms / 1000.0
    interrupted = False
    stuck_rounds = 0
    stuck_pos = (cx0, cy0)
    _ck = 0          # 悬崖检查计数器
    _stall_ck = 0    # 攀爬停滞检查计数器
    try:
        while time.time() < t_end:
            # 1) 战斗检测(赋值跳变, 只查抓包 0.015s)
            if g.poll():
                log("    [中断] %s, 停止移动与转向" % g.reason)
                interrupted = True
                break

            # 1b) 地形安全检测(2026-12-09 接入)
            #     safety/terrainAhead 服务端早算好, 但脚本此前从不读。
            if safety_guard is not None and safety_guard.poll():
                log("    [安全] %s" % safety_guard.reason)
                interrupted = True
                break

            # 1c) 攀爬/卡死检测（2026-12-09）
            #     这个游戏爬墙不发移动包，climbing 恒 False，
            #     moveMode 停在攀爬前的值，坐标冻结。
            #     可靠信号是「心跳活 + 位置包停」。
            if _stall_ck % 3 == 0:
                _ss = CL.stall_state(p)
                if _ss["stalled"] and _ss["kind"] in ("climb", "climb_suspect", "airborne"):
                    log("    [攀爬/卡死] %s" % "; ".join(_ss["evidence"]))
                    CL.unclimb(log=log)
                    interrupted = True
                    break
            _stall_ck += 1

            # 2) 到达检测
            p = position()
            if not p.get("x"):
                time.sleep(POLL_MS / 1000.0)
                continue
            cx, cy = p.get("x"), p.get("y")
            dist = math.hypot(tx - cx, ty - cy)
            if dist <= stop_dist:
                break
            want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360

            # 3) 转向 + 移动并行（2026-12-08 用户要求「更连贯」）
            #
            # 旧实现「先转 → sleep(40% 时长) → 再走」，每轮白等 200~400ms，
            # ALIGN_TOL=8° 时几乎每轮都要微调，累积起来非常顿。
            #
            # 约束仍成立: 位移方向由**推杆开始那一刻**的朝向决定，
            # 所以必须先发 rstick 再发 stick。但「先发」不等于「等它转完」——
            # 两个请求都是异步下发，可以让它们重叠：
            #   · rstick 按需转的角度下发
            #   · 紧接着下发 stick，推杆期间视角继续转 —— 视觉上就是边走边转。
            cur = real_heading(position().get("camYaw") or 0)
            need = ((want - cur + 180) % 360) - 180
            _need_turn = abs(need) > ALIGN_TOL
            if _need_turn:
                rx = 32000 if need > 0 else -32000
                seg = int(min(TURN_SEG_MS, max(60, abs(need) / TURN_RATE * 1000)))
                pad.rstick(rx=rx, ry=0, ms=seg)   # 不 sleep，立刻接着推杆

            # 4) 推杆前做悬崖/岸边前瞻（用户 2026-12-08:
            #    「角色站在悬崖边你能感知到吗？刚才角色就沿着山崖往下走，边走边摔」）
            #
            # 为什么放在这里而不是只放 guard.assess:
            #   assess 是 200ms 独立监控进程用的，而 move_to 是阻塞推杆，
            #   推杆 1.2 秒可能已经冲下悬崖。必须在**推杆那一刻**再查一次。
            #
            # 频率控制: 每 CLIFF_CHECK_EVERY 轮查一次（Grid 查询不便宜），
            # 且只在移动中（本循环本来就一直在移动）。
            cliff_blocked = False
            if _ck % CLIFF_CHECK_EVERY == 0:
                try:
                    from ..nav import guard as _gd
                    _la = _gd.look_ahead(p, want)
                    if _la.get("cliff"):
                        log("    [悬崖] 前方不可走: %s" % "; ".join(_la["reasons"]))
                        cliff_blocked = True
                except Exception:
                    pass
                _ck = 0
            _ck += 1
            if cliff_blocked:
                # 不往前推了 —— 让上层重新规划。这里直接返回，「被中断」置 True
                # 让调用方知道不是正常到达。
                interrupted = True
                log("    [中断] 前方是悬崖，停止推杆")
                break

            # 5) 移动: 短请求续期。大角度时本段自动降速，避免冲过头。
            _ly = ly
            if _need_turn and abs(need) > 35.0:
                _ly = int(ly * 0.55)
            # hold=True: 结束不归零，让分块续期真正等价于「一直按住」。
            # 2026-12-09 实测: False 时 254cm/s，True 时 416cm/s。
            pad.stick(lx=0, ly=_ly, ms=chunk_ms, hold=True)

            # 4b) 卡住检测: 位移太小就侧向脱困(被墙/山卡住)
            pn = position()
            if pn.get("x"):
                moved = math.hypot(pn.get("x") - stuck_pos[0], pn.get("y") - stuck_pos[1])
                stuck_pos = (pn.get("x"), pn.get("y"))
                if moved < STUCK_MIN_CM:
                    stuck_rounds += 1
                else:
                    stuck_rounds = 0
                if stuck_rounds >= STUCK_ROUNDS:
                    # 水域特判（用户 2026-12-08: 「现在为啥一直在水里？不传送走吗」）
                    # 水里不能跳、游泳又慢又耗体力，脱困基本不可能，直接传送。
                    _in_water = False
                    try:
                        _g2 = _GRID_CACHE.get("g")
                        if _g2 is None:
                            from ..nav.grid import Grid as _Grid
                            _g2 = _Grid()
                            _GRID_CACHE["g"] = _g2
                        _cc, _rr = _g2.to_cell(pn.get("x") or 0, pn.get("y") or 0)
                        _in_water = (_g2.in_bounds(_cc, _rr)
                                     and _g2.is_water(_cc, _rr))
                    except Exception:
                        pass
                    if _in_water:
                        log("    [卡在水里] 直接传送脱困")
                        try:
                            from ..nav import teleport_quick as _TQ
                            if _TQ.touch_ok():
                                _ok, _why = _TQ.teleport_nearest(log=log)
                                log("      传送: ok=%s %s" % (_ok, _why))
                                if _ok:
                                    stuck_rounds = 0
                                    _pn2 = position()
                                    stuck_pos = (_pn2.get("x") or 0,
                                                 _pn2.get("y") or 0)
                                    continue
                        except Exception as _e:
                            log("      传送异常: %s" % str(_e)[:80])
                    log("    [卡住] 连续 %d 轮无位移, 尝试脱困" % stuck_rounds)
                    if _unstick(tx, ty, log=log):
                        stuck_rounds = 0
                        stuck_pos = (position().get("x") or 0, position().get("y") or 0)
                        continue
                    log("    脱困失败, 放弃本段")
                    break

            if g.poll():
                log("    [中断] %s" % g.reason)
                interrupted = True
                break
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

def _can_jump():
    """当前能否跳跃。

    用户 2026-12-08: 「在水里是不能跳的」。
    飞行/游泳/攀爬状态下跳跃语义不同，这里只在地面且不在水上时才允许。
    """
    try:
        ps = player_state()
        if ps.get("flying") or ps.get("swimming") or ps.get("climbing"):
            return False
        m = ps.get("moveMode")
        if m in (4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 16, 17, 18, 19):
            return False
        pos = position()
        x, y = pos.get("x"), pos.get("y")
        if not x:
            return False
        try:
            g = _GRID_CACHE.get("g")
            if g is None:
                from ..nav.grid import Grid
                g = Grid()
                _GRID_CACHE["g"] = g
            c, r = g.to_cell(x, y)
            if g.in_bounds(c, r) and g.is_water(c, r):
                return False
        except Exception:
            pass
        return True
    except Exception:
        return False


def _unstick(tx, ty, log=print):
    """被障碍挡住时的脱困: 跳跃 + 各方向试探。

    用户 2026-12-08 补充: 「感觉卡住了，可以尝试跳两下看看」。
    先连跳两下（代价仅 0.26s），不行再走原来的后退/侧移流程。

    实测(2026-12-07): 卡在拱桥/墙脚时,
      - 单纯推杆各方向只有 120~220cm(几乎不动)
      - **先跳跃再推杆** 能产生 746cm, 纯后退长按能产生 1426cm
    所以策略是: 跳跃起手 -> 后退长推 -> 再试侧向。
    """
    p = position()
    cx, cy = p.get("x") or 0, p.get("y") or 0
    want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360

    # 0) 先连跳两下（用户建议）。水里/飞行时 _can_jump 拒绝。
    if _can_jump():
        pb = position()
        bx, by = pb.get("x") or 0, pb.get("y") or 0
        for _ in range(2):
            pad.press("a", 130)
            time.sleep(0.28)
        time.sleep(0.35)
        pa = position()
        d_jump = math.hypot((pa.get("x") or 0) - bx, (pa.get("y") or 0) - by)
        log("      连跳两下 -> %.0fcm" % d_jump)
        if d_jump >= STUCK_MIN_CM * 2:
            return True
    else:
        log("      当前不可跳（水中/飞行/攀爬）")

    # 1) 跳跃起手 + 后退长推(最有效)
    pad.press("a", 120)
    time.sleep(0.12)
    p0 = position()
    cx0, cy0 = p0.get("x") or 0, p0.get("y") or 0
    pad.stick(lx=0, ly=-FORWARD_LY, ms=2800)
    p1 = position()
    moved = math.hypot((p1.get("x") or 0) - cx0, (p1.get("y") or 0) - cy0)
    log("      跳跃+后退 -> %.0fcm" % moved)
    if moved >= STUCK_MIN_CM * 3:
        return True

    # 2) 跳跃 + 各侧向
    for delta in (90, -90, 180, 135, -135):
        ang = (want + delta) % 360
        p0 = position()
        cx0, cy0 = p0.get("x") or 0, p0.get("y") or 0
        cur = real_heading(p0.get("camYaw") or 0)
        need = ((ang - cur + 180) % 360) - 180
        if abs(need) > ALIGN_TOL:
            rx = 32000 if need > 0 else -32000
            seg = int(min(TURN_SEG_MS, max(60, abs(need) / TURN_RATE * 1000)))
            pad.rstick(rx=rx, ry=0, ms=seg)
            time.sleep(seg / 1000.0 * 0.5)
        pad.press("a", 120)
        time.sleep(0.1)
        pad.stick(lx=0, ly=FORWARD_LY, ms=UNSTUCK_MS)
        p1 = position()
        moved = math.hypot((p1.get("x") or 0) - cx0, (p1.get("y") or 0) - cy0)
        log("      跳跃+%+.0f度 -> %.0fcm" % (delta, moved))
        if moved >= STUCK_MIN_CM * 3:
            return True
    return False

def move_step(want_deg, log=print, step_cm=1200.0, safety_guard=None):
    """向指定方位走一步(一次短距离移动)。

    为什么需要: route.py 的绕行逻辑只知道「要往哪个方向闪」,
    不知道具体坐标, 所以 move_to(坐标) 不够用。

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
        _d, rest, interrupted = move_to(tx, ty, stop_dist=stop_dist, log=log, ly=ly, safety_guard=safety_guard)
        if interrupted:
            log("  被战斗中断")
            return False
        if rest <= stop_dist:
            log("  reach %.0fcm" % rest)
            return True
    return False