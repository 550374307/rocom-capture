"""路线跑图 —— run_route 模块内部。

流程:
  1. 按节点顺序前往
  2. 每步移动前后都查威胁感知
  3. 遇到威胁 -> 侧向绕行直到清空
  4. 发现已在战斗 -> 退出战斗 -> 快速远离
  5. 移动与转向同步进行(边走边转)

节点格式: {"x": int, "y": int, "name": str}
"""

import math, time

from ..common import position, player_state, get

from . import (THREAT_RADIUS, THREAT_CLEAR_RADIUS, EVADE_MAX_STEPS,
               ROUTE_NODE_TOL, ROUTE_MAX_STEPS)
from . import move as M
from . import threat as T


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


def step_toward(tx, ty, log=print):
    """走一步到目标, 途中规避威胁。返回 True=已到达节点容差内。"""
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
        M.move_step(want, log=log)

        st = player_state()
        if st.get("inBattle"):
            log("  !! 进入战斗")
            flee_battle(log)
            # 退出后快速远离: 继续侧向移动
            M.move_step((want + 120) % 360, log=log)

    p = position()
    cx, cy = p.get("x") or 0, p.get("y") or 0
    return math.hypot(tx - cx, ty - cy) <= ROUTE_NODE_TOL


def run_route(nodes, log=print, max_nodes=ROUTE_MAX_STEPS):
    """按节点顺序跑图。nodes: [{"x","y","name"}]。"""
    for i, n in enumerate(nodes[:max_nodes]):
        log("节点 %d/%d %s (%s,%s)" % (i + 1, len(nodes), n.get("name", ""), n.get("x"), n.get("y")))
        ok = step_toward(n.get("x"), n.get("y"), log=log)
        if not ok:
            log("  节点未到达, 继续下一个")
    log("路线结束")