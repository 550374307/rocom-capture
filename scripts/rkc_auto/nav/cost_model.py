"""传送 vs 直接走 —— 时间/体力成本对比（用户 2026-12-08 要求）。

用户原话:
  「时间成本 就综合对比传送耗时和传送后移动到目标点的消耗,
   对比直接移动到目标点的消耗, 这个你需要规划好怎么处理」

模型:
  方案A 直接走:
    时间 = 路径长度 / 速度
    体力 = 沿途各模式消耗之和
  方案B 传送:
    时间 = 走到传送点 + 传送等待(实测约 17s) + 从落点走到目标
    体力 = 走到传送点 + 落点走到目标（传送本身不耗体力）
  选择: 综合 cost = 时间 + 体力净消耗 * 权重
  若某种方式的体力不够 -> 不可行
"""

import math

INF = float("inf")

# 传送耗时实测（TeleportFlow v3 文档: 均值 17.8s, 中位 16.3s）
TP_OVERHEAD_S = 17.0
# teleport_quick 实测更快（纯触摸点击），取 12s
TP_QUICK_S = 12.0

# 体力权重: 1 点体力 ≈ 多少秒的「时间价值」
STAMINA_WEIGHT_S = 0.02


def stamina_weight_for(ratio, handhold=False):
    """按体力余量动态给权重（用户 2026-12-08 要求）。

    逻辑:
      体力充裕 -> 时间优先, 权重低(0.02)
      体力中等 -> 平衡(0.2)
      体力危险 -> 保命优先, 权重高(0.8)
    牵手时体力基本不愁, 恒用低权重。
    """
    if handhold:
        return 0.02
    if ratio is None:
        return 0.2
    if ratio > 0.70:
        return 0.02
    if ratio > 0.30:
        return 0.2
    return 0.8


def path_cost(grid, path, stamina_left=None, handhold=False):
    """算一条路径的时间与体力成本。返回 dict。"""
    if not path:
        return None
    total_t = 0.0
    total_e = 0.0
    modes = {}
    prev = None
    for cell in path.cells:
        if prev is not None:
            r = grid.step_cost_detail(prev[0], prev[1], cell[0], cell[1],
                                      stamina_left=stamina_left,
                                      handhold=handhold,
                                      stamina_weight=0.0)
            if r is None:
                continue
            _, mode = r
            dist = grid.spacing
            sp = grid.SPEED_CMS.get(mode, 166.0)
            t = dist / max(1.0, sp)
            if handhold:
                rate = 10.0
            elif mode == "walk":
                rate = +12.0      # 走路恢复较慢
            else:
                rate = grid.RATE.get(mode, 0.0)
            total_t += t
            total_e += rate * t
            modes[mode] = modes.get(mode, 0) + 1
        prev = cell
    return {"time_s": total_t, "stamina_delta": total_e, "modes": modes}


def compare_walk_vs_teleport(grid, planner, cur_xy, target_xy, teleports,
                             stamina_left=None, handhold=False, log=print,
                             stamina_max=None):
    """对比「直接走」与「传送到最近点再走」。返回 (best, options)。

    teleports: [{"cfgId":..,"x":..,"y":..,"distMeters":..}]
    """
    from .astar import find_path_world
    from .grid import Grid

    # 动态权重
    _ratio = None
    if stamina_left is not None and stamina_max:
        _ratio = float(stamina_left) / float(stamina_max)
    W = stamina_weight_for(_ratio, handhold)
    log("  体力 %s/%s (%.0f%%) -> 权重 %.2f" % (
        stamina_left, stamina_max,
        (_ratio * 100) if _ratio is not None else -1, W))

    options = []

    # ── 方案A: 直接走 ──
    pa = find_path_world(grid, cur_xy, target_xy,
                         stamina_left=stamina_left, handhold=handhold)
    if pa:
        ca = path_cost(grid, pa, stamina_left, handhold)
        ca["name"] = "直接走"
        ca["composite"] = ca["time_s"] + max(0, ca["stamina_delta"]) * W
        options.append(ca)
    else:
        log("  直接走: 不可达")

    # ── 方案B: 传送到最近可用的几个点再走 ──
    cand = sorted(teleports, key=lambda t: t.get("distMeters", 9e9))[:5]
    for tp in cand:
        tpxy = (tp["x"], tp["y"])
        # 走到传送点
        p1 = find_path_world(grid, cur_xy, tpxy,
                             stamina_left=stamina_left, handhold=handhold)
        if not p1:
            continue
        c1 = path_cost(grid, p1, stamina_left, handhold)
        # 从落点走到目标（落点就是传送点位置）
        p2 = find_path_world(grid, tpxy, target_xy,
                             stamina_left=stamina_left, handhold=handhold)
        if not p2:
            continue
        c2 = path_cost(grid, p2, stamina_left, handhold)
        tot_t = c1["time_s"] + TP_QUICK_S + c2["time_s"]
        tot_e = c1["stamina_delta"] + c2["stamina_delta"]
        options.append({
            "name": "传送(cfg=%s)" % tp.get("cfgId"),
            "time_s": tot_t,
            "stamina_delta": tot_e,
            "composite": tot_t + max(0, tot_e) * W,
            "walk_to_tp_m": (c1["time_s"] * 166.0) / 100.0,
            "walk_from_tp_m": (c2["time_s"] * 166.0) / 100.0,
        })

    if not options:
        return None, []

    options.sort(key=lambda o: o["composite"])
    best = options[0]
    log("  方案对比（composite 越小越好, 单位≈秒）:")
    for o in options[:4]:
        log("    %-22s 时间%6.1fs 体力%+7.0f 综合%7.1f" % (
            o["name"], o["time_s"], o["stamina_delta"], o["composite"]))
    return best, options

