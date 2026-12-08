"""路线规划器 —— 把航点序列变成可达的路径段。

三层策略:
  1. 连通性预检: 用泛洪连通域判断起终点是否同域, 不同域直接跳过(不浪费搜索)
  2. 分段 A*: 超过 seg_cm 的长路径切成多段, 每段独立 A*, 避免搜索爆炸
  3. 不可达跳过: 航点不可达时记录并跳到下一个, 不中断整条路线

实测背景(2026-12-07):
  - 2521x2395 网格, 90.1% 格可通行
  - 单次 A* 45m 路径: 0.002s / 17 节点
  - 4km 单次 A*: 展开百万节点 / 20s 超时 —— 必须分段
  - 实测航点 19->20 不可达: 两格分属不同连通域(被陡坡隔离), 不是 bug
"""

import math
from collections import deque

import numpy as np

from .astar import _nearest_passable, find_path_world, path_fall_risk, Path

SEG_CM = 80000.0        # 分段长度(800m)。实测 600~1000m 之间最优


class Planner:
    """基于栅格地图的路线规划器。"""

    def __init__(self, grid):
        self.grid = grid
        self._ok = None
        self._label = None
        self._nlabel = 0
        self._build_passable()
        self._build_labels()

    def _build_passable(self):
        """预计算可通行位图(相邻高差 <= JUMP_MAX_CM)。

        为什么用 JUMP_MAX_CM 而不是 CLIMB_STEP_CM:
          连通性预检必须比 A* 宽松 —— 否则会出现「预检说连通, A* 找不到路」。
          JUMP_MAX_CM(160cm) 是「跳一下能过去」的上限, A* 再用两档代价细分。

        【2026-12-09 修复】此前引用 MAX_STEP_CM, 但该常量在改成两档判定时
        已被删除 —— Planner 一初始化就 ImportError。这里补上, 改用 JUMP_MAX_CM。
        """
        from .grid import JUMP_MAX_CM
        z = self.grid.z
        valid = self.grid.valid
        dz_x = np.zeros_like(z, dtype=np.float32)
        dz_y = np.zeros_like(z, dtype=np.float32)
        dz_x[:, 1:] = np.abs(np.diff(z, axis=1))
        dz_y[1:, :] = np.abs(np.diff(z, axis=0))
        self._ok = valid & (dz_x <= JUMP_MAX_CM) & (dz_y <= JUMP_MAX_CM)

    def _build_labels(self):
        """预计算全图连通域标记。

        为什么不用 BFS 现算: 实测主大陆连通域有 490 万格,
        BFS 泛洪 200 万格还跑不完(1.5s 仍在跑)。
        一次性标完(约 1~2s)之后, 可达性判断就是 O(1) 查表。
        """
        import numpy as np
        from collections import deque
        ok = self._ok
        H, W = ok.shape
        lab = np.zeros((H, W), dtype=np.int32)
        n = 0
        # 逐行扫描找种子, 再 BFS 标记(避免递归爆栈)
        flat = ok.ravel()
        for start in range(flat.size):
            if not flat[start] or lab.reshape(-1)[start]:
                continue
            n += 1
            sr, sc = divmod(start, W)
            lab[sr, sc] = n
            q = deque([(sc, sr)])
            while q:
                c, r = q.popleft()
                for dc, dr in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                    nc, nr = c + dc, r + dr
                    if 0 <= nc < W and 0 <= nr < H and ok[nr, nc] and not lab[nr, nc]:
                        lab[nr, nc] = n
                        q.append((nc, nr))
        self._label = lab
        self._nlabel = n

    def same_component(self, a_xy, b_xy):
        """两点是否在同一连通域(O(1))。返回 (同类?, 域A, 域B)。"""
        g = self.grid
        ac, ar = g.to_cell(*a_xy)
        bc, br = g.to_cell(*b_xy)
        _, _, a2 = _nearest_passable(g, ac, ar, radius=15)
        _, _, b2 = _nearest_passable(g, bc, br, radius=15)
        if a2 is None or b2 is None:
            return False, -1, -1
        la = int(self._label[a2[1], a2[0]])
        lb = int(self._label[b2[1], b2[0]])
        return (la == lb and la != 0), la, lb

    def reachable(self, a_xy, b_xy, max_cells=800000):
        """A 能否走到 B。先用连通域 O(1) 判定, 不同域直接返回 False。"""
        same, la, lb = self.same_component(a_xy, b_xy)
        if not same:
            return False, "连通域不同(A=%d B=%d)" % (la, lb)
        return True, "连通域 %d" % la

    def _reachable_bfs(self, a_xy, b_xy, max_cells=800000):
        """旧实现: 局部泛洪(保留作对照)。"""
        g = self.grid
        ac, ar = g.to_cell(*a_xy)
        bc, br = g.to_cell(*b_xy)
        _, _, a2 = _nearest_passable(g, ac, ar, radius=15)
        _, _, b2 = _nearest_passable(g, bc, br, radius=15)
        if a2 is None or b2 is None:
            return False, "端点无可行格"
        ac, ar = a2
        bc, br = b2
        ok = self._ok
        H, W = ok.shape
        seen = np.zeros((H, W), dtype=bool)
        q = deque([(ac, ar)])
        seen[ar, ac] = True
        cnt = 0
        while q and cnt < max_cells:
            c, r = q.popleft()
            cnt += 1
            if c == bc and r == br:
                return True, "连通"
            for dc, dr in ((1, 0), (-1, 0), (0, 1), (0, -1)):
                nc, nr = c + dc, r + dr
                if 0 <= nc < W and 0 <= nr < H and ok[nr, nc] and not seen[nr, nc]:
                    seen[nr, nc] = True
                    q.append((nc, nr))
        if cnt >= max_cells:
            return None, "搜索超限(%d 格)" % cnt
        return False, "不连通(泛洪 %d 格后耗尽)" % cnt

    def plan_leg(self, a_xy, b_xy, log=None, blocked=None):
        """规划 A->B。返回 (Path|None, 说明)。"""
        lg = log or (lambda *x: None)
        ok, why = self.reachable(a_xy, b_xy)
        if ok is False:
            return None, why
        d = math.hypot(b_xy[0] - a_xy[0], b_xy[1] - a_xy[1])
        if d <= SEG_CM:
            p = find_path_world(self.grid, a_xy, b_xy, blocked=blocked)
            if not p:
                return None, "A*失败"
            # 落差风险检查（2026-12-09 接入）
            drop, risk = path_fall_risk(self.grid, p)
            if risk == "death":
                lg("  ⚠ 路径落差 %.1fm，会摔死，拒绝" % (drop/100))
                return None, "落差%.0fm摔死" % (drop/100)
            note = "A* %d格" % len(p.cells)
            if risk == "hurt":
                note += " (落差%.0fm会扣血)" % (drop/100)
                lg("  ⚠ 路径落差 %.1fm，会扣血，尝试绕行" % (drop/100))
                # 尝试用更大的过渡罚重算
                p2 = find_path_world(self.grid, a_xy, b_xy, blocked=blocked,
                                     avoid_water=True)
                if p2 is not None and p2 is not p:
                    d2, r2 = path_fall_risk(self.grid, p2)
                    if r2 != "hurt" and r2 != "death":
                        note = "A* %d格 (绕开落差)" % len(p2.cells)
                        p = p2
            return p, note
        n = int(math.ceil(d / SEG_CM))
        cells = []
        cur = a_xy
        for i in range(n):
            t = min(1.0, (i + 1) / float(n))
            wp = (a_xy[0] + (b_xy[0] - a_xy[0]) * t, a_xy[1] + (b_xy[1] - a_xy[1]) * t)
            if i == n - 1:
                wp = b_xy
            p = find_path_world(self.grid, cur, wp, blocked=blocked)
            if p is None:
                if not cells:
                    return None, "第%d段失败" % (i + 1)
                return Path(cells, 0.0, 0), "走到第%d段后受阻" % i
            cells.extend(p.cells[1:] if p.cells else [])
            cur = wp
        full = Path(cells, 0.0, 0)
        # 分段路径也要查落差（2026-12-09）
        # 单段落差小但连续下坡会累积。
        drop, risk = path_fall_risk(self.grid, full)
        if risk == "death":
            lg("  ⚠ 分段路径落差 %.1fm，会摔死" % (drop/100))
            return None, "落差%.0fm摔死" % (drop/100)
        note = "分段%d段" % n
        if risk == "hurt":
            note += " (落差%.0fm会扣血)" % (drop/100)
            lg("  ⚠ 分段路径落差 %.1fm，会扣血" % (drop/100))
        return full, note

    def plan_route(self, start_xy, waypoints, log=None, account=None):
        """规划整条路线。返回 (legs, skipped)。"""
        lg = log or print
        # 拉一次阻挡点，整条路线共用（避免每个航点都请求）
        blocked = blocked_cells(account, grid=self.grid)
        if blocked:
            lg('  已知阻挡格 %d 个，A* 将绕开' % len(blocked))
        legs = []
        skipped = []
        cur = start_xy
        for i, wp in enumerate(waypoints):
            tgt = (float(wp["x"]), float(wp["y"])) if isinstance(wp, dict) else tuple(wp)
            p, why = self.plan_leg(cur, tgt, log=lg, blocked=blocked)
            if p is None:
                lg("  航点%d 跳过: %s" % (i + 1, why))
                skipped.append((i, tgt, why))
                continue
            lg("  航点%d 规划: %s, %d格 %.1fm" % (
                i + 1, why, len(p.cells), p.length_cm(self.grid) / 100.0))
            legs.append({"from": cur, "to": tgt, "path": p, "note": why})
            cur = tgt
        return legs, skipped


