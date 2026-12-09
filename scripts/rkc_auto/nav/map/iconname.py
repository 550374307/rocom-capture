"""图标名字匹配：一次性检出屏幕所有魔力之源，匹配名字，直点真实像素。

YG 方案（2026-12-05）：
  截图 -> 模板匹配得所有图标像素坐标
       -> 点集配准得 S,uc,vc
       -> 把 43 个 POI 投影到屏幕，与检出图标一一配对 = 名字
       -> 直接点目标图标的真实像素

耗时：detect_icons 45ms + 配准 3ms + 配对 1ms
点击精度 = 图标检测中心精度（实测 ±2px）
"""
import sys
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from scipy.optimize import linear_sum_assignment
from .point_register import detect_icons, vote_register, refine_lsq, S_LIST

# 底图（供玩家中心先验解 S 用；与 map_ops.RUNTIME 同源）
RUNTIME_BASE = "D:/Portable/rkc_ctl/runtime/base_10003.png"
TEMPLATE = "D:/Portable/rkc_ctl/runtime/wm/Interestplace_Campinglan_png.webp"


def load_tpl():
    t = cv2.imread(TEMPLATE, cv2.IMREAD_UNCHANGED)
    return cv2.cvtColor(t[:, :, :3], cv2.COLOR_BGR2GRAY), t[:, :, 3]


def detect_all(img_bgr, thr=0.075, verbose=False):
    """检出屏幕上所有魔力之源图标像素坐标 [(cx,cy,diff)]。"""
    tg, ta = load_tpl()
    gray = cv2.cvtColor(img_bgr, cv2.COLOR_BGR2GRAY)
    pts = detect_icons(gray, tg, ta, scale=0.8, thr=thr)
    if len(pts) < 3:
        pts2 = detect_icons(gray, tg, ta, scale=1.0, thr=thr)
        if len(pts2) > len(pts):
            pts = pts2
            if verbose:
                print("      用 scale=1.0")
    return pts


