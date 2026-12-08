"""地图判据 v3：+/- 按钮 = 深色圆块，且**块中心**有纯白标记。

关键洞察（实测 7 张截图）:
  真按钮: 深色圆底(gray<100) 中心有白十字/白横线(gray>215)
  环境白点: 白色散落在深色块之外，或深色块中心没有白
  大世界 live_now2: 有17个白标记，但没有一个是「深色块中心的孤立白」

判据（严格）:
  1. 在 x[132,162] 找深色块 (gray<100, w>=12, h>=12, fill 0.25~0.95)
  2. 对每个深色块，取其「内部中心 40% 区域」，要求白像素(>210,低饱和)占比 8%~60%
     （占比过高说明整块是白的，过低说明没十字）
  3. 收集满足的块 y 坐标
  4. 需要至少 2 个，纵向间距 170~280
"""
import sys
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from scipy import ndimage


def _marks_in_dark(img_bgr, verbose=False):
    H, W = img_bgr.shape[:2]
    if W < 200 or H < 750:
        return []
    x0, x1, y0, y1 = 132, 162, 380, 730
    sub = img_bgr[y0:y1, x0:x1]
    gray = cv2.cvtColor(sub, cv2.COLOR_BGR2GRAY)
    hsv = cv2.cvtColor(sub, cv2.COLOR_BGR2HSV)

    dark = ((gray < 105) & (hsv[:, :, 1] < 155)).astype(np.uint8)
    lb, n = ndimage.label(cv2.morphologyEx(dark, cv2.MORPH_CLOSE,
                                          np.ones((3, 3), np.uint8)))
    white = ((gray > 208) & (hsv[:, :, 1] < 55))
    out = []
    for i in range(1, n + 1):
        ys, xs = np.where(lb == i)
        a = len(ys)
        if a < 100:
            continue
        w = int(xs.max() - xs.min() + 1)
        h = int(ys.max() - ys.min() + 1)
        if w < 12 or h < 12 or h > 90:
            continue
        fill = a / float(w * h)
        if fill < 0.25 or fill > 0.95:
            continue
        # 内部中心区域
        cy0 = ys.min() + int(h * 0.22)
        cy1 = ys.max() - int(h * 0.22)
        cx0 = xs.min() + int(w * 0.18)
        cx1 = xs.max() - int(w * 0.18)
        if cy1 <= cy0 or cx1 <= cx0:
            continue
        core = white[max(0, cy0):cy1 + 1, max(0, cx0):cx1 + 1]
        if core.size == 0:
            continue
        ratio = float(core.mean())
        if verbose:
            print("        块 y=%3d a=%-4d %2dx%-2d fill=%.2f 中心白=%.2f %s" % (
                int(ys.mean()) + y0, a, w, h, fill, ratio,
                "OK" if 0.08 <= ratio <= 0.60 else "skip"))
        if 0.08 <= ratio <= 0.60:
            out.append(int(ys.mean()) + y0)
    return sorted(out)


def has_zoom_bar(img_bgr, verbose=False):
    m = _marks_in_dark(img_bgr, verbose)
    if verbose:
        print("      有效按钮块 y=%s" % m)
    if len(m) < 2:
        return False
    for i in range(len(m)):
        for j in range(i + 1, len(m)):
            if 170 <= m[j] - m[i] <= 280:
                if verbose:
                    print("      间距%d -> 是地图" % (m[j] - m[i]))
                return True
    return False


if __name__ == "__main__":
    T = [("losing", False), ("live_now2", False), ("zstuck", True),
         ("noslider", True), ("btn_now", True), ("v1", True), ("pointcal", True)]
    for nm, expect in T:
        img = cv2.imread("D:/Portable/rkc_ctl/runtime/%s.png" % nm)
        if img is None:
            print("%-12s 缺失" % nm)
            continue
        r = has_zoom_bar(img, verbose=True)
        print("%-12s -> %-5s (期望%-5s) %s" % (
            nm, r, expect, "PASS" if r == expect else "MISMATCH"), flush=True)
        print(flush=True)
