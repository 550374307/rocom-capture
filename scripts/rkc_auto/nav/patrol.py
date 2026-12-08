"""全图巡检 —— 扫描刷新点找异色/炫彩精灵。

用户需求(2026-12-08):
  「假设要跑全地图的野生精灵刷新点位, 来看当天是否刷新了野生的异色或者炫彩精灵,
   你能计算出最优点位或者路线吗」

数据基础:
  - /api/script/spawnpoints: 实测累积的刷新点（当前 424 个 / 100 种精灵）
  - /api/scan/plan: 贪心集合覆盖 + 最近邻 + 2-opt（TSP 近似）
  - AOI 0x0414 实时推送 NpcActor，含 GlassType/Mutation 字段

异色/炫彩判定（internal/scene/star.go 已实现）:
  MutationShiny = 1   -> IsShiny()   异色
  GlassType     = 1|2 -> 炫彩（1普通 2隐藏）

"""

import json
import math


def fetch_spawnpoints(min_count=1, scene=None, limit=2000):
    """拉刷新点库。返回 [{x,y,z,cfgId,name,count,...}]。"""
    from .. import common
    q = "/api/script/spawnpoints?limit=%d&min_count=%d" % (limit, min_count)
    if scene:
        q += "&scene=%d" % scene
    d = common.get(q)
    if not isinstance(d, dict):
        return []
    return d.get("points") or []


def fetch_scan_plan(radius_m=150, scene=None):
    """用服务端的最优覆盖规划。返回站点序列。"""
    from .. import common
    q = "/api/scan/plan?radius=%d" % radius_m
    if scene:
        q += "&scene=%d" % scene
    try:
        d = common.get(q)
        return d if isinstance(d, dict) else {}
    except Exception:
        return {}


