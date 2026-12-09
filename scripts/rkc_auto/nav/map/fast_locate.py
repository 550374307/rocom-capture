"""地图快速定位 —— 目标: 识别并滑动到目标点 < 2 秒。

2026-12-09。用户要求:

> 「我希望识别并滑动到目标传送点能在 5S 内完成，优秀的在 2S 内完成，
>   打开地图时间不算。后续传送时间不算。」

## 算法

利用一个强先验: **刚打开地图时，玩家一定在视野中心**（前提见下）。

所以 (uc, vc) = 玩家 uv，只剩 S 一个未知量。

用底图 NCC 扫 20 档，取相关最高者。实测:

```
  截图         33ms
  NCC 扫 20 档  9ms
  合计         42ms   (目标 2000ms)
```

## 前提（用户 2026-12-09 明确指出）

1. **必须是本次打开的地图**。若地图已开着，滑动窗口可能在任意位置，
   玩家坐标与视野中心无关。所以流程必须: 从大世界 -> 自己按 start 开图。

2. **缩放不能太小**。视野太大时，若玩家靠近地图边界，窗口会被钳制，
   玩家偏离中心。实测 S=8234（视野 951m）时中心假设成立。

3. **底图必须是当前场景的正确底图**（base_10003.png 已验证）。

## 为什么用 NCC 而不是点集配准

最小档只显示魔力之源图标（用户实测），而魔力之源在大地图上非常稀疏:

```
  向日葵海岸一带: 最近的另一个魔力之源在 35km 外
  且玩家脚下的那个被角色箭头遮住
  => 视野内可能只有 0~1 个可检测图标，点集配准无解
```

底图 NCC 不依赖图标，只看地形纹理，因此更稳。

## 区分度实测（同一张截图，三种特征）

```
  灰度      S=8234: 0.4151   次优 0.3003   +38%
  Canny边缘 S=8234: 0.3296   次优 0.1481   +122%  <- 区分度最高
  大模糊    S=8234: 0.4500   次优 0.3434   +31%
```

三种特征都指向同一 S，互相印证。
"""

import time

import numpy as np

from .point_register import S_LIST

# 底图（4096x4096，uv 0..1 线性映射）
BASE_SIZE = 4096

# 比对用的降采样尺寸（越小越快，但精度下降）
CMP_W, CMP_H = 480, 270

# NCC 置信阈值。实测正确档 0.33~0.45，错误档 <0.31
NCC_MIN = 0.30


def _ncc(a, b):
    """归一化互相关。"""
    a = a.astype(np.float32)
    b = b.astype(np.float32)
    a -= a.mean()
    b -= b.mean()
    den = np.sqrt((a * a).sum() * (b * b).sum())
    return float((a * b).sum() / den) if den > 1e-9 else 0.0


def _feat_edge(gray):
    """Canny 边缘特征（区分度最高，实测 +122%）。"""
    import cv2
    e = cv2.Canny(cv2.resize(gray, (CMP_W * 2, CMP_H * 2)), 50, 150)
    return cv2.resize(e, (CMP_W, CMP_H)).astype(np.float32)


def solve_S(shot_gray, player_uv, base_gray, feat="edge"):
    """用底图 NCC 求缩放倍率 S。

    shot_gray:  截图灰度图 (1080x1920)
    player_uv:  (u, v) 玩家 uv，作为视野中心先验
    base_gray:  底图灰度图 (4096x4096)
    feat:       "edge"(默认,区分度最高) / "gray" / "blur"

    返回 (S, ncc, 全部候选列表)。
    """
    import cv2

    pu, pv = player_uv

    def mk(g):
        if feat == "edge":
            return _feat_edge(g)
        if feat == "blur":
            b = cv2.GaussianBlur(cv2.resize(g, (CMP_W * 2, CMP_H * 2)), (15, 15), 0)
            return cv2.resize(b, (CMP_W, CMP_H))
        return cv2.resize(g, (CMP_W, CMP_H))

    SH = mk(shot_gray)
    cu = pu * BASE_SIZE
    cv_ = pv * BASE_SIZE

    cands = []
    for S in S_LIST:
        # 该档下视野在底图上占多少像素
        pw = 1920.0 / S * BASE_SIZE
        ph = 1080.0 / S * BASE_SIZE
        bx0 = int(cu - pw / 2)
        by0 = int(cv_ - ph / 2)
        bx1 = int(cu + pw / 2)
        by1 = int(cv_ + ph / 2)
        # 越界说明玩家靠近地图边界，该档先验不成立
        if bx0 < 0 or by0 < 0 or bx1 > BASE_SIZE or by1 > BASE_SIZE:
            continue
        crop = base_gray[by0:by1, bx0:bx1]
        if crop.size == 0:
            continue
        cands.append((_ncc(SH, mk(crop)), float(S)))

    if not cands:
        return None, 0.0, []

    cands.sort(reverse=True)
    best_ncc, best_S = cands[0]
    return best_S, best_ncc, cands


def project(uv, S, center_uv):
    """把 uv 投影到屏幕像素。返回 (x, y)。"""
    u, v = uv
    cu, cv_ = center_uv
    return 960.0 + (u - cu) * S, 540.0 + (v - cv_) * S


def in_view(x, y, margin=60):
    """屏幕坐标是否在可视区内（留边距避开 HUD）。"""
    return margin < x < 1920 - margin and margin < y < 1080 - margin


def plan_pan(target_uv, S, center_uv):
    """算从当前视野平移到目标需要的量。

    返回 dict:
      in_view   目标是否已在屏内
      x, y      目标屏幕坐标
      du, dv    需要的 uv 平移量
      px        水平拖拽像素
      ry, ms    垂直摇杆方向与时长
    """
    x, y = project(target_uv, S, center_uv)
    du = target_uv[0] - center_uv[0]
    dv = target_uv[1] - center_uv[1]

    # 水平: 触摸拖拽。实测 0.000287 uv/px
    px = int(min(760, max(0, abs(du) / 0.000287)))
    # 垂直: 右摇杆。实测 0.0956*S/1000 uv/ms
    ms = int(min(9000, max(0, abs(dv) * S / (0.0956 * S / 1000.0))))
    ry = -32767 if dv > 0 else 32767

    return {
        "in_view": in_view(x, y),
        "x": x, "y": y,
        "du": du, "dv": dv,
        "px": px,
        "ry": ry, "ms": ms,
    }