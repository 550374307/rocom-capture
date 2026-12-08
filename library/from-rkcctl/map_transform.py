"""地图变换求解：从游戏截图反解缩放倍率与视口位置。

## 问题

游戏内地图 = 我们 4096×4096 底图的「缩放 + 平移」视图。
但**缩放倍率未知**（客户端不发给服务器，只能靠图像）。

## 解法（用户 2026-12-05 提的思路，实测有效）

用户原话：
  「就相当于我开了两个窗口，两个都打开了实时地图，但是两个地图的缩放倍率不一致，
   你可以完全控制其中一个地图进行任意倍率缩放，且能知道具体缩放倍率；
   另一个地图你只能进行缩放操作，无法知道倍率。」

核心：**对缩放做一维搜索 + 多尺度模板匹配**。

    对每个候选 S：
      1. 把 4096 底图缩放到 4096*S/4096 = S 像素
      2. 从游戏截图取一块地形作模板
      3. 在该尺度底图上滑窗做 NCC，记峰值
    取全尺度峰值最高者 = 真实 S，其峰值位置 = 平移量

## 实测结果（2026-12-05，地图缩到最小）

    S = 3500 px/uv   (相对 4096 底图 = 0.8545×)
    NCC = 0.6833     （阈值 >0.6 可信）
    视口中心 uv = (0.21800, 0.62714)

视觉验证：合成图与游戏截图的地形/海岸线/城镇位置完全吻合。

## 失败的尝试（记录避免重犯）

1. **图标配对穷举**：只检测到 5-7 个图标（含误检），
   组合空间里假解太多，`tol=18px + hits>=3` 会选中错误组合；
   而且图标外观分选中态/未选中态，颜色检测不稳定。

2. **玩家箭头锚定 + 纯 NCC 一维扫描**：
   得到 S=3392/corr=0.38，但合成图明显错位（大片绿地对上了米色边缘）。
   **原因**：单尺度全屏 NCC 容易被大块同色区域抬分，是假峰。
   必须用**局部特征块 + 多尺度搜索**。

3. **直接全屏重采样比对**：同样因为缺乏局部特征而无效。

## 用法

    from rkcctl.map_transform import solve_transform, build_synth

    r = solve_transform(shot_img, base_img)
    print(r["S"], r["uc"], r["vc"], r["corr"])
"""

import json

import numpy as np
from PIL import Image

# 地图可视区（避开左侧图例 / 顶部标题 / 右侧滚动条）
VIS = (258, 58, 1242, 698)      # x0, y0, x1, y1
SCREEN = (1280, 720)
CX, CY = 640.0, 360.0

# 候选缩放（px/uv）。游戏内地图的缩放范围实测落在 1000..6000 之间
S_CANDIDATES = [1000, 1200, 1400, 1600, 1800, 2000, 2300, 2600, 2900,
                3200, 3500, 3800, 4100, 4400, 4800, 5200, 5600, 6000]

# 模板块（可视区内的相对位置与尺寸）
TPL_BOX = (380, 300, 220, 180)   # x, y, w, h


def _ncc(patch, tpl0, tpl_ss):
    """归一化互相关。patch/tpl0 都已去均值。"""
    ps = float((patch * patch).sum())
    if ps < 1e-6:
        return -1.0
    return float((patch * tpl0).sum() / (np.sqrt(ps) * np.sqrt(tpl_ss)))


