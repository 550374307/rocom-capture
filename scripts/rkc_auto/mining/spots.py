"""采集点查询与选择 —— mining 模块内部。"""

import math

from ..common import get, position

from . import MAX_PARALLEL, PICK_RADIUS_M, RESERVE_RADIUS_M


def all_points(state=None):
    """全部采集点。state: None=全部, 0=未采集, 1=已采集。"""
    d = get("/api/script/gather_points")
    pts = d.get("points") or []
    if state is None:
        return pts
    return [p for p in pts if p.get("state") == state]


def by_name(name=None):
    """按资源名分组。"""
    d = get("/api/script/gather_points")
    out = {}
    for p in d.get("points") or []:
        nm = p.get("name") or ""
        out.setdefault(nm, []).append(p)
    if name:
        return out.get(name, [])
    return out


def pick_slots(count=MAX_PARALLEL, near=None, radius_m=3000.0, state=0):
    """挑最多 count 个采集位。near=(x,y) 时只取附近的。

    返回 [(point, distance_m)]。相互之间至少隔 RESERVE_RADIUS_M。
    """
    pts = all_points(state=state)
    if near:
        nx, ny = near
        pts = [p for p in pts
               if math.hypot((p.get("x") or 0) - nx, (p.get("y") or 0) - ny) <= radius_m * 100]
    pts.sort(key=lambda p: p.get("distMeters") or 0)
    chosen = []
    for p in pts:
        ok = True
        for c, _d in chosen:
            gap = math.hypot((p.get("x") or 0) - (c.get("x") or 0),
                            (p.get("y") or 0) - (c.get("y") or 0)) / 100.0
            if gap < RESERVE_RADIUS_M:
                ok = False
                break
        if ok:
            chosen.append((p, p.get("distMeters") or 0))
        if len(chosen) >= count:
            break
    return chosen