# ── 阻挡点接入（2026-12-09）──────────────────────

def blocked_cells(account=None, radius_cm=200.0, grid=None):
    """从服务端拉已知阻挡点，转成栅格集合供 A* 绕开。

    来源: GET /api/terrain/blocked → 客户端撞墙时上报的世界坐标。
    此前 A* 完全不知道哪里撞过，会反复规划同一条撞墙路线。

    radius_cm: 每个阻挡点周围一并标记的半径。
      客户端上报精度约 5cm，但实际障碍有体积，标 200cm（一格）比较稳。

    返回 {(col,row), ...}，失败返回空集。
    """
    from .. import common
    g = grid
    if g is None:
        try:
            g = Grid()
        except Exception:
            return set()

    try:
        path = '/api/terrain/blocked'
        if account:
            path += '?account=' + account
        d = common.get(path) or {}
    except Exception:
        return set()

    pts = d.get('points') or []
    out = set()
    r = int(max(1, radius_cm / g.spacing))
    for pt in pts:
        x, y = pt.get('x'), pt.get('y')
        if x is None or y is None:
            continue
        c0, r0 = g.to_cell(x, y)
        for dc in range(-r, r + 1):
            for dr in range(-r, r + 1):
                out.add((c0 + dc, r0 + dr))
    return out