def cluster_by_grid(points, cell_m=150.0):
    """自己算网格聚类（不依赖服务端 scan/plan）。

    返回 [{cx, cy, n, cfgIds, names}]，按覆盖点数降序。
    """
    cell = cell_m * 100.0
    buckets = {}
    for p in points:
        x, y = p.get("x"), p.get("y")
        if x is None or y is None:
            continue
        k = (int(x // cell), int(y // cell))
        b = buckets.setdefault(k, {"cx": 0, "cy": 0, "n": 0, "cfgIds": set(), "names": set()})
        b["cx"] += x
        b["cy"] += y
        b["n"] += 1
        if p.get("cfgId"):
            b["cfgIds"].add(p["cfgId"])
        if p.get("name"):
            b["names"].add(p["name"])
    out = []
    for b in buckets.values():
        if not b["n"]:
            continue
        out.append({
            "cx": b["cx"] // b["n"],
            "cy": b["cy"] // b["n"],
            "n": b["n"],
            "nCfg": len(b["cfgIds"]),
            "names": sorted(b["names"])[:5],
        })
    out.sort(key=lambda t: (-t["n"], -t["nCfg"]))
    return out


def order_stations(stations, start_xy=None):
    """最近邻排序（简单 TSP 近似）。返回排序后的站点。"""
    if not stations:
        return []
    rest = list(stations)
    if start_xy:
        cur = (start_xy[0], start_xy[1])
    else:
        cur = (rest[0]["cx"], rest[0]["cy"])
    out = []
    while rest:
        best = None
        for s in rest:
            d = math.hypot(s["cx"] - cur[0], s["cy"] - cur[1])
            if best is None or d < best[0]:
                best = (d, s)
        d, s = best
        out.append({**s, "legM": round(d / 100.0, 1)})
        cur = (s["cx"], s["cy"])
        rest.remove(s)
    return out


def plan_patrol(radius_m=150.0, start_xy=None, log=print):
    """生成全图巡检路线。返回 dict。"""
    log("拉刷新点库...")
    pts = fetch_spawnpoints()
    log("  %d 个刷新点" % len(pts))
    if not pts:
        return {"ok": False, "reason": "刷新点库为空"}

    log("按 %.0fm 网格聚类..." % radius_m)
    st = cluster_by_grid(pts, cell_m=radius_m)
    log("  %d 个站点" % len(st))

    log("最近邻排序...")
    seq = order_stations(st, start_xy)
    total_m = sum(s["legM"] for s in seq)
    log("  总里程 %.1f km" % (total_m / 1000.0))

    # 时间估算（377 cm/s 跑步）
    travel_s = total_m * 100.0 / 377.0
    dwell_s = len(seq) * 4.0
    log("  预计耗时 %.0f 分钟（移动 %.0f + 停留 %.0f）" % (
        (travel_s + dwell_s) / 60.0, travel_s / 60.0, dwell_s / 60.0))

    return {
        "ok": True,
        "radiusM": radius_m,
        "nPoints": len(pts),
        "nStations": len(seq),
        "totalKm": round(total_m / 1000.0, 2),
        "estMinutes": round((travel_s + dwell_s) / 60.0, 1),
        "stations": seq,
    }


def scan_shiny_from_wilds():
    """从当前 AOI 推送里找异色/炫彩。

    依赖抓包 /api/script/wilds 返回的字段（含 mutation/glassType/glassValue）。
    """
    from .. import common
    ws = common.wilds()
    hits = []
    for w in (ws or []):
        mut = w.get("mutation") or 0
        gt = w.get("glassType") or 0
        is_shiny = bool(mut & 1)
        is_glass = gt in (1, 2)
        if is_shiny or is_glass:
            hits.append({
                "species": w.get("species"),
                "lv": w.get("lv"),
                "x": w.get("x"), "y": w.get("y"), "z": w.get("z"),
                "shiny": is_shiny,
                "glassType": gt,
                "glassValue": w.get("glassValue"),
                "mutation": mut,
            })
    return hits


def plan_patrol_with_teleport(radius_m=150.0, start_xy=None, log=print,
                              tp_threshold_m=800.0):
    """带传送接驳的巡检路线。

    用户要求（2026-12-08）: 跑全图巡检要综合传送 vs 直走。
    策略: 相邻站距离 > tp_threshold_m 时，考虑用传送点接驳。
    """
    from .. import common
    base = plan_patrol(radius_m, start_xy, log)
    if not base.get("ok"):
        return base

    seq = base["stations"]
    try:
        tps = common.get("/api/script/teleports?account=" + common.account())
        if not isinstance(tps, list):
            tps = []
    except Exception:
        tps = []

    legs = []
    for i, st in enumerate(seq):
        d = st.get("legM", 0) * 100.0
        if d > tp_threshold_m * 100.0 and tps:
            best = None
            for tp in tps:
                dd = math.hypot(tp["x"] - st["cx"], tp["y"] - st["cy"])
                if best is None or dd < best[0]:
                    best = (dd, tp)
            if best and best[0] < d:
                legs.append({
                    "idx": i,
                    "mode": "teleport",
                    "tpCfg": best[1].get("cfgId"),
                    "tpXy": (best[1]["x"], best[1]["y"]),
                    "restM": round(best[0] / 100.0, 1),
                    "directM": round(d / 100.0, 1),
                })
                continue
        legs.append({"idx": i, "mode": "walk", "directM": round(d / 100.0, 1)})

    n_tp = sum(1 for l in legs if l["mode"] == "teleport")
    log("  其中 %d 段建议用传送" % n_tp)
    out = dict(base)
    out["legs"] = legs
    out["nTeleportLegs"] = n_tp
    return out


def rank_stations_by_yield(stations):
    """按「精灵种类数 * 点数」排序 —— 种类越多越可能出异色。"""
    return sorted(stations, key=lambda s: -(s.get("nCfg", 0) * s.get("n", 0)))



def filter_reachable(stations, grid, planner, cur_xy):
    """过滤出与当前位置同连通域、且有 A* 路径的站。

    2026-12-08 修复: 原来只按「种类*点数」排序, 结果排第一的站
    在另一个连通域(域1230), A* 永远失败, 巡检原地空转。
    """
    from .astar import find_path_world
    c, r = grid.to_cell(cur_xy[0], cur_xy[1])
    if not grid.in_bounds(c, r):
        return [], 0
    my_comp = int(planner._label[r, c])
    ok, bad = [], 0
    for st in stations:
        tc, tr = grid.to_cell(st["cx"], st["cy"])
        if not grid.in_bounds(tc, tr):
            bad += 1
            continue
        if int(planner._label[tr, tc]) != my_comp:
            bad += 1
            continue
        ok.append(st)
    return ok, bad


def sort_stations_reachable_first(stations, grid, planner, cur_xy):
    """两层排序: 先可达性过滤, 再按产出排序。"""
    ok, bad = filter_reachable(stations, grid, planner, cur_xy)
    if bad:
        print("  过滤掉 %d 个不可达站点（跨域/越界）" % bad)
    return sorted(ok, key=lambda s: -(s.get("nCfg", 0) * s.get("n", 0)))
