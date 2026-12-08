"""跑图执行器 —— 消费 DANGER.json，不自己查危险。

架构(用户 2026-12-08 要求):
  danger_monitor (独立进程, 200ms)
        ↓ 写 DANGER.json
  runner (本模块)
        ↓ 每步读 DANGER.json 决定走/停/逃
        ↓ A* 规划路径
        ↓ move_to 执行

为什么这样分工:
  主流程推杆/等移动结果是**阻塞**的, 在它内部查危险会漏掉这段时间的变化。
  独立进程不受阻塞影响, 真正做到持续预警。

危险响应策略:
  maxLevel >= 3  -> 立即停止 (体力<=5%且在水 / 卡死)
  maxLevel == 2  -> 按 kind 分流:
                    in_battle      -> 逃跑, 逃跑后重新规划
                    pet_near       -> 侧移绕行
                    stamina_*      -> 上岸 / 传送
                    water_ahead    -> 重规划避开
                    cliff_ahead    -> 重规划避开
  maxLevel <= 1  -> 继续走
"""

import math
import time

from . import danger_monitor as mon
from .astar import find_path_world
from .grid import Grid
from .planner import Planner

# 本模块专属
STEP_CELLS = 20             # 每步沿路径走多少格(20格=40m)
REPLAN_COOLDOWN_S = 3.0     # 触发重规划的最小间隔(避免抖动)
EVADE_OFFSET_CM = 1200.0    # 绕行时侧移距离


class StopRun(Exception):
    """需要立刻停止跑图。"""

    def __init__(self, why, action=""):
        self.why = why
        self.action = action
        Exception.__init__(self, why)


def check_danger():
    """读监控状态并返回 (level, kind, msg, action)。

    stale 时保守处理: 当成 level 1 继续(不能因为监控挂了就全停)。
    """
    st = mon.read_state()
    if st.get("stale"):
        # 监控进程挂了时，**不再降级放慢，而是就地自己算一次**。
        #
        # 2026-12-08 实测教训: 原来 stale(>60s) 返回 L2/slow_down，
        # 结果 daemon 一旦退出，巡检就永久 L2，297 秒只走 67 米（应有 3.77m/s）。
        # 而实际上「监控挂了」≠「有危险」—— 只是没数据。
        #
        # 这里改成内联评估：直接读一次 player_state 交给 guard.assess，
        # 代价是一次 HTTP(约 15ms)，远小于每步慢下来的损失。
        try:
            from .. import common as _c
            from . import guard as _g
            _pos = _c.position() or {}
            if _pos.get("x"):
                # guard.assess 需要体力/战斗/移动态字段，position 只给坐标，
                # 所以把 player_state 合并进来（键名一致，直接 update）。
                try:
                    _ps = _c.player_state() or {}
                    for _k, _v in _ps.items():
                        _pos.setdefault(_k, _v)
                except Exception:
                    pass
                _risks = _g.assess(_pos)
                _lv = max([r.level for r in _risks], default=0)
                if _risks:
                    _top = _risks[0]
                    _act = ""
                    if isinstance(_top.data, dict):
                        _act = _top.data.get("action") or ""
                    return _lv, _top.kind, _top.msg, _act
                return 0, "", "", ""
        except Exception:
            pass
        # 内联评估也失败（服务不可达）时才退回 L1，仅记录不阻断
        reason = st.get("reason") or "监控未运行"
        return 1, "monitor_stale", reason, ""
    lvl = st.get("maxLevel") or 0
    risks = st.get("risks") or []
    if not risks:
        return 0, "", "", ""
    top = risks[0]
    # action 优先取 risk 自带的（state_mismatch/climb_suspect 会带 teleport），
    # 没有再退回全局 escapeAction。
    act = ""
    d = top.get("data") or {}
    if isinstance(d, dict):
        act = d.get("action") or ""
    if not act:
        act = st.get("escapeAction") or ""
    return lvl, top.get("kind", ""), top.get("msg", ""), act


def plan_and_run(start_xy, target_xy, grid=None, planner=None, log=print,
                 max_rounds=200, on_round=None):
    """跑到目标。返回 (ok, reason)。

    每轮:
      1. 读 DANGER.json, 按危险等级决定动作
      2. A* 规划到目标
      3. 取路径前 STEP_CELLS 格作为下一个中间点
      4. move_to 走过去
    """
    from ..run_route import move as M
    from ..common import flee as F, position

    g = grid or Grid()
    pl = planner or Planner(g)
    last_replan = 0.0
    battles = 0

    for rd in range(max_rounds):
        # 1) 危险检查
        lvl, kind, msg, action = check_danger()
        if lvl >= 3:
            raise StopRun("L3 %s: %s" % (kind, msg), action or "stop")
        if lvl == 2:
            if kind == "in_battle":
                battles += 1
                log("  [战斗%d] 逃跑" % battles)
                if battles > 3:
                    raise StopRun("战斗超过3次", "stop")
                F.flee()
                time.sleep(0.6)
                continue
            if kind == "pet_near":
                log("  [野怪] %s -> 侧移绕行" % msg)
                p = position()
                cx, cy = p.get("x") or 0, p.get("y") or 0
                want = math.degrees(math.atan2(target_xy[1]-cy, target_xy[0]-cx)) % 360
                side = (want + 90) % 360
                tx = cx + math.cos(math.radians(side)) * EVADE_OFFSET_CM
                ty = cy + math.sin(math.radians(side)) * EVADE_OFFSET_CM
                M.move_to(tx, ty, stop_dist=200, log=lambda *a: None, max_ms=6000)
                last_replan = 0   # 强制重规划
                continue
            if kind.startswith("stamina"):
                log("  [体力] %s -> %s" % (msg, action or "swim_to_shore"))
                raise StopRun(msg, action or "swim_to_shore")
            if kind in ("water_ahead", "cliff_ahead"):
                log("  [地形] %s -> 重规划" % msg)
                last_replan = 0
                continue

        # 2) 到达检测
        p = position()
        if not p.get("x"):
            time.sleep(0.5)
            continue
        cur = (p.get("x"), p.get("y"))
        dist = math.hypot(target_xy[0]-cur[0], target_xy[1]-cur[1])
        if dist < 800:
            return True, "到达 距%.0fm" % (dist/100)

        # 3) 规划
        need_replan = (time.time() - last_replan > REPLAN_COOLDOWN_S)
        # 远距离用分段 A*（单次搜索 1500m 会因启发式+分支爆展开数而失败）
        _d = math.hypot(target_xy[0]-cur[0], target_xy[1]-cur[1])
        if _d > 30000:
            from .astar import find_path_segmented
            path = find_path_segmented(g, cur, target_xy, seg_cm=60000.0,
                                       log=lambda *a: None)
        else:
            path = find_path_world(g, cur, target_xy)
        if not path:
            return False, "A* 失败(距 %.0fm, 可能跨域或不可达)" % (_d / 100.0)
        last_replan = time.time()
        wp = path.world(g)
        ni = min(STEP_CELLS, len(wp)-1)
        nx, ny = wp[ni]

        # 4) 移动
        moved, rest, itr = M.move_to(nx, ny, stop_dist=200,
                                     log=lambda *a: None, max_ms=10000)
        if on_round:
            on_round(rd, cur, dist, moved, lvl)
        if rd % 5 == 0:
            log("  轮%d 走%.0fm 距目标%.0fm 危险L%d" % (
                rd+1, moved/100, dist/100, lvl))

    return False, "轮次用尽"