"""在预测位置附近搜索真实图标，校正点击坐标。

YG 指正（2026-12-05）：点偏约一个图标就会打开「标记菜单」而不是 NPC 面板。
原因：S 或 uc/vc 有小误差 -> 预测位置偏离真实图标 -> 点到背景。

解决：点击前在预测点附近做局部模板匹配，找到真实图标中心再点。
"""
import sys
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2

TPL = "D:/Portable/rkc_ctl/runtime/wm/Interestplace_Campinglan_png.webp"


def load_tpl():
    t = cv2.imread(TPL, cv2.IMREAD_UNCHANGED)
    g = cv2.cvtColor(t[:, :, :3], cv2.COLOR_BGR2GRAY)
    a = t[:, :, 3]
    return g, a


def locate_icon(img_bgr, px, py, radius=70, scales=(0.8, 1.0), thr=0.20,
                verbose=False):
    """在 (px,py) 附近搜真实图标中心。

    返回 (cx, cy, diff, dist) 或 None。
    """
    H, W = img_bgr.shape[:2]
    x0 = max(0, int(px) - radius)
    x1 = min(W, int(px) + radius)
    y0 = max(0, int(py) - int(radius * 1.4))
    y1 = min(H, int(py) + int(radius * 1.4))
    if x1 - x0 < 20 or y1 - y0 < 20:
        return None
    roi = img_bgr[y0:y1, x0:x1]
    roi_g = cv2.cvtColor(roi, cv2.COLOR_BGR2GRAY)
    tg, ta = load_tpl()

    best = None
    for sc in scales:
        tw = max(10, int(tg.shape[1] * sc))
        th = max(10, int(tg.shape[0] * sc))
        if tw >= roi_g.shape[1] or th >= roi_g.shape[0]:
            continue
        t = cv2.resize(tg, (tw, th), interpolation=cv2.INTER_AREA)
        m = (cv2.resize(ta, (tw, th), interpolation=cv2.INTER_NEAREST) > 128).astype(np.uint8)
        if m.sum() < 40:
            continue
        res = cv2.matchTemplate(roi_g, t, cv2.TM_SQDIFF_NORMED, mask=m)
        res = np.nan_to_num(res, nan=1.0, posinf=1.0)
        mn = float(res.min())
        if mn > thr:
            continue
        yy, xx = np.unravel_index(np.argmin(res), res.shape)
        cx = x0 + int(xx + tw // 2)
        cy = y0 + int(yy + th // 2)
        dist = float(np.hypot(cx - px, cy - py))
        cand = (cx, cy, mn, dist, sc)
        if best is None or cand[2] < best[2]:
            best = cand
        if verbose:
            print("      scale=%.1f -> (%d,%d) diff=%.3f 偏%.1fpx" % (
                sc, cx, cy, mn, dist), flush=True)
    return best


def detect_marker_menu(img_bgr):
    """检测「标记菜单」——点空地后弹出的菜单。

    特征：右侧或中间出现一列小图标/按钮，不是黄色大面板。
    用「中下部出现多个小圆/方块，且无大面积黄色」判定。
    """
    H, W = img_bgr.shape[:2]
    Bc, G, R = img_bgr[:, :, 0].astype(int), img_bgr[:, :, 1].astype(int), img_bgr[:, :, 2].astype(int)
    yellow = ((R > 200) & (G > 150) & (Bc < 130))
    n_yel = int(yellow.sum())
    if n_yel >= 3000:
        return False, n_yel          # 有黄色大面板 -> 是 NPC 面板
    # 标记菜单：中部出现深色小圆按钮列
    cx0, cx1 = int(W * 0.35), int(W * 0.65)
    cy0, cy1 = int(H * 0.35), int(H * 0.75)
    mid = img_bgr[cy0:cy1, cx0:cx1]
    g = cv2.cvtColor(mid, cv2.COLOR_BGR2GRAY)
    dark = int(((g < 80)).sum())
    return (dark > 3000 and n_yel < 800), n_yel


if __name__ == "__main__":
    # 用历史截图测
    img = cv2.imread("D:/Portable/rkc_ctl/runtime/zstuck.png")
    if img is not None:
        print("locate_icon 测试（在 (960,540) 附近搜）:", flush=True)
        r = locate_icon(img, 960, 540, radius=120, verbose=True)
        print("  ->", r, flush=True)
        print("detect_marker_menu:", detect_marker_menu(img), flush=True)