def match_names(pois, img_bgr, max_dist=26.0, verbose=False, hint_uv=None):
    """把屏幕图标与 POI 名称配对。

    返回 dict: {
      'S','uc','vc','inlier',
      'icons': [{'px','py','diff','name','u','v','dist'}...],
      'unmatched_pois': [...]
    } 或 None
    """
    pts = detect_all(img_bgr, verbose=verbose)
    if len(pts) < 3:
        if verbose:
            print("      图标不足 3 个 (%d)" % len(pts))
        return None
    a_uv = np.array([[q["u"], q["v"]] for q in pois], float)
    b_px = np.array([[p[0], p[1]] for p in pts], float)

    # 有玩家中心先验时，不走投票枚举 S —— 直接用先验解 S。
    # 2026-12-09: 实测 4 个图标时 vote_register 给出 S=4794（错），
    # 而玩家中心 + 底图 NCC 给出 S=8234（对）。投票在点数少时会假峰。
    if hint_uv is not None:
        from .fast_locate import solve_S
        try:
            from .point_register import detect_icons as _di
            import cv2 as _cv2
            _g = _cv2.cvtColor(img_bgr, _cv2.COLOR_BGR2GRAY)
            _base = _cv2.imread(RUNTIME_BASE, _cv2.IMREAD_GRAYSCALE) if RUNTIME_BASE else None
            if _base is not None:
                _S, _ncc, _c = solve_S(_g, hint_uv, _base, feat="edge")
                if _S and _ncc >= 0.22:
                    if verbose:
                        print("      玩家中心先验: S=%.0f NCC=%.4f" % (_S, _ncc))
                    uc, vc, inl = refine_lsq(a_uv, b_px, _S, hint_uv[0], hint_uv[1], tol_px=60.0)
                    if inl >= 2:
                        res = (inl, _S, uc, vc)
                    else:
                        res = (inl, _S, hint_uv[0], hint_uv[1])
                else:
                    res = vote_register(a_uv, b_px, s_list=S_LIST, min_peak=2)
            else:
                res = vote_register(a_uv, b_px, s_list=S_LIST, min_peak=2)
        except Exception:
            res = vote_register(a_uv, b_px, s_list=S_LIST, min_peak=2)
    else:
        res = vote_register(a_uv, b_px, s_list=S_LIST, min_peak=2)
    if not res:
        if verbose:
            print("      配准失败")
        return None
    peak, S0, uc0, vc0 = res
    uc, vc, inl = refine_lsq(a_uv, b_px, S0, uc0, vc0)

    # 把每个 POI 投影到屏幕
    proj = np.stack([960 + (a_uv[:, 0] - uc) * S0,
                     540 + (a_uv[:, 1] - vc) * S0], axis=1)
    # 距离矩阵 (icons x pois)
    D = np.linalg.norm(b_px[:, None, :] - proj[None, :, :], axis=2)
    # 匈牙利算法做最优一一配对（只保留距离 <= max_dist 的）
    BIG = 1e6
    Dm = np.where(D <= max_dist, D, BIG)
    ri, ci = linear_sum_assignment(Dm)
    pairs = []
    for r, c in zip(ri, ci):
        if Dm[r, c] >= BIG:
            continue
        pairs.append({"px": float(b_px[r, 0]), "py": float(b_px[r, 1]),
                      "diff": float(pts[r][2]),
                      "name": pois[c].get("n") or "",
                      "u": float(a_uv[c, 0]), "v": float(a_uv[c, 1]),
                      "idx": int(c), "dist": float(Dm[r, c])})

    matched_idx = {p["idx"] for p in pairs}
    unmatched = [pois[i] for i in range(len(pois)) if i not in matched_idx]
    if verbose:
        print("      配准 S=%.0f uc=%.4f vc=%.4f 内点%d  配对%d/%d" % (
            S0, uc, vc, inl, len(pairs), len(pts)))
        for p in sorted(pairs, key=lambda z: z["dist"])[:6]:
            print("        %-22s (%4.0f,%4.0f) 偏%.1fpx diff=%.3f" % (
                p["name"][:20], p["px"], p["py"], p["dist"], p["diff"]))
    return {"S": S0, "uc": uc, "vc": vc, "inlier": inl,
            "icons": pairs, "unmatched_pois": unmatched,
            "n_detected": len(pts)}


def find_target(res, name=None, u=None, v=None, verbose=False):
    """在配对结果里找目标图标。优先精确名字，否则按 uv 最近。"""
    if not res:
        return None
    icons = res["icons"]
    if not icons:
        return None
    if name:
        for p in icons:
            if p["name"] == name:
                return p
    if u is not None and v is not None:
        best = min(icons, key=lambda z: (z["u"] - u) ** 2 + (z["v"] - v) ** 2)
        duv = ((best["u"] - u) ** 2 + (best["v"] - v) ** 2) ** 0.5
        if verbose:
            print("      按uv最近: %s 距%.5f uv (%.0fm)" % (
                best["name"][:20], duv, duv * 4080))
        if duv * 4080 <= 60:
            return best
    return None


if __name__ == "__main__":
    from .teleport_v3 import TeleportV3
    import time
    v = TeleportV3(verbose=False)
    img = v._frame()
    print("in_map:", v.in_map(), flush=True)
    t0 = time.time()
    res = match_names(v.mana, img, verbose=True)
    el = (time.time() - t0) * 1000
    print()
    print("耗时 %.0fms" % el, flush=True)
    if res:
        print("屏幕上有 %d 个魔力之源，配对 %d 个" % (
            res["n_detected"], len(res["icons"])), flush=True)
        print()
        print("全部配对:")
        for p in sorted(res["icons"], key=lambda z: z["name"]):
            print("  %-24s (%4.0f,%4.0f) 偏%.1fpx" % (
                p["name"][:22], p["px"], p["py"], p["dist"]), flush=True)