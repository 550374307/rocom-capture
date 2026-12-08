"""自动检测地图可视区。

判据（实测，1280x720 未最大化窗口）：
  y=0..44    桌面图标   高饱和(sat 60-70)
  y=46..86   游戏标题栏 纯白(white% 92-98, sat ~11)  <-- 最可靠的特征
  y=88 起    地图内容   高饱和(sat 55+)
  左侧 0..15 桌面/边缘, 20..250 米色图例面板
  底部       米色地图外边界 + 按钮条
"""

import numpy as np


def _row_stats(a):
    lum = a.mean(axis=2)
    sat = a.max(axis=2) - a.min(axis=2)
    return lum, sat


def detect_vis_box(img, min_size=(400, 280), verbose=False):
    """检测地图内容矩形 (x0, y0, x1, y1)。img 为 PIL RGB。失败返回 None。"""
    a = np.asarray(img.convert("RGB"), dtype=np.int16)
    H, W, _ = a.shape
    lum, sat = _row_stats(a)

    white_ratio = (lum > 235).mean(axis=1)      # 每行纯白比例
    row_sat = sat.mean(axis=1)

    # ── 顶部：找「纯白标题栏」的结束位置 ────────────────
    # 连续 >=3 行 white_ratio > 0.75 视为标题栏
    y0 = None
    i = 0
    while i < min(H, 220):
        if white_ratio[i] > 0.75:
            j = i
            while j < min(H, 220) and white_ratio[j] > 0.60:
                j += 1
            if j - i >= 3:
                y0 = j
                break
            i = j
        else:
            i += 1
    if y0 is None:
        # 没有标题栏（窗口最大化）：退化为找第一段高饱和行
        for y in range(H):
            if row_sat[y] > 25:
                y0 = y
                break
    if y0 is None:
        return None
    # 从 y0 往下跳过横幅（横幅只占左侧，看右侧 60%）
    for y in range(y0, min(H, y0 + 180)):
        seg = sat[y, int(W * 0.42):int(W * 0.95)]
        if seg.mean() > 22:
            y0 = y
            break

    # ── 底部：跳过按钮条（低饱和 + 左右两侧米色）────────
    y1 = H - 1
    for y in range(H - 1, max(0, H - 140), -1):
        seg = sat[y, int(W * 0.42):int(W * 0.95)]
        if seg.mean() > 18:
            y1 = y
            break

    mid_y0 = min(y1 - 10, y0 + 50)
    mid_y1 = max(y0 + 70, y1 - 50)

    # 米色判据（实测）：R>G>B 且 R>200 的比例。
    # 米色面板 ~90%，地图内容 ~53%。阈值取 0.72。
    def beige_ratio(x):
        col = a[mid_y0:mid_y1, x]
        r, g, b = col[:, 0], col[:, 1], col[:, 2]
        return float(((r > g) & (g > b) & (r > 200)).mean())

    # ── 左侧：找连续米色段的结束（跳过桌面边缘）──────
    x0 = 0
    x = 0
    while x < int(W * 0.6):
        if beige_ratio(x) > 0.72:
            # 进入米色段，找它结束
            j = x
            while j < int(W * 0.6) and beige_ratio(j) > 0.60:
                j += 1
            # 米色段足够长才算面板（>80px）
            if j - x >= 80:
                x0 = j
                break
            x = j
        else:
            x += 1
    if x0 == 0:
        x0 = 16   # 兜底：桌面边缘

    # ── 右侧：从右往左找米色段 ─────────────────────
    x1 = W - 1
    x = W - 1
    while x > int(W * 0.70):
        if beige_ratio(x) > 0.72:
            j = x
            while j > int(W * 0.70) and beige_ratio(j) > 0.60:
                j -= 1
            if x - j >= 8:
                x1 = j
                break
            x = j
        else:
            x -= 1

    if x1 - x0 < min_size[0] or y1 - y0 < min_size[1]:
        if verbose:
            print("  [边界] 尺寸不足: %dx%d" % (x1 - x0, y1 - y0))
        return None
    if verbose:
        print("  [边界] (%d,%d)-(%d,%d)  %dx%d" % (x0, y0, x1, y1, x1 - x0, y1 - y0))
    return (int(x0), int(y0), int(x1), int(y1))


def describe(img):
    box = detect_vis_box(img, verbose=True)
    a = np.asarray(img.convert("RGB"), dtype=np.int16)
    H, W, _ = a.shape
    print("  图像 %dx%d" % (W, H))
    if box:
        x0, y0, x1, y1 = box
        print("  占比 %.0f%% x %.0f%%" % (
            (x1 - x0) * 100.0 / W, (y1 - y0) * 100.0 / H))
    return box
