"""传送点查询 —— teleport 模块内部。"""

import math

from ..common import get

from . import NODE_TYPES


def all_nodes():
    """该账号已知的全部传送点。"""
    d = get("/api/teleports")
    if isinstance(d, dict):
        for k in ("teleports", "nodes", "points", "items"):
            if isinstance(d.get(k), list):
                return d[k]
        return []
    return d if isinstance(d, list) else []


def node_type(cfg_id):
    """按 cfg_id 段位判断类型。"""
    cid = int(cfg_id or 0)
    for name, (lo, hi) in NODE_TYPES.items():
        if lo <= cid <= hi:
            return name
    return "other"


def nearby(x, y, radius=6000.0, node_type=None):
    """离 (x,y) 最近的传送点。"""
    cands = []
    for n in all_nodes():
        nx, ny = n.get("x"), n.get("y")
        if nx is None or ny is None:
            continue
        if node_type and node_type(n.get("cfgId") or n.get("cfg_id")) != node_type:
            continue
        d = math.hypot(nx - x, ny - y)
        if d <= radius:
            cands.append((d, n))
    cands.sort(key=lambda e: e[0])
    return cands[0][1] if cands else None