# ══ 爬墙 vs 飞行 决策（用户 2026-12-08 第1/3点）═════════
#
# 用户: 「路线上是飞行还是爬墙，哪个更有性价比」
#
# 精确数据（climb-research 从 pak 逆向）:
#   攀爬: 90 cm/s, -20/秒（体力<300 时 -10/秒）
#   飞行: ~400 cm/s, -20/秒
#   => 攀爬每 cm 耗 0.222 体力, 飞行每 cm 耗 0.050 —— 攀爬贵 4.4 倍
#
# 但飞行有额外成本: 起飞需要足够高度、降落要找准、可能触发滑翔。
# 而攀爬有 45 秒上限(体力>=300) 且途中不恢复。
CLIMB_SPEED_CMS = 90.0
FLY_SPEED_CMS = 400.0
CLIMB_RATE = -20.0
FLY_RATE = -20.0
CLIMB_MAX_SECONDS = 45.0        # 体力>=300 时
FLY_TAKEOFF_S = 2.0             # 起飞准备（跳跃+展开）
FLY_LANDING_S = 1.5             # 降落对准


def choose_climb_or_fly(vertical_cm, stamina_left, stamina_max,
                        can_fly=True, handhold=False, log=None):
    """垂直距离该爬还是该飞。返回 dict。

    vertical_cm: 需要上升的高度（cm）
    stamina_left/max: 当前体力
    can_fly: 是否有飞行能力（召唤飞行坐骑等）
    """
    out = {"vertical_m": vertical_cm / 100.0}
    lg = log or (lambda *a: None)

    # ── 攀爬 ──
    ct = vertical_cm / CLIMB_SPEED_CMS
    # 体力<300(按1200基准算25%) 时消耗减半
    low = False
    if stamina_max:
        low = (float(stamina_left) / float(stamina_max) * 1200.0) < 300.0
    crate = CLIMB_RATE / 2.0 if low else CLIMB_RATE
    ce = crate * ct
    c_ok = (ct <= CLIMB_MAX_SECONDS * (2 if low else 1))
    c_ok = c_ok and (stamina_left + ce) >= 0
    out["climb"] = {"time_s": round(ct, 1), "stamina": round(ce),
                    "feasible": bool(c_ok),
                    "note": "超过45秒上限" if ct > CLIMB_MAX_SECONDS and not low else ""}

    # ── 飞行 ──
    if not can_fly:
        out["fly"] = {"feasible": False, "note": "无飞行能力"}
    else:
        ft = vertical_cm / FLY_SPEED_CMS + FLY_TAKEOFF_S + FLY_LANDING_S
        fe = FLY_RATE * ft
        f_ok = (stamina_left + fe) >= 0
        out["fly"] = {"time_s": round(ft, 1), "stamina": round(fe),
                      "feasible": bool(f_ok)}

    # ── 决策 ──
    cands = []
    if out["climb"]["feasible"]:
        cands.append(("climb", out["climb"]["time_s"], out["climb"]["stamina"]))
    if out["fly"].get("feasible"):
        cands.append(("fly", out["fly"]["time_s"], out["fly"]["stamina"]))
    if not cands:
        out["best"] = None
        out["reason"] = "两种方式体力都不够"
        lg("  垂直 %.1fm: 两种方式都不可行" % out["vertical_m"])
        return out

    W = stamina_weight_for(
        (float(stamina_left) / float(stamina_max)) if stamina_max else None,
        handhold)
    for name, t, e in cands:
        cands_score = [(n, tt, ee, tt + max(0, -ee) * W) for n, tt, ee in cands]
    cands_score.sort(key=lambda x: x[3])
    out["best"] = cands_score[0][0]
    out["weight"] = W
    lg("  垂直 %.1fm: 爬=%.1fs/%+d 飞=%.1fs/%+d -> 选 %s" % (
        out["vertical_m"],
        out["climb"]["time_s"], out["climb"]["stamina"],
        out["fly"].get("time_s", 0), out["fly"].get("stamina", 0),
        out["best"]))
    return out
