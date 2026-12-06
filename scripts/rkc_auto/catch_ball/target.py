"""目标选择 —— catch_ball 模块内部。

只用实时位置(服务端 wilds 接口), 按距离与新鲜度筛。
"""

import math

from ..common import position, wilds
from . import TARGET_FRESH_MS


def candidates(max_dist=15000.0, max_age_ms=TARGET_FRESH_MS, species=None):
    """返回 [{w, dist, angle}] 按距离升序。"""
    p = position()
    if not p.get("x"):
        return []
    cx, cy = p.get("x"), p.get("y")
    out = []
    for w in wilds():
        if (w.get("ageMs") or 10 ** 9) > max_age_ms:
            continue
        if species and (w.get("species") or "") != species:
            continue
        dx = (w.get("x") or 0) - cx
        dy = (w.get("y") or 0) - cy
        dist = math.hypot(dx, dy)
        if dist > max_dist:
            continue
        out.append({"w": w, "dist": dist,
                    "angle": math.degrees(math.atan2(dy, dx)) % 360})
    out.sort(key=lambda e: e["dist"])
    return out


def nearest(max_dist=15000.0, max_age_ms=TARGET_FRESH_MS, species=None):
    c = candidates(max_dist, max_age_ms, species)
    return c[0] if c else None