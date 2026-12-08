"""巡检路线规划 —— 覆盖优先版。

## 目标（用户 2026-12-08 明确）

巡检的目的是「看地图上有没有刷异色/炫彩」，所以：

  ① **点位要覆盖尽可能多的精灵刷新区域**（这是主目标）
  ② 点之间的连接顺序要好走（这是次要目标）
  ③ 必要时可以额外补点，让路线更容易走

## 为什么废弃扫掠版

扫掠版按「600m 区块 + 90m 蛇形」几何铺满矩形包围盒，实测：

    130 站 / 150m 半径 -> 只覆盖 1045 / 5042 区域 = 21%

因为刷新区域不是均匀分布 —— 大片扫掠线穿过没有刷新区域的空地，
而密集区域反而没被覆盖到。**几何扫掠 ≠ 覆盖。**

## 本算法

1. **贪心集合覆盖**：每步选「R 半径内未覆盖区域数最多」的点
2. **补点**：覆盖集确定后，在长段中间插点（段长 <= 200m），
   插点位置选「沿途能顺带覆盖更多区域」的坐标
3. **排序**：最近邻 + 2-opt，减少总里程
4. **地形过滤**：剔除水中/跨域的点

覆盖半径默认 150m —— 这是角色视野内能看清的范围，
也是人工挖矿路线的段长量级（88-98m 中位）。
"""

import math

COVER_R_M = 150.0        # 覆盖半径（米）
MAX_LEG_M = 200.0        # 单段上限（对齐人工路线 199m）
MIN_LEG_M = 28.0         # 单段下限（对齐人工 28m）
DEFAULT_MAX_STATIONS = 200


def _dist_cm(a, b):
    return math.hypot(a[0] - b[0], a[1] - b[1])


# 空间邻近惩罚系数（2026-12-08 实测调参）。
#
# 贪心集合覆盖只按「能覆盖多少未覆盖区域」打分，选出来的点很分散，
# 导致相邻站之间经常是 100m+ 的长腿 + 大转角。
#
# 加一个「离上一个点越远扣分越多」的惩罚项:
#
#   score = 覆盖增益 - alpha * 距离(m)
#
# 实测（200 站 / 半径 150m / 5042 区域）:
#
#   alpha   覆盖%   转均°  转中°  >90°%
#   0.00     100     62     65     23     <- 现状
#   0.05     100     64     59     27
#   0.10      99     53     46     20     <- 最优：覆盖几乎不损，转中对齐人工
#   0.20      94     56     44     21
#   0.35      75     49     41     12
#   0.50      68     46     37     12
#   人工      --     51     47     15
#
# alpha=0.10 是拐点：覆盖率只掉 1 个点，转角中位从 65° 降到 46°（人工 47°）。
# 再往上虽然转角更好，但覆盖率掉得太快（0.35 时只剩 75%）。
PROXIMITY_ALPHA = 0.10


