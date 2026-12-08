"""路线跑图 —— run_route 模块内部。

流程:
  1. 按节点顺序前往
  2. 每步移动前后都查威胁感知
  3. 遇到威胁 -> 侧向绕行直到清空
  4. 发现已在战斗 -> 退出战斗 -> 快速远离
  5. 移动与转向同步进行(边走边转)
  6. **地形预判**: 前方悬崖/水/屏障 -> 停下并绕行（2026-12-09 接入）
  7. **自动坐骑**: 长途自动召唤，省时间（2026-12-09 接入）

节点格式: {"x": int, "y": int, "name": str}
"""

import math, time

from ..common import position, player_state, get
from ..nav import safety_client as S

from . import (THREAT_RADIUS, THREAT_CLEAR_RADIUS, EVADE_MAX_STEPS,
               ROUTE_NODE_TOL, ROUTE_MAX_STEPS)
from . import move as M
from . import threat as T

# 地形不通时，绕行尝试的方向（相对目标方位，度）
# 先试左右 60/120，再试更偏的 150 —— 尽量少偏离主线
DETOUR_ANGLES = (60, -60, 120, -120, 150, -150)

# 单次绕行试探的移动距离（cm）
DETOUR_STEP_CM = 1500.0


def flee_battle(log=print):
    """退出战斗(用 common.flee 的模板匹配方案)。返回是否成功。"""
    try:
        from ..common import flee as F
        ok = F.flee()
        log("  战斗退出: %s" % ok)
        return ok
    except Exception as e:
        log("  战斗退出异常: %s" % str(e)[:60])
        return False


def step_toward(tx, ty, log=print, safety_guard=None):
    """走一步到目标, 途中规避威胁与地形障碍。返回 True=已到达节点容差内。"""
    for attempt in range(EVADE_MAX_STEPS + 1):
        ts = T.threats()
        if ts:
            p = position()
            cx, cy = p.get("x") or 0, p.get("y") or 0
            want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360
            side = T.evade_side(want, ts)
            log("  威胁 %d 只, 侧移至 %.0f 度" % (len(ts), side))
            M.move_to(tx + math.cos(math.radians(side)) * 1200,
                     ty + math.sin(math.radians(side)) * 1200,
                     stop_dist=200, log=log)
            if T.clear(THREAT_CLEAR_RADIUS):
                log("  威胁已清空, 继续主线")
                break
            continue

        p = position()
        cx, cy = p.get("x") or 0, p.get("y") or 0
        dist = math.hypot(tx - cx, ty - cy)
        if dist <= ROUTE_NODE_TOL:
            return True
        want = math.degrees(math.atan2(ty - cy, tx - cx)) % 360

        # ── 地形预判（新增）──
        # 服务端已经算好前方 30m 的风险，但此前脚本从不读。
        # 现在先查，不通就绕，而不是撞上去再看。
        ta = S.terrain_ahead()
        if ta and ta.get("blocked"):
            lvl, why = S.danger_level()
            log("  前方不通(%s), 尝试绕行" % why)
            detoured = False
            for ang in DETOUR_ANGLES:
                d2 = (want + ang) % 360
                d, interrupted = M.move_step(d2, log=log,
                                             step_cm=DETOUR_STEP_CM,
                                             safety_guard=safety_guard)
                if interrupted:
                    log("  绕行被打断")
                    return False
                # 绕完再看一眼：前方通了没
                ta2 = S.terrain_ahead()
                if ta2 and not ta2.get("blocked"):
                    log("  绕行 %.0f 度后前方已通 (移动 %.0fcm)" % (ang, d))
                    detoured = True
                    break
            if not detoured:
                log("  六个方向都不通, 放弃本节点")
                return False
            continue

        M.move_step(want, log=log, safety_guard=safety_guard)

        st = player_state()
        if st.get("inBattle"):
            log("  !! 进入战斗")
            flee_battle(log)
            # 退出后快速远离: 继续侧向移动
            M.move_step((want + 120) % 360, log=log, safety_guard=safety_guard)

    p = position()
    cx, cy = p.get("x") or 0, p.get("y") or 0
    return math.hypot(tx - cx, ty - cy) <= ROUTE_NODE_TOL


def run_route(nodes, log=print, max_nodes=ROUTE_MAX_STEPS, auto_ride=True):
    """按节点顺序跑图。nodes: [{"x","y","name"}]。

    auto_ride: 长途自动召唤坐骑（纯腿满体力只跑 360m，太慢）。
    """
    guard = S.SafetyGuard()

    # 开工前先看体力够不够，不够别硬跑
    ok, why = S.stamina_ok(need_ratio=0.2)
    if not ok:
        log("开局体力不足: %s —— 先站着回复" % why)
        return

    total = len(nodes[:max_nodes])
    for i, n in enumerate(nodes[:max_nodes]):
        log("节点 %d/%d %s (%s,%s)" % (
            i + 1, total, n.get("name", ""), n.get("x"), n.get("y")))

        guard.reset()
        # 长途（>300m）自动上坐骑
        if auto_ride:
            p = position()
            cx, cy = p.get("x") or 0, p.get("y") or 0
            d = math.hypot((n.get("x") or 0) - cx, (n.get("y") or 0) - cy)
            if d > 30000:
                M.ensure_ride(log=log)

        ok = step_toward(n.get("x"), n.get("y"), log=log, safety_guard=guard)
        if not ok:
            log("  节点未到达, 继续下一个")
    log("路线结束")