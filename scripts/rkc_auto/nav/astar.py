"""A* 栅格寻路。

为什么是 A* 而不是「15 米前瞻」:
  前瞻式导航(probe)只看前方 15m, 遇到「前方有墙但绕过去就能到」的情况会 abort。
  A* 在整张 2521x2395 的网格上全局搜索, 能规划出绕行几公里的路径。
  这是「汽车导航」与「碰到墙就停」的区别。

实现要点:
  - 8 邻域(允许斜走, 斜走代价 sqrt2 且检查两直角边都通, 避免穿墙角)
  - 启发函数: 欧氏距离(可采纳, 保证最优)
  - 代价: 平地 1, 陡坡加价, 水格 ×WATER_PENALTY
  - 大范围搜索用 numpy 预筛可通行位图, 单格判定走 Grid
"""

import heapq
import math

from .grid import Grid

# 本模块专属
MAX_EXPAND = 900000      # 单次搜索最多展开多少个节点(防卡死)
HEURISTIC_WEIGHT = 1.15  # 略加权 A* 换速度(路径可能非最优但更快)


class Path:
    def __init__(self, cells, cost, expanded):
        self.cells = cells          # [(c,r), ...] 含起终点
        self.cost = cost
        self.expanded = expanded

    def world(self, grid):
        return [grid.to_world(c, r) for c, r in self.cells]

    def length_cm(self, grid):
        tot = 0.0
        for i in range(1, len(self.cells)):
            c0, r0 = self.cells[i - 1]
            c1, r1 = self.cells[i]
            tot += math.hypot(c1 - c0, r1 - r0) * grid.spacing
        return tot

    def __repr__(self):
        return "<Path %d格 cost=%.1f>" % (len(self.cells), self.cost)


def find_path(grid, start_cell, goal_cell, avoid_water=True, max_expand=MAX_EXPAND,
              blocked=None, prefer=None):
    """A* 求路。返回 Path 或 None。

    start_cell / goal_cell 是 (col, row)。若终点不可站立会自动找最近可站立格。

    blocked: 已知阻挡格集合 {(col,row), ...}（2026-12-09 接入）。
      来源是客户端撞墙时上报的坐标（pipeline/block.go 的 blockedAt），
      经 /api/terrain/blocked 取回。此前 A* 完全不知道哪里撞过。
    """
    sc, sr = start_cell
    gc, gr = goal_cell

    _, _, goal_cell = _nearest_passable(grid, gc, gr, radius=12)
    scr, srr, start_cell = _nearest_passable(grid, sc, sr, radius=12)
    if goal_cell is None or start_cell is None:
        return None
    gc, gr = goal_cell
    sc, sr = start_cell

    if (sc, sr) == (gc, gr):
        return Path([(sc, sr)], 0.0, 1)

    # 8 邻域
    NB = ((1, 0, 1.0), (-1, 0, 1.0), (0, 1, 1.0), (0, -1, 1.0),
          (1, 1, 1.4142), (1, -1, 1.4142), (-1, 1, 1.4142), (-1, -1, 1.4142))

    def h(c, r):
        return math.hypot(c - gc, r - gr)

    open_heap = [(h(sc, sr), 0.0, (sc, sr))]
    gscore = {(sc, sr): 0.0}
    came = {}
    closed = set()
    expanded = 0

    while open_heap:
        _, g, cur = heapq.heappop(open_heap)
        if cur in closed:
            continue
        closed.add(cur)
        expanded += 1
        if expanded > max_expand:
            return None
        if cur == (gc, gr):
            cells = [cur]
            while cur in came:
                cur = came[cur]
                cells.append(cur)
            cells.reverse()
            return Path(cells, g, expanded)

        c0, r0 = cur
        for dc, dr, dist in NB:
            nc, nr = c0 + dc, r0 + dr
            if (nc, nr) in closed:
                continue
            # 撞过的点直接跳过（2026-12-09 接入）
            # 客户端撞墙上报的是约 5cm 精度的世界坐标，转到栅格后会命中
            # 相邻若干格；只要撞过一次就绕开。
            if blocked and (nc, nr) in blocked:
                continue
            step = grid.step_cost(c0, r0, nc, nr, avoid_water=avoid_water)
            if step is None:
                continue
            # 斜走要求两个直角邻也可通行(避免贴墙角穿过去)
            if dc != 0 and dr != 0:
                if grid.step_cost(c0, r0, c0 + dc, r0, avoid_water) is None:
                    continue
                if grid.step_cost(c0, r0, c0, r0 + dr, avoid_water) is None:
                    continue
            # prefer 折扣(2026-12-09): 别人走过 N 次的格子成本下降。
            # 系数 = 1/(1+min(visits,10)*0.15): visits=1->0.87, visits=10->0.40
            if prefer is not None:
                v = prefer.get((nc, nr), 0)
                if v > 0:
                    step = step / (1.0 + min(int(v), 10) * 0.15)
            ng = g + step * dist
            if ng < gscore.get((nc, nr), 1e18):
                gscore[(nc, nr)] = ng
                came[(nc, nr)] = cur
                heapq.heappush(open_heap, (ng + h(nc, nr) * HEURISTIC_WEIGHT, ng, (nc, nr)))

    return None