# ============================================================
# 传送接驳规划(2026-12-09 由 B 会话并入)
# 场景: A 和 B 在**不同连通域**(隔海/隔山), 直接 A* 无解。
# 方案: 找与 A 同域的传送点 t1, 与 B 同域的 t2, 走->传->走。
# ============================================================

class TransferLeg:
    """一段需要传送接驳的路径。"""

    def __init__(self, walk1, t1, t2, walk2):
        self.walk1 = walk1      # Path: 起点 -> 传送点1
        self.t1 = t1            # (x, y) 传送点1
        self.t2 = t2            # (x, y) 传送点2
        self.walk2 = walk2      # Path: 传送点2 -> 目标

    def describe(self):
        return "走%.0fm -> 传(%.0f,%.0f)->(%.0f,%.0f) -> 走%.0fm" % (
            (self.walk1.length_cm(self._g) / 100.0) if self.walk1 else 0,
            self.t1[0], self.t1[1], self.t2[0], self.t2[1],
            (self.walk2.length_cm(self._g) / 100.0) if self.walk2 else 0)


def plan_with_transfer(planner, a_xy, b_xy, teleports, log=None):
    """规划 A->B, 允许用传送点接驳。

    teleports: [(cfg_id, x, y), ...] 可用传送点
    返回 (Path | TransferLeg | None, 说明)。
    """
    lg = log or (lambda *x: None)
    g = planner.grid

    # 1) 直接连通?
    same, la, lb = planner.same_component(a_xy, b_xy)
    if same:
        ok, why = planner.reachable(a_xy, b_xy)
        if ok is not False:
            p = find_path_world(g, a_xy, b_xy)
            return p, ("直接 A* %d格" % len(p.cells)) if p else "A* 失败"

    lg("    连通域不同(A=%d B=%d), 尝试传送接驳" % (la, lb))

    # 2) 找与 A 同域的传送点 / 与 B 同域的传送点
    def comp_of(xy):
        c, r = g.to_cell(*xy)
        dc, dr, cell = _nearest_passable(g, c, r, radius=15)
        if cell is None:
            return -1
        return int(planner._label[cell[1], cell[0]])

    lb_now = comp_of(b_xy)
    cand_a = []   # 与 A 同域, 按距离排序
    cand_b = []
    for cfg, tx, ty in teleports:
        tc = comp_of((tx, ty))
        if tc <= 0:
            continue
        da = math.hypot(tx - a_xy[0], ty - a_xy[1])
        if tc == la:
            cand_a.append((da, cfg, tx, ty))
        if tc == lb_now:
            cand_b.append((math.hypot(tx - b_xy[0], ty - b_xy[1]), cfg, tx, ty))

    cand_a.sort()
    cand_b.sort()
    if not cand_a or not cand_b:
        return None, "无匹配传送点(A侧%d个 B侧%d个)" % (len(cand_a), len(cand_b))

    # 3) 试最近的几个组合
    for da, cfg1, t1x, t1y in cand_a[:4]:
        for db, cfg2, t2x, t2y in cand_b[:4]:
            if cfg1 == cfg2:
                continue   # 同一个传送点没意义
            pw1 = find_path_world(g, a_xy, (t1x, t1y))
            if pw1 is None:
                continue
            pw2 = find_path_world(g, (t2x, t2y), b_xy)
            if pw2 is None:
                continue
            leg = TransferLeg(pw1, (t1x, t1y), (t2x, t2y), pw2)
            leg._g = g
            return leg, "传送接驳: 走到(%.0f,%.0f) -> 传 -> 从(%.0f,%.0f)走" % (
                t1x, t1y, t2x, t2y)

    return None, "传送接驳也失败(试了 %d x %d 组合)" % (
        min(4, len(cand_a)), min(4, len(cand_b)))