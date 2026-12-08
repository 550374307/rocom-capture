"""点集配准：用全量 POI 的 uv（a）+ 截图检出的图标像素（b）求 (uc, vc, S)。

核心思路（YG 2026-12-05）：
  a = 解包数据的全量 POI uv（精确）
  b = 截图里 cv2 模板匹配检出的高置信图标像素坐标
  b 是 a 的子集（屏幕上只能看到视口内的一部分）
  地图轴对齐，故只有 (S, uc, vc) 三个未知量
  对每个 (b点, a点, S) 组合投票得 (uc, vc)，票数最多者即解

实测（2026-12-05）：
  MapCalib（底图 NCC）  uc=0.6199 vc=0.5564 内点106  4.68s
  点集配准             uc=0.6190 vc=0.5570          1.2s（20档）
  差异 2px；单档 S 约 60ms
"""
import numpy as np
import cv2


# 20 档缩放常数（实测：S_i = 114.68 * (21.8 + 5i)）
S_LIST = [round(114.68 * (21.8 + 5 * i), 1) for i in range(20)]
S_MIN = S_LIST[0]     # 2500


def detect_icons(gray, tpl_gray, tpl_alpha, scale=0.8, thr=0.065,
                 x_range=(340, 1185), y_range=(160, 1040), nms=15):
    """在灰度图上检出某图标的所有高置信位置。

    返回 [(cx, cy, diff), ...] 按 diff 升序。diff 越小越可信。
    """
    tw = int(tpl_gray.shape[1] * scale)
    th = int(tpl_gray.shape[0] * scale)
    if tw < 8 or th < 8 or gray.shape[0] < th or gray.shape[1] < tw:
        return []
    t = cv2.resize(tpl_gray, (tw, th), interpolation=cv2.INTER_AREA)
    m = (cv2.resize(tpl_alpha, (tw, th), interpolation=cv2.INTER_NEAREST) > 128)
    m = m.astype(np.uint8)
    if m.sum() < 50:
        return []
    res = cv2.matchTemplate(gray, t, cv2.TM_SQDIFF_NORMED, mask=m)
    res = np.nan_to_num(res, nan=1.0, posinf=1.0)
    ys, xs = np.where(res < thr)
    pts = []
    for (yy, xx) in zip(ys, xs):
        cx, cy = int(xx + tw // 2), int(yy + th // 2)
        if not (x_range[0] < cx < x_range[1] and y_range[0] < cy < y_range[1]):
            continue
        if any(abs(cx - p[0]) < nms and abs(cy - p[1]) < nms for p in pts):
            continue
        pts.append((cx, cy, float(res[yy, xx])))
    pts.sort(key=lambda z: z[2])
    return pts


def vote_register(a_uv, b_px, s_list=None, bin_uv=0.0035, min_peak=3):
    """投票法求 (uc, vc, S)。

    a_uv: (N,2) 全量 POI 的 (u, v)
    b_px: (M,2) 检出的像素坐标 (x, y)
    返回 (peak, S, uc, vc) 或 None
    """
    if len(a_uv) == 0 or len(b_px) == 0:
        return None
    a_uv = np.asarray(a_uv, dtype=np.float64)
    b_px = np.asarray(b_px, dtype=np.float64)
    best = None
    for S in (s_list or S_LIST):
        S = float(S)
        n = len(b_px) * len(a_uv)
        if n > 40000:      # 防爆内存：抽样
            idx_b = np.linspace(0, len(b_px) - 1, min(len(b_px), 25)).astype(int)
            idx_a = np.linspace(0, len(a_uv) - 1, min(len(a_uv), 60)).astype(int)
        else:
            idx_b = np.arange(len(b_px))
            idx_a = np.arange(len(a_uv))
        bb = b_px[idx_b]
        aa = a_uv[idx_a]
        uc = (aa[None, :, 0] - (bb[:, None, 0] - 960.0) / S).ravel()
        vc = (aa[None, :, 1] - (bb[:, None, 1] - 540.0) / S).ravel()
        # 合法范围过滤
        k = (uc > -0.5) & (uc < 1.5) & (vc > -0.5) & (vc < 1.5)
        if not k.any():
            continue
        uc, vc = uc[k], vc[k]
        gx = np.floor(uc / bin_uv).astype(np.int64)
        gy = np.floor(vc / bin_uv).astype(np.int64)
        keys = gx * 1000003 + gy
        uniq, cnt = np.unique(keys, return_counts=True)
        j = int(np.argmax(cnt))
        peak = int(cnt[j])
        ucb = float((uniq[j] // 1000003 + 0.5) * bin_uv)
        vcb = float((uniq[j] % 1000003 + 0.5) * bin_uv)
        if best is None or peak > best[0]:
            best = (peak, S, ucb, vcb)
    if best is None or best[0] < min_peak:
        return None
    return best


def refine_lsq(a_uv, b_px, S, uc0, vc0, tol_px=22.0, iters=3):
    """最小二乘精修 (uc, vc)：S 固定，用最近点匹配迭代。"""
    a_uv = np.asarray(a_uv, dtype=np.float64)
    b_px = np.asarray(b_px, dtype=np.float64)
    uc, vc = uc0, vc0
    inl = 0
    for _ in range(iters):
        proj = np.column_stack([960 + (a_uv[:, 0] - uc) * S,
                                540 + (a_uv[:, 1] - vc) * S])
        pairs = []
        for (bx, by) in b_px:
            d = np.hypot(proj[:, 0] - bx, proj[:, 1] - by)
            j = int(np.argmin(d))
            if d[j] < tol_px:
                pairs.append((a_uv[j, 0], a_uv[j, 1], bx, by))
        if len(pairs) < 2:
            break
        inl = len(pairs)
        P = np.asarray(pairs)
        # b_px = S*a_uv + T  ->  T = mean(b - S*a)
        Tx = np.mean(P[:, 2] - S * P[:, 0])
        Ty = np.mean(P[:, 3] - S * P[:, 1])
        uc = (960 - Tx) / S
        vc = (540 - Ty) / S
    return uc, vc, inl
