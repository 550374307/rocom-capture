"""路线规划：在可走区域内生成随机路线，并做连通性检查。

核心约束：
  1. 起终点必须在世界边界内
  2. 起终点必须在可走多边形内（不掉水里/不卡岩石）
  3. 两点连线不能穿过不可走区域（否则直线走会撞墙）
     做法：沿连线采样，任一点不可走则该段不可直连，需绕行

绕行策略（无完整导航网格时的近似）：
  在两点间插入若干「中转点」，中转点从可走多边形顶点中取，
  选能让路径尽量短且每段都可直连的组合（贪心）。
"""
import math
import random

from . import geo

SAMPLE_STEP = 150   # 连线采样步长（世界单位）


def segment_walkable(gm, a, b, step=SAMPLE_STEP):
    """判断 a->b 直线是否全程可走。"""
    d = geo.dist(a, b)
    n = max(1, int(d / step))
    for i in range(n + 1):
        t = i / float(n)
        x = a[0] + (b[0] - a[0]) * t
        y = a[1] + (b[1] - a[1]) * t
        if not gm.in_bounds(int(x), int(y)):
            return False
        if not gm.walkable(int(x), int(y)):
            return False
    return True


def random_walkable_point(gm, rng, near=None, radius=20000):
    """在可走区域内随机取一点；near 给定时在其附近取。"""
    if not gm.polygons:
        # 无多边形数据：退化为边界内随机
        x = rng.randint(gm.ox + 2000, gm.ox + gm.side - 2000)
        y = rng.randint(gm.oy + 2000, gm.oy + gm.side - 2000)
        return (x, y)

    for _ in range(200):
        if near and rng.random() < 0.7:
            # 在 near 附近找
            ang = rng.uniform(0, 2 * math.pi)
            r = rng.uniform(1000, radius)
            x = int(near[0] + r * math.cos(ang))
            y = int(near[1] + r * math.sin(ang))
            if gm.in_bounds(x, y) and gm.walkable(x, y):
                return (x, y)
        else:
            poly = rng.choice(gm.polygons)
            # 在多边形包围盒内取点再验证
            xs = [p[0] for p in poly]
            ys = [p[1] for p in poly]
            x = rng.randint(min(xs), max(xs))
            y = rng.randint(min(ys), max(ys))
            if gm.walkable(x, y):
                return (x, y)
    return None


def plan_route(gm, start, target, max_via=2):
    """规划从 start 到 target 的路径。返回点列表（不含 start）。

    直连可行就直接返回 [target]；否则尝试经由可走多边形顶点中转。
    """
    if segment_walkable(gm, start, target):
        return [target]

    # 收集候选中转点：可走多边形顶点中，距 start/target 都不太远的
    cands = []
    for poly in gm.polygons:
        for p in poly:
            d1 = geo.dist(start, p)
            d2 = geo.dist(p, target)
            if d1 + d2 < geo.dist(start, target) * 3.5 and d1 > 500 and d2 > 500:
                cands.append((d1 + d2, p))
    cands.sort(key=lambda x: x[0])
    cands = cands[:400]

    # 单中转点
    best = None
    for cost, via in cands:
        if segment_walkable(gm, start, via) and segment_walkable(gm, via, target):
            if best is None or cost < best[0]:
                best = (cost, via)
    if best:
        return [best[1], target]

    # 双中转点（贪心：先找能到 target 的第二个点）
    if max_via >= 2:
        for cost1, via1 in cands[:120]:
            if not segment_walkable(gm, start, via1):
                continue
            for cost2, via2 in cands[:120]:
                if geo.dist(via1, via2) > 15000:
                    continue
                if segment_walkable(gm, via1, via2) and segment_walkable(gm, via2, target):
                    return [via1, via2, target]

    # 都不可行：返回直线目标，由 mover 的绕障逻辑兜底
    return [target]


def generate_route(gm, start, n_points=4, rng=None, max_leg=15000):
    """生成一条随机路线（n_points 个航点）。"""
    rng = rng or random.Random()
    waypoints = []
    cur = start
    for _ in range(n_points):
        tgt = None
        for _try in range(30):
            t = random_walkable_point(gm, rng, near=cur, radius=max_leg)
            if t and geo.dist(cur, t) > 3000:
                tgt = t
                break
        if not tgt:
            break
        waypoints.append(tgt)
        cur = tgt
    return waypoints
