"""地图视口定位 —— 盒子+滑动窗口模型（用户 2026-12-08 提出）。

## 模型

    用户原话: 「地图相当于一个盒子，我们的视角相当于一个滑动可视窗口，
               你滑动到边界了，当然划不动咯」

地图盒子的世界坐标范围（后端 /api/script/patrol/plan 的 map 字段）:

    {"ox": 306000, "oy": 408000, "side": 408000}
    -> x 属于 [306000, 714000]，y 属于 [408000, 816000]，均以 cm 计
    -> 即 4080m x 4080m

## 怎么判断「视口贴到边界」

地图内容 vs 盒子外空白 的差别是**纹理**不是颜色：

    实测梯度能量（Sobel magnitude，按列/行求均值）:
        盒子外空白   10 ~ 18
        地图内容     30 ~ 115

所以按行/列投影找「能量连续超过阈值」的区间，就是内容区，
内容区贴到窗口边 = 视口到边界。

## 怎么从像素换算到世界坐标

需要一次标定：找一个已知世界坐标的地图要素（如某个魔力枢纽），
量出它在画面里的像素位置，即可得到 scale(px/cm) 与 offset。
标定一次，之后任意视口位置都能反推。

平台依赖: cv2 (OpenCV) —— Windows 本机运行; Linux 生产环境无此依赖。
"""

import math

import cv2
import numpy as np

# 纹理能量阈值（实测空白 10-18、内容 30-115，取中间偏下）
TEX_THR = 24.0
# 判定「贴边」的像素容差
EDGE_PX = 8


# ── 迷雾掩膜（用户 2026-12-08: 「地图界面边界是有迷雾的」）──────────
#
# 实测迷雾与地图内容的差别极为明显:
#
#   迷雾:     H≈100-103  S≈21-30   V≈232-240   BGR(213,229,239)
#    地图内容: H≈96-99    S≈64-95   V≈156-223
#
# 区域统计（同一帧）:
#   左 1/3  S均值 26.7  V均值 217.8   <- 迷雾
#   中 1/3  S均值 29.0  V均值 231.5   <- 迷雾
#   右 1/3  S均值 85.6  V均值 181.6   <- 地图内容
#
# 所以用「低饱和 + 高亮度」双阈值几乎不会误判，且迷雾块的内侧边缘
# 直接就是探索边界。比纹理能量法稳得多（纹理法会因地图内大片同色
# 草地而断开）。
# 阈值用标注集网格搜索标定（左 1/3 当迷雾、右 1/3 当地图）:
#
#   迷雾  S p10=18 p50=27 p90=31    V p10=218 p50=235 p90=240
#   地图  S p10=12 p50=104 p90=152  V p10=114 p50=193 p90=245
#
#   最优 S<35 V>210 -> 迷雾命中 89.6%，地图误判 10.7%
FOG_S_MAX = 35      # 迷雾饱和度上限（实测标定）
FOG_V_MIN = 210     # 迷雾亮度下限（实测标定）


def fog_mask(img):
    """返回迷雾的二值掩膜（255=迷雾）。"""
    if img is None:
        return None
    hsv = cv2.cvtColor(img, cv2.COLOR_BGR2HSV)
    s = hsv[:, :, 1]
    v = hsv[:, :, 2]
    m = ((s < FOG_S_MAX) & (v > FOG_V_MIN)).astype(np.uint8) * 255
    m = cv2.morphologyEx(m, cv2.MORPH_CLOSE, np.ones((13, 13), np.uint8))
    m = cv2.morphologyEx(m, cv2.MORPH_OPEN, np.ones((13, 13), np.uint8))
    return m


# 地图 UI 占据的边缘区域（窗口坐标比例），这些是面板不是地形，检测时要排除。
# 实测: 顶部 ~44px 标题/工具栏、底部 ~100px 按钮条、左侧 ~130px 侧栏。
UI_TOP_FRAC = 0.045
UI_BOTTOM_FRAC = 0.10
UI_LEFT_FRAC = 0.075