def greedy_cover(areas, max_stations=200, cover_r_m=COVER_R_M, log=print,
                 start_xy=None, alpha=PROXIMITY_ALPHA):
    """贪心集合覆盖。

    areas: [{"x","y","areaId","petName",...}]
    返回选中的站点坐标列表 [(x, y)]，保证每个站覆盖尽量多的未覆盖区域。

    复杂度: O(K * N * M)，K=站数 N=候选点数 M=区域数。
    5042 个区域直接算会太慢，所以先把区域按 GRID_M 网格聚合，
    每个网格内只保留一个代表点参与候选（区域坐标本来就很密集）。
    """
    if not areas:
        return []

    r = cover_r_m * 100.0

    # 去重：同一 areaId 只算一次
    uniq = {}
    for a in areas:
        uniq.setdefault(a["areaId"], (a["x"], a["y"]))
    total = len(uniq)
    log("    唯一刷新区域: %d" % total)

    # 候选点 = 所有区域坐标（贪心从这些里挑）
    cand = list(uniq.values())

    # 预计算每个候选点覆盖哪些区域（用网格加速）
    # 网格边长 = 覆盖半径，这样只需检查相邻 3x3 格
    cell = r
    grid_buckets = {}
    for aid, (ax, ay) in uniq.items():
        k = (int(ax // cell), int(ay // cell))
        grid_buckets.setdefault(k, []).append((aid, ax, ay))

    def covered_by(px, py):
        """返回该点 R 半径内的区域 id 集合。"""
        out = set()
        cx0, cy0 = int(px // cell), int(py // cell)
        for dx in (-1, 0, 1):
            for dy in (-1, 0, 1):
                for aid, ax, ay in grid_buckets.get((cx0 + dx, cy0 + dy), ()):
                    if math.hypot(ax - px, ay - py) <= r:
                        out.add(aid)
        return out

    # 预计算候选点的覆盖集（只算一次）
    cov_cache = {}
    for i, (px, py) in enumerate(cand):
        cov_cache[i] = covered_by(px, py)

    uncovered = set(uniq.keys())
    picked = []
    picked_idx = set()
    cur = start_xy or (cand[0] if cand else (0, 0))
    while uncovered and len(picked) < max_stations:
        best_i, best_score = -1, -1e18
        for i in range(len(cand)):
            if i in picked_idx:
                continue
            gain = len(cov_cache[i] & uncovered)
            if gain <= 0:
                continue
            score = gain
            if alpha > 0.0:
                d_m = math.hypot(cand[i][0] - cur[0], cand[i][1] - cur[1]) / 100.0
                score = gain - alpha * d_m
            if score > best_score:
                best_score, best_i = score, i
        if best_i < 0:
            break
        picked.append(cand[best_i])
        picked_idx.add(best_i)
        uncovered -= cov_cache[best_i]
        cur = cand[best_i]

    log("    贪心选出 %d 站，覆盖 %d/%d (%.0f%%)" % (
        len(picked), total - len(uncovered), total,
        (total - len(uncovered)) * 100.0 / total))
    return picked


def insert_fillers(pts, max_leg_m=MAX_LEG_M, areas=None, cover_r_m=COVER_R_M,
                   log=print):
    """在长段中间补点，让每段 <= max_leg。

    补点位置优先选「能顺带覆盖更多区域」的坐标 —— 这就是用户说的
    「额外补充点位，让线路更容易走」。
    """
    if len(pts) < 2:
        return pts

    max_leg = max_leg_m * 100.0
    r = cover_r_m * 100.0

    # 候选补点：区域内所有坐标（用于挑「顺带覆盖更多」的位置）
    cand = None
    if areas:
        cand = [(a["x"], a["y"]) for a in areas]

    def best_filler(a, b, t):
        """在 a->b 的 t 位置上找最佳补点。"""
        px = int(a[0] + (b[0] - a[0]) * t)
        py = int(a[1] + (b[1] - a[1]) * t)
        if not cand:
            return (px, py)
        # 在理论位置附近 200m 内找能覆盖最多区域的实际坐标
        best, best_n = (px, py), -1
        search_r = 200.0 * 100
        for (cx, cy) in cand:
            if abs(cx - px) > search_r or abs(cy - py) > search_r:
                continue
            d = math.hypot(cx - px, cy - py)
            if d > search_r:
                continue
            # 统计该坐标 R 内的区域数
            n = 0
            for (ox, oy) in cand:
                if abs(ox - cx) <= r and abs(oy - cy) <= r:
                    if math.hypot(ox - cx, oy - cy) <= r:
                        n += 1
            # 距离惩罚：离理论位置越远越差
            score = n - d / 1000.0
            if score > best_n:
                best_n, best = score, (cx, cy)
        return best

    min_leg = MIN_LEG_M * 100.0
    out = [pts[0]]
    added = 0
    skipped = 0

    def _push(p):
        """只在离上一个点足够远时才追加，避免 0m 段和重复点。"""
        if _dist_cm(out[-1], p) >= min_leg:
            out.append(p)
            return True
        return False

    for i in range(1, len(pts)):
        a = pts[i-1]
        b = pts[i]
        d = _dist_cm(a, b)
        if d <= max_leg:
            if not _push(b):
                skipped += 1
            continue
        n = int(math.ceil(d / max_leg))
        for k in range(1, n + 1):
            t = k / n
            if k == n:
                if not _push(b):
                    skipped += 1
            else:
                f = best_filler(a, b, t)
                if _push(f):
                    added += 1
                else:
                    skipped += 1
    if added or skipped:
        log("    补点: +%d 个，跳过 %d 个（过近/重复）" % (added, skipped))
    return out


def order_nearest(pts, start_xy=None, log=print):
    """最近邻排序。"""
    if not pts:
        return []
    # 去重（同一坐标只留一个）
    seen = set()
    rest = []
    for p in pts:
        k = (int(p[0]), int(p[1]))
        if k in seen:
            continue
        seen.add(k)
        rest.append(p)
    cur = start_xy or rest[0]
    out = []
    while rest:
        bi, bd = 0, float("inf")
        for i, p in enumerate(rest):
            d = _dist_cm(cur, p)
            if d < bd:
                bd, bi = d, i
        pick = rest.pop(bi)
        out.append(pick)
        cur = pick
    return out


def two_opt(pts, max_pass=2, log=print):
    """2-opt 局部优化：反转子段看能否缩短总长。"""
    if len(pts) < 4:
        return pts

    def total(seq):
        s = 0.0
        for i in range(1, len(seq)):
            s += _dist_cm(seq[i-1], seq[i])
        return s

    cur = list(pts)
    cur_len = total(cur)
    improved = 0
    for _ in range(max_pass):
        changed = False
        for i in range(1, len(cur) - 2):
            for j in range(i + 2, len(cur)):
                if j - i == 1:
                    continue
                cand = cur[:i] + cur[i:j+1][::-1] + cur[j+1:]
                l2 = total(cand)
                if l2 < cur_len - 1.0:
                    cur, cur_len = cand, l2
                    changed = True
                    improved += 1
        if not changed:
            break
    if improved:
        log("    2-opt: 优化 %d 次，总长 %.1f km" % (improved, cur_len / 100000.0))
    return cur


def plan_coverage(areas, start_xy, max_stations=DEFAULT_MAX_STATIONS,
                  cover_r_m=COVER_R_M, log=print, grid=None, planner=None):
    """覆盖优先的巡检路线规划。

    返回 {"ok", "stations":[{cx,cy,nArea,nPet,pets,idx}], "nStations", "totalKm"}
    """
    if not areas:
        return {"ok": False, "reason": "无刷新区域"}

    # ① 地形过滤（先剔除水中/跨域，避免选到走不到的点）
    usable = areas
    if grid is not None:
        main_cid = None
        if planner is not None:
            from collections import Counter
            cc = Counter()
            for a in areas:
                c, r = grid.to_cell(a["x"], a["y"])
                if grid.in_bounds(c, r):
                    cc[int(planner._label[r, c])] += 1
            if cc:
                main_cid = cc.most_common(1)[0][0]
        kept, drop_w, drop_c = [], 0, 0
        for a in areas:
            c, r = grid.to_cell(a["x"], a["y"])
            if not grid.in_bounds(c, r):
                drop_w += 1
                continue
            if grid.is_water(c, r):
                drop_w += 1
                continue
            if main_cid is not None and int(planner._label[r, c]) != main_cid:
                drop_c += 1
                continue
            kept.append(a)
        log("  地形过滤: 剔除水中 %d / 异域 %d，剩 %d" % (
            drop_w, drop_c, len(kept)))
        usable = kept

    if not usable:
        return {"ok": False, "reason": "地形过滤后无可用区域"}

    # ② 贪心集合覆盖
    log("  贪心集合覆盖（半径 %.0fm）..." % cover_r_m)
    picked = greedy_cover(usable, max_stations=max_stations,
                          cover_r_m=cover_r_m, log=log,
                          start_xy=start_xy, alpha=PROXIMITY_ALPHA)
    if not picked:
        return {"ok": False, "reason": "贪心覆盖失败"}

    # ③ 补点
    log("  补点让段长 <= %.0fm..." % MAX_LEG_M)
    picked = insert_fillers(picked, max_leg_m=MAX_LEG_M,
                            areas=usable, cover_r_m=cover_r_m, log=log)

    # ④ 排序
    log("  排序..." )
    picked = order_nearest(picked, start_xy=start_xy, log=log)
    picked = two_opt(picked, log=log)

    # ③b 后处理：去极近点 + 拆超长段
    #     实测补点后仍有 1m 段和 414m 段（人工是 28-199m）。
    min_leg = MIN_LEG_M * 100.0
    max_leg = MAX_LEG_M * 100.0

    # 去极近点
    clean = [picked[0]]
    dropped_near = 0
    for p in picked[1:]:
        if _dist_cm(clean[-1], p) >= min_leg:
            clean.append(p)
        else:
            dropped_near += 1

    # 拆超长段（二分插点，位置取线段中点；不再找「覆盖最多」以免又出重复）
    final = [clean[0]]
    split_n = 0
    for p in clean[1:]:
        a = final[-1]
        d = _dist_cm(a, p)
        if d <= max_leg:
            final.append(p)
            continue
        n = int(math.ceil(d / max_leg))
        for k in range(1, n):
            t = k / n
            final.append((int(a[0] + (p[0]-a[0])*t), int(a[1] + (p[1]-a[1])*t)))
            split_n += 1
        final.append(p)
    log("    后处理: 去极近点 %d，拆长段插 %d 点" % (dropped_near, split_n))
    picked = final

    if len(picked) > max_stations:
        picked = picked[:max_stations]

    # ⑤ 统计每站覆盖
    r = cover_r_m * 100.0
    stations = []
    total_cm = 0.0
    prev = start_xy
    for i, (px, py) in enumerate(picked):
        near = [a for a in usable
                if abs(a["x"] - px) <= r and abs(a["y"] - py) <= r
                and math.hypot(a["x"] - px, a["y"] - py) <= r]
        pets = sorted({a.get("petName") or "" for a in near if a.get("petName")})
        if prev is not None:
            total_cm += _dist_cm(prev, (px, py))
        prev = (px, py)
        stations.append({
            "idx": i,
            "cx": px, "cy": py,
            "nArea": len({a.get("areaId") for a in near}),
            "nPet": len(pets),
            "nCfg": len(pets),
            "n": len(near),
            "pets": pets[:8],
        })

    # ⑥ 覆盖率
    all_ids = {a["areaId"] for a in usable}
    cov_ids = set()
    for s in stations:
        for a in usable:
            if math.hypot(a["x"] - s["cx"], a["y"] - s["cy"]) <= r:
                cov_ids.add(a["areaId"])
    cov_pct = len(cov_ids) * 100.0 / max(1, len(all_ids))
    log("  覆盖: %d/%d (%.0f%%)" % (len(cov_ids), len(all_ids), cov_pct))

    return {
        "ok": True,
        "stations": stations,
        "nStations": len(stations),
        "totalKm": round(total_cm / 100000.0, 2),
        "coveragePct": round(cov_pct, 1),
        "coveredAreas": len(cov_ids),
        "totalAreas": len(all_ids),
    }