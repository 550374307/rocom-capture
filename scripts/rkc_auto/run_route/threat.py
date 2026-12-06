"""威胁感知 —— run_route 模块内部。

野生精灵在近距离会自动触发战斗(进战斗就丢出精灵/被打)。
本模块在跑图途中持续检测威胁并给出绕行方向。
"""

import math

from ..common import position, wilds

from . import THREAT_RADIUS, THREAT_FRESH_MS


def threats(radius=THREAT_RADIUS, max_age_ms=THREAT_FRESH_MS):
    """返回半径内的威胁野怪 [{w, dist, angle}]。"""
    p = position()
    if not p.get("x"):
        return []
    cx, cy = p.get("x"), p.get("y")
    out = []
    for w in wilds():
        if (w.get("ageMs") or 10 ** 9) > max_age_ms:
            continue
        dx = (w.get("x") or 0) - cx
        dy = (w.get("y") or 0) - cy
        dist = math.hypot(dx, dy)
        if dist <= radius:
            out.append({"w": w, "dist": dist,
                        "angle": math.degrees(math.atan2(dy, dx)) % 360})
    out.sort(key=lambda e: e["dist"])
    return out


def clear(radius=THREAT_RADIUS, max_age_ms=THREAT_FRESH_MS):
    """附近是否已无威胁。"""
    return len(threats(radius, max_age_ms)) == 0


def evade_side(target_angle, threats_list=None):
    """建议的绕行方向: 目标方向 ±90 度, 取离威胁更远的一侧。返回角度。"""
    ts = threats_list if threats_list is not None else threats()
    if not ts:
        return target_angle
    left = (target_angle + 90) % 360
    right = (target_angle - 90) % 360
    def risk(angle):
        r = 0.0
        for t in ts:
            d = abs(((t["angle"] - angle + 180) % 360) - 180)
            r += max(0.0, 1.0 - d / 90.0) * (1.0 - t["dist"] / max(THREAT_RADIUS, 1))
        return r
    return left if risk(left) <= risk(right) else right

def path_clear(tx, ty, look_cm=2600.0, radius=THREAT_RADIUS):
    """路径预判: 沿目标方向前方 look_cm 内是否有威胁。

    返回 (clear, blocker) —— blocker 是最近的那只威胁。
    """
    p = position()
    if not p.get("x"):
        return True, None
    cx, cy = p.get("x"), p.get("y")
    ang = math.degrees(math.atan2(ty - cy, tx - cx)) % 360
    step = 200.0
    n = int(look_cm / step)
    for i in range(1, n + 1):
        px = cx + math.cos(math.radians(ang)) * step * i
        py = cy + math.sin(math.radians(ang)) * step * i
        for w in wilds():
            if (w.get("ageMs") or 10 ** 9) > THREAT_FRESH_MS:
                continue
            d = math.hypot((w.get("x") or 0) - px, (w.get("y") or 0) - py)
            if d <= radius:
                return False, w
    return True, None


def nearest_threat_dir():
    """最近威胁的方向(度)。无威胁返回 None。"""
    ts = threats()
    if not ts:
        return None
    return ts[0]["angle"]