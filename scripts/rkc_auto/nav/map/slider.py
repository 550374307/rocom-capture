"""缩放条滑块检测 v3：用「亮度偏离」定位滑块，兼容白天/夜晚模式。

实测两种模式（2026-12-05）:
  白天: 滑轨浅色细线, 滑块深色圆点  -> 滑块亮度低于滑轨
  夜晚: 滑轨深色粗条, 滑块浅色小块  -> 滑块亮度高于滑轨

共同点: 滑块都「偏离滑轨的背景亮度」。所以：
  1. 找 + / - 按钮（最上 / 最下的块，h 20~70）
  2. 在两者之间逐行取竖带平均亮度
  3. 用中值滤波得「滑轨背景亮度曲线」
  4. 滑块 = 与背景偏离最大的连续段
"""
import numpy as np
import cv2
from scipy import ndimage

XC = 146
XHALF = 8
Y0, Y1 = 390, 710


Y_MAX, S_MAX = 468.0, 14090.0
Y_MIN, S_MIN = 608.0, 2500.0
Y_MIN_OK = 596

# 兼容别名（2026-12-09 并入时补）
# zoomtouch/zoomctl 用 SLIDER_MAX_Y / SLIDER_MIN_Y / SLIDER_X 这三个名字，
# slider.py 里原本叫 Y_MAX / Y_MIN / XC。取 slider.py 的实测值（468/608），
# 而非 zoomtouch 文档里写的旧标定（481/617）—— 以代码实测为准。
SLIDER_MAX_Y = int(Y_MAX)
SLIDER_MIN_Y = float(Y_MIN)
SLIDER_X = XC


def _band(img_bgr):
    return img_bgr[Y0:Y1, XC - XHALF:XC + XHALF + 1]


def blobs(img_bgr):
    sub = _band(img_bgr)
    if sub.size == 0:
        return []
    gray = cv2.cvtColor(sub, cv2.COLOR_BGR2GRAY)
    hsv = cv2.cvtColor(sub, cv2.COLOR_BGR2HSV)
    dark = ((gray < 115) & (hsv[:, :, 1] < 150)).astype(np.uint8)
    lb, n = ndimage.label(cv2.morphologyEx(dark, cv2.MORPH_CLOSE,
                                          np.ones((3, 3), np.uint8)))
    out = []
    for i in range(1, n + 1):
        ys, xs = np.where(lb == i)
        a = len(ys)
        if a < 80:
            continue
        w = int(xs.max() - xs.min() + 1)
        h = int(ys.max() - ys.min() + 1)
        if w < 10:
            continue
        out.append({"y": int(ys.mean()) + Y0, "a": a, "w": w, "h": h,
                    "fill": round(a / float(max(1, w * h)), 3),
                    "y0": int(ys.min()) + Y0, "y1": int(ys.max()) + Y0})
    out.sort(key=lambda z: z["y"])
    return out


def find_slider(img_bgr, verbose=False):
    bs = blobs(img_bgr)
    if verbose:
        print("      blobs %d:" % len(bs))
        for b in bs:
            print("        y=%3d a=%-4d %2dx%-3d fill=%.2f" % (
                b["y"], b["a"], b["w"], b["h"], b["fill"]))
    if len(bs) < 2:
        return None

    # + 按钮 = 最上面的块；- 按钮 = 最下面的块
    top = bs[0]
    bot = bs[-1]
    plus_y = top["y"]
    minus_y = bot["y"]
    if minus_y - plus_y < 120:
        return None

    # 在 + 与 - 之间取竖带亮度剖面
    sub = _band(img_bgr)
    gray = cv2.cvtColor(sub, cv2.COLOR_BGR2GRAY).astype(float)
    a0 = max(0, top["y1"] - Y0 + 3)
    a1 = min(sub.shape[0], bot["y0"] - Y0 - 3)
    if a1 - a0 < 30:
        return None
    prof = gray[a0:a1, :].mean(axis=1)          # 每行平均亮度

    # 中值滤波取背景曲线（窗口要大于滑块高度）
    import scipy.signal as ss
    win = max(15, int(len(prof) * 0.35) | 1)
    bg = ss.medfilt(prof, kernel_size=min(win, len(prof) | 1))
    dev = prof - bg                             # 偏离
    absdev = np.abs(dev)

    # 滑块 = 偏离最大的连续区域（取最强峰，但要求有一定高度）
    thr = np.percentile(absdev, 88)
    idx = np.where(absdev >= thr)[0]
    if len(idx) == 0:
        return None
    # 取最大连续段
    groups = []
    st = idx[0]; prev = idx[0]
    for k in idx[1:]:
        if k - prev > 4:
            groups.append((st, prev)); st = k
        prev = k
    groups.append((st, prev))
    # 选段内 |dev| 累计最大的
    best = max(groups, key=lambda g: float(absdev[g[0]:g[1]+1].sum()))
    seg_lo, seg_hi = best
    # 用加权质心定位滑块中心
    w = absdev[seg_lo:seg_hi + 1]
    yy = np.arange(seg_lo, seg_hi + 1)
    center = int((w * yy).sum() / max(1e-9, w.sum())) + a0 + Y0

    t = max(0.0, min(1.0, (center - Y_MAX) / float(Y_MIN - Y_MAX)))
    S_est = S_MAX + (S_MIN - S_MAX) * t
    zi = max(0, min(19, int(round((1.0 - t) * 19))))
    if verbose:
        print("      + y=%d  滑块 y=%d (段%d~%d, dev%+.0f)  - y=%d  t=%.4f S≈%.0f" % (
            plus_y, center, seg_lo + a0 + Y0, seg_hi + a0 + Y0,
            float(dev[best[0]:best[1]+1].mean()), minus_y, t, S_est))
    return {"slider_y": center, "plus_y": plus_y, "minus_y": minus_y,
            "t": round(t, 4), "S_est": S_est, "zoom_index": zi,
            "n_blobs": len(bs), "dev": round(float(dev[best[0]:best[1]+1].mean()), 1)}


if __name__ == "__main__":
    for nm, tag in (("zstuck", "夜晚模式"), ("noslider", "白天-最小档"),
                    ("v1", "白天-最大档"), ("pointcal", "白天-最小")):
        img = cv2.imread("D:/Portable/rkc_ctl/runtime/%s.png" % nm)
        if img is None:
            continue
        print("%s (%s):" % (nm, tag), flush=True)
        r = find_slider(img, verbose=True)
        print("   -> %s" % ({k: v for k, v in r.items()} if r else None), flush=True)
        print(flush=True)