def solve_transform(shot, base, s_candidates=None, tpl_box=None, verbose=False):
    """求解地图变换。

    shot: 游戏截图 PIL Image（1280x720）
    base: 底图 PIL Image（4096x4096）
    返回 {"S", "uc", "vc", "corr", "ok"}
    """
    sc_list = s_candidates or S_CANDIDATES
    tb = tpl_box or TPL_BOX
    x0, y0, x1, y1 = VIS
    vis = shot.convert("L").crop((x0, y0, x1, y1))

    tx, ty, tw, th = tb
    tpl = vis.crop((tx, ty, tx + tw, ty + th))
    tpl_a = np.asarray(tpl, dtype=np.float32)
    tpl_a -= tpl_a.mean()
    tpl_ss = float((tpl_a * tpl_a).sum())
    if tpl_ss < 1e-6:
        return {"ok": False, "corr": -1, "reason": "模板无纹理"}

    BW, BH = base.size
    best = None
    for S in sc_list:
        k = S / float(BW)
        nw, nh = int(BW * k), int(BH * k)
        if nw < tw + 10 or nh < th + 10 or nw > 8000 or nh > 8000:
            continue
        bs = np.asarray(base.convert("L").resize((nw, nh), Image.BILINEAR),
                        dtype=np.float32)
        # 粗扫
        peak = (-2.0, 0, 0)
        for yy in range(0, nh - th, 8):
            for xx in range(0, nw - tw, 8):
                p0 = bs[yy:yy + th, xx:xx + tw]
                p1 = p0 - p0.mean()
                s = _ncc(p1, tpl_a, tpl_ss)
                if s > peak[0]:
                    peak = (s, xx, yy)
        # 精扫
        b0, bx, by = peak
        for yy in range(max(0, by - 10), min(nh - th, by + 11)):
            for xx in range(max(0, bx - 10), min(nw - tw, bx + 11)):
                p0 = bs[yy:yy + th, xx:xx + tw]
                p1 = p0 - p0.mean()
                s = _ncc(p1, tpl_a, tpl_ss)
                if s > peak[0]:
                    peak = (s, xx, yy)
        if verbose:
            print("    S=%5d (%.3f×)  NCC=%+.4f  位置=(%d,%d)" % (
                S, k, peak[0], peak[1], peak[2]))
        if best is None or peak[0] > best[0][0]:
            best = (peak, S, k)

    if best is None:
        return {"ok": False, "corr": -1, "reason": "所有尺度都失败"}

    (ncc, nx, ny), S, k = best
    # 模板左上角在屏幕 / 底图原图上的坐标
    sx = x0 + tx
    sy = y0 + ty
    bu = (nx / k) / BW
    bv = (ny / k) / BH
    uc = bu - (sx - CX) / S
    vc = bv - (sy - CY) / S

    return {"ok": ncc > 0.6, "S": S, "uc": uc, "vc": vc,
            "corr": ncc, "scale_ratio": k, "pos": [int(nx), int(ny)]}


def build_synth(base, S, uc, vc, screen=None):
    """按 (S,uc,vc) 把底图重采样成 1280x720 的合成图，用于视觉验证。"""
    W, H = screen or SCREEN
    BW, BH = base.size
    u_lo, u_hi = uc - CX / S, uc + (W - CX) / S
    v_lo, v_hi = vc - CY / S, vc + (H - CY) / S
    px0, px1 = max(0, int(u_lo * BW)), min(BW, int(u_hi * BW))
    py0, py1 = max(0, int(v_lo * BH)), min(BH, int(v_hi * BH))
    out = Image.new("RGB", (W, H), (0, 0, 0))
    if px1 <= px0 or py1 <= py0:
        return out
    crop = base.crop((px0, py0, px1, py1))
    tx = (px0 / BW - u_lo) / (u_hi - u_lo) * W
    ty = (py0 / BH - v_lo) / (v_hi - v_lo) * H
    tw = (px1 - px0) / float(BW) / (u_hi - u_lo) * W
    th = (py1 - py0) / float(BH) / (v_hi - v_lo) * H
    if tw < 1 or th < 1:
        return out
    out.paste(crop.resize((int(tw), int(th)), Image.LANCZOS), (int(tx), int(ty)))
    return out


def uv_to_screen(u, v, S, uc, vc):
    """世界 uv -> 屏幕像素。"""
    return CX + (u - uc) * S, CY + (v - vc) * S


def screen_to_uv(x, y, S, uc, vc):
    return uc + (x - CX) / S, vc + (y - CY) / S