def fog_edges(img, band_px=40, min_frac=0.55, skip_ui=True):
    """沿四条边检查「这一侧是不是被迷雾占满」。

    用户 2026-12-08: 「地图界面边界是有迷雾的，通过图像处理，
    迷雾和地图边界可以处理的非常明显」。实测迷雾 S<35 V>210，
    命中 89.6%、误判 10.7%，比纹理能量法稳。

    skip_ui=True 时排除 UI 面板覆盖的边缘带 —— 否则面板的低饱和高亮
    会被算进迷雾（实测让全图迷雾占比虚高到 64%）。

    返回 {west, east, north, south, bandPx, minFrac, ratios}。
    """
    m = fog_mask(img)
    if m is None:
        return {"west": None, "east": None, "north": None, "south": None}
    h, w = m.shape[:2]
    b = max(8, min(band_px, w // 6, h // 6))

    y0 = int(h * UI_TOP_FRAC) if skip_ui else 0
    y1 = int(h * (1.0 - UI_BOTTOM_FRAC)) if skip_ui else h
    x0 = int(w * UI_LEFT_FRAC) if skip_ui else 0
    if y1 - y0 < b * 2 or w - x0 < b * 2:
        y0, y1, x0 = 0, h, 0

    def frac(region):
        if region is None or region.size == 0:
            return 0.0
        return float((region > 0).mean())

    rw = frac(m[y0:y1, x0:x0 + b])
    re_ = frac(m[y0:y1, w - b:])
    rn = frac(m[y0:y0 + b, x0:])
    rs = frac(m[y1 - b:y1, x0:])
    return {
        "west": rw >= min_frac,
        "east": re_ >= min_frac,
        "north": rn >= min_frac,
        "south": rs >= min_frac,
        "bandPx": b,
        "minFrac": min_frac,
        "ratios": {"west": round(rw, 2), "east": round(re_, 2),
                   "north": round(rn, 2), "south": round(rs, 2)},
    }


def fog_profile(img, axis=0):
    """返回迷雾在指定轴上的占比曲线（便于调试）。axis=0 按列，axis=1 按行。"""
    m = fog_mask(img)
    if m is None:
        return None
    return (m > 0).mean(axis=axis)


def content_box(img, tex_thr=TEX_THR, min_run=40):
    """返回地图内容区在窗口内的 (x0, y0, x1, y1)。找不到返回 None。

    用纹理能量而不是颜色：盒子外是均匀浅灰（低能量），
    地图内容有边界线/图标/文字（高能量）。饱和度法实测无效（灰区也有 S≈30）。
    """
    if img is None:
        return None
    h, w = img.shape[:2]
    gray = cv2.cvtColor(img, cv2.COLOR_BGR2GRAY)
    gx = cv2.Sobel(gray, cv2.CV_32F, 1, 0, ksize=3)
    gy = cv2.Sobel(gray, cv2.CV_32F, 0, 1, ksize=3)
    energy = cv2.magnitude(gx, gy)

    col_e = energy.mean(axis=0)
    row_e = energy.mean(axis=1)

    # ── 备用：纹理能量扫描（迷雾法失效时用）──
    def _scan_from_left(profile, thr, win=40):
        n = len(profile)
        w = min(win, n // 4)
        if w < 4:
            return None
        i = 0
        while i + w <= n:
            if np.all(profile[i:i + w] > thr):
                return i
            i += 1
        return None

    def _scan_from_right(profile, thr, win=40):
        n = len(profile)
        w = min(win, n // 4)
        if w < 4:
            return None
        i = n - w
        while i >= 0:
            if np.all(profile[i:i + w] > thr):
                return i + w - 1
            i -= 1
        return None

    xa = _scan_from_left(col_e, tex_thr, min_run)
    xb = _scan_from_right(col_e, tex_thr, min_run)
    ya = _scan_from_left(row_e, tex_thr, min_run)
    yb = _scan_from_right(row_e, tex_thr, min_run)
    if None in (xa, xb, ya, yb) or xb <= xa or yb <= ya:
        return None
    return (int(xa), int(ya), int(xb), int(yb))


def boundary_state(img, edge_px=EDGE_PX):
    """判断视口是否贴到地图四边界。返回 dict 或 None。"""
    box = content_box(img)
    if box is None:
        return None
    x0, y0, x1, y1 = box
    h, w = img.shape[:2]
    return {
        "box": box,
        "atWest": x0 <= edge_px,
        "atEast": x1 >= w - 1 - edge_px,
        "atNorth": y0 <= edge_px,
        "atSouth": y1 >= h - 1 - edge_px,
        "contentW": x1 - x0,
        "contentH": y1 - y0,
        "winW": w,
        "winH": h,
    }


class MapCalib:
    """像素 <-> 世界坐标的线性标定。

    单点标定只能定 scale 不能定 offset，所以这里要求:
      · scale: 每 cm 对应多少像素（可从两次平移实测，或由底图 side/像素宽推算）
      · anchor: 一个已知世界坐标的像素位置
    """

    def __init__(self, scale_px_per_cm=None, anchor_world=None, anchor_px=None):
        self.scale = scale_px_per_cm      # px / cm
        self.aw = anchor_world            # (wx, wy) in cm
        self.ap = anchor_px               # (px, py) in window coords

    def ready(self):
        return None not in (self.scale, self.aw, self.ap)

    def world_to_px(self, wx, wy):
        if not self.ready():
            return None
        dx = (wx - self.aw[0]) * self.scale
        dy = (wy - self.aw[1]) * self.scale
        return (self.ap[0] + dx, self.ap[1] + dy)

    def px_to_world(self, px, py):
        if not self.ready():
            return None
        wx = self.aw[0] + (px - self.ap[0]) / self.scale
        wy = self.aw[1] + (py - self.ap[1]) / self.scale
        return (wx, wy)


def pan_to_show(img, calib, target_world, max_iters=20, log=None):
    """平移地图让 target_world 进入视口中心。返回是否成功。

    每步: 判断目标当前像素位置 -> 推左摇杆朝它靠近 -> 复核。
    到边界仍进不去就返回 False（调用方可能需要缩放）。
    """
    from ..common import pad
    lg = log or (lambda *a: None)
    if not calib.ready():
        return False

    for i in range(max_iters):
        p = calib.world_to_px(*target_world)
        if p is None:
            return False
        w = img.shape[1] if img is not None else 1942
        h = img.shape[0] if img is not None else 1136
        cx, cy = w // 2, h // 2
        dx, dy = p[0] - cx, p[1] - cy
        if abs(dx) < 60 and abs(dy) < 60:
            return True
        # 地图平移方向与推杆方向相反（推右 -> 地图左移 -> 目标右移）
        #
        # 幅度用 28000 是待验证值，**不能直接套用移动场景的结论**：
        #   · 移动场景实测 ly=28000 位移 0cm、ly=32767 才进 RUNNING（见 move.py）
        #   · 但地图场景走的是 IMC_MapUI / IMC_VirtualCursor 的
        #     IA_VirtualCursorMoveForward <- Gamepad_LeftY，
        #     是「移光标/平移地图」轴，不是角色移动轴，死区与灵敏度都不同
        # 实测过地图里推满档能平移约 200px/400ms（见 docs/MAP_SENSING.md），
        # 所以这里用满档更保险；若日后发现过冲再降。
        _PAN_FULL = 32767
        lx = 0
        ly = 0
        if abs(dx) > 60:
            lx = -_PAN_FULL if dx > 0 else _PAN_FULL
        if abs(dy) > 60:
            ly = _PAN_FULL if dy > 0 else -_PAN_FULL
        ms = int(min(400, max(120, max(abs(dx), abs(dy)) / 2.0)))
        try:
            pad.stick(lx=lx, ly=ly, ms=ms)
        except Exception:
            return False
        lg("    pan step %d: 目标像素 (%+.0f,%+.0f) 推 (%d,%d) %dms" % (
            i + 1, dx, dy, lx, ly, ms))
        return True   # 交给调用方抓新帧后继续
    return False