def _nearest_passable(grid, c, r, radius=12):
    """找离 (c,r) 最近的可站立格。返回 (dc, dr, cell) 或 (0,0,None)。"""
    if grid.passable(c, r):
        return 0, 0, (c, r)
    for rad in range(1, radius + 1):
        for dc in range(-rad, rad + 1):
            for dr in range(-rad, rad + 1):
                if max(abs(dc), abs(dr)) != rad:
                    continue
                nc, nr = c + dc, r + dr
                if grid.passable(nc, nr):
                    return dc, dr, (nc, nr)
    return 0, 0, None


def find_path_world(grid, start_xy, goal_xy, avoid_water=True, max_expand=MAX_EXPAND,
                    blocked=None, prefer=None):
    """世界坐标(cm)版。返回 Path 或 None。"""
    return find_path(grid, grid.to_cell(*start_xy), grid.to_cell(*goal_xy),
                     avoid_water=avoid_water, max_expand=max_expand,
                     blocked=blocked, prefer=prefer)

def find_path_segmented(grid, start_xy, goal_xy, seg_cm=60000.0, avoid_water=True,
                        log=None):
    """长距离寻路: 先按直线切成 seg_cm 的分段, 逐段 A*。

    为什么需要: 单次 A* 搜 4km 会展开上百万节点(实测 20s 超时)。
    切成 600m 一段后每段只需几千节点, 总耗时反而更低。
    代价是路径不再是全局最优, 但对跑图足够 —— 每段仍是局部最优。

    段内失败时(地形阻断)返回已走到的位置, 由调用方决定跳过还是绕行。
    """
    lg = log or (lambda *x: None)
    sx, sy = start_xy
    gx, gy = goal_xy
    total = math.hypot(gx - sx, gy - sy)
    if total <= seg_cm:
        return find_path_world(grid, start_xy, goal_xy, avoid_water=avoid_water)

    nseg = int(math.ceil(total / seg_cm))
    all_cells = []
    cur = (sx, sy)
    for i in range(nseg):
        t = min(1.0, (i + 1) / float(nseg))
        wp = (sx + (gx - sx) * t, sy + (gy - sy) * t)
        if i == nseg - 1:
            wp = (gx, gy)
        p = find_path_world(grid, cur, wp, avoid_water=avoid_water)
        if p is None:
            lg("    分段 %d/%d 失败 (%d,%d)->(%d,%d)" % (i + 1, nseg, cur[0], cur[1], wp[0], wp[1]))
            if not all_cells:
                return None
            bp = Path(all_cells, 0.0, 0)
            return bp
        lg("    分段 %d/%d: %d格" % (i + 1, nseg, len(p.cells)))
        all_cells.extend(p.cells[1:] if all_cells else p.cells)
        cur = wp
    return Path(all_cells, 0.0, 0)


def path_fall_risk(grid, path, death_cm=4700.0, hurt_cm=1500.0):
    """检查一条路径的最大连续下坡落差（2026-12-09 接入）。

    为什么要做: A* 逐步搜索时单步落差都很小，但**连续下坡累积**起来
    可能到 40m+ —— 那就是摔死。单步惩罚抓不到这种情况。

    依据 gamedata/falldamage.go 的实测模型:
      落差 < 15m   不扣血
      >= 47m       扣满 6 = 摔死

    返回 (max_drop_cm, risk)：
      risk = 'death'  >= death_cm（会摔死）
             'hurt'    >= hurt_cm（会扣血）
             'ok'      安全
    """
    if not path or not path.cells:
        return 0.0, 'ok'
    zs = []
    for c, r in path.cells:
        z = grid.height(c, r)
        zs.append(z)

    best = 0.0
    peak = None
    for z in zs:
        if z is None:
            continue
        if peak is None or z > peak:
            peak = z
        drop = peak - z
        if drop > best:
            best = drop

    if best >= death_cm:
        return best, 'death'
    if best >= hurt_cm:
        return best, 'hurt'
    return best, 'ok'
