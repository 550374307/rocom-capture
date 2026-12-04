"""地图坐标换算：基于实测标定的完整实现。

════════════════════════════════════════════════════════════════
 核心结论（2026-12-05 实测，卡洛西亚大陆 res=10003）
════════════════════════════════════════════════════════════════

## 1. 坐标系

  底图 4096x4096 对应 1.0 uv（u = (x-ox)/side, v = (y-oy)/side）
  ox=306000, oy=408000, side=408000（厘米）
  POI 世界坐标来自解包，精确到厘米，直接查 /api/pois 即可。

## 2. 缩放阶梯（20 档，实测拟合，误差 0.00043）

  scale_i = 21.8 + 5i          i = 0..19
  S_i     = 114.68 * scale_i   (px/uv)

  档位  scale     S(px/uv)   相对最小档
    0    21.8       2500      1.00x
    5    46.8       5367      2.15x
   10    71.8       8234      3.29x
   19   116.8      13395      5.36x

  **S 与窗口分辨率无关**（实测 1280x720 虚拟坐标与 1920x1080 物理坐标都是 2500）。

## 3. 极限位置常量（用户方案，已验证）

  缩放到最小档（step 0）+ 用右摇杆把地图推到边界后，(uc,vc) 变成常量：

    UC_SW, VC_SW = 0.38027, 0.78640   # 推到西南极限
    UC_NE, VC_NE = 0.61953, 0.21413   # 推到东北极限

  与理论值对比（可视区 0.768 x 0.432 uv）：
    期望 SW (0.384, 0.784)   实测 (0.38027, 0.78640)   误差 0.004/0.002
    期望 NE (0.616, 0.216)   实测 (0.61953, 0.21413)   误差 0.004/0.002

  **意义**：不必每次重新标定。推到极限即可直接算所有 POI 的屏幕位置。

## 4. 平移速率（右摇杆，实测）

  rx 约 0.45 px/ms，ry 约 0.375 px/ms
  rx > 0 -> 内容左移 -> 视口右移（看东）
  ry > 0 -> 内容下移 -> 视口上移（看北）  ← 与直觉相反

## 5. 关键教训（踩过的坑）

  a) **必须先声明 DPI 感知**，否则所有窗口坐标被虚拟化（144 DPI = 150%）
     ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4))
     实测：未声明时客户区报 1280x720，实际物理 1920x1080

  b) **不要靠颜色猜可视区**，用 Win32 API 拿客户区矩形
     GetClientRect + ClientToScreen 即可，不需要检测标题栏/米色面板

  c) **地图图标必须用解包素材做模板**
     魔力之源 = Interestplace_Campinglan (54x66)，游戏内 0.8 倍绘制
     我早期用颜色阈值检测「蓝色圆环」，完全认错了图标

  d) **缩放会持久化记忆**（代码里的 GetLastMapSliderScale/SetLastMapSliderScale）
     打开地图时是上次关闭时的档位，不是固定默认值

## 6. 用法

  from rkcctl.map_calib import MapCalib, calib_from_extreme

  # 推到西南极限后
  cal = calib_from_extreme("SW")
  x, y = cal.poi_to_screen(u, v)     # 960 + (u-uc)*S, 540 + (v-vc)*S

  # 或任意档位
  cal.set_step(5)
  x, y = cal.poi_to_screen(u, v)
"""

import gc
import itertools

import numpy as np
from PIL import Image

# ── 实测常量 ──────────────────────────────────────────────
BASE_SCALE = 21.8
SCALE_STEP = 5.0
C_PX_PER_SCALE = 114.68
MAX_STEP = 19

S_MIN = 2500.0            # 0 档
UC_SW, VC_SW = 0.38027, 0.78640
UC_NE, VC_NE = 0.61953, 0.21413

# 客户区（DPI 感知后的物理像素）
CLIENT_W, CLIENT_H = 1920, 1080
CX, CY = CLIENT_W / 2.0, CLIENT_H / 2.0   # 960, 540

# 地图可视区（客户区内，避开左侧图例与顶部横幅）
VIS_BOX = (310, 140, 1900, 1010)


def s_of_step(step):
    """第 step 档的 S (px/uv)。"""
    if not (0 <= step <= MAX_STEP):
        raise ValueError("step 必须在 0..%d，收到 %r" % (MAX_STEP, step))
    return C_PX_PER_SCALE * (BASE_SCALE + SCALE_STEP * step)


def step_of_s(s):
    """由 S 反推档位。"""
    return int(round((s / C_PX_PER_SCALE - BASE_SCALE) / SCALE_STEP))


class MapCalib:
    """地图坐标换算。一次确定 (uc,vc,S) 后，任意 POI 都能算。"""

    def __init__(self, uc, vc, step=0, box=None, meta=None,
                 cx=CX, cy=CY):
        self.uc = float(uc)
        self.vc = float(vc)
        self.step = int(step)
        self.box = box or VIS_BOX
        self.meta = meta or {}
        self.cx = float(cx)
        self.cy = float(cy)

    @property
    def s(self):
        return s_of_step(self.step)

    def set_step(self, step):
        self.step = int(step)

    def poi_to_screen(self, u, v):
        """世界 uv -> 客户区像素。"""
        s = self.s
        return self.cx + (u - self.uc) * s, self.cy + (v - self.vc) * s

    def screen_to_poi(self, x, y):
        s = self.s
        return self.uc + (x - self.cx) / s, self.vc + (y - self.cy) / s

    def visible(self, u, v, margin=30):
        x, y = self.poi_to_screen(u, v)
        x0, y0, x1, y1 = self.box
        return (x0 + margin <= x <= x1 - margin) and (y0 + margin <= y <= y1 - margin)

    def pan_to_center(self, u, v, target=(0.5, 0.5)):
        """为让 (u,v) 落在可视区 target 位置，内容需移动的像素量。"""
        x, y = self.poi_to_screen(u, v)
        tx = self.box[0] + (self.box[2] - self.box[0]) * target[0]
        ty = self.box[1] + (self.box[3] - self.box[1]) * target[1]
        return x - tx, y - ty

    def to_dict(self):
        return {"uc": self.uc, "vc": self.vc, "step": self.step,
                "box": list(self.box), "S": self.s, "meta": self.meta}

    @classmethod
    def from_dict(cls, d):
        return cls(d["uc"], d["vc"], d.get("step", 0),
                   tuple(d["box"]) if d.get("box") else None, d.get("meta"))


def calib_from_extreme(which="SW", step=0):
    """用极限位置常量构造 MapCalib。which: 'SW' 或 'NE'。"""
    if which.upper() == "SW":
        return MapCalib(UC_SW, VC_SW, step, meta={"source": "extreme_sw"})
    return MapCalib(UC_NE, VC_NE, step, meta={"source": "extreme_ne"})


# ── 平移换算 ──────────────────────────────────────────────
PAN_PX_PER_MS_X = 0.45
PAN_PX_PER_MS_Y = 0.375
PAN_MAX_MS = 1500


def pan_to_ms(dx_px, dy_px):
    """内容需移动 (dx,dy) 时右摇杆的推法。返回 [(rx, ry, ms, 说明)]。"""
    steps = []
    if abs(dx_px) >= 15:
        rx = -32767 if dx_px > 0 else 32767
        ms = min(PAN_MAX_MS, max(90, int(abs(dx_px) / PAN_PX_PER_MS_X)))
        steps.append((rx, 0, ms, "水平 %.0fpx" % dx_px))
    if abs(dy_px) >= 15:
        ry = 32767 if dy_px > 0 else -32767
        ms = min(PAN_MAX_MS, max(90, int(abs(dy_px) / PAN_PX_PER_MS_Y)))
        steps.append((0, ry, ms, "垂直 %.0fpx" % dy_px))
    return steps


# ── 底图标定（可选，用于非极限位置）────────────────────
def ncc_fft(a, tpl):
    h, w = tpl.shape
    H, W = a.shape
    oh, ow = H - h + 1, W - w + 1
    if oh < 1 or ow < 1:
        return None
    t = tpl - tpl.mean()
    tss = float((t * t).sum())
    if tss < 1e-6:
        return None
    ii = np.pad(a, ((1, 0), (1, 0))).cumsum(0).cumsum(1)
    ii2 = np.pad(a * a, ((1, 0), (1, 0))).cumsum(0).cumsum(1)
    s1 = ii[h:h+oh, w:w+ow] - ii[0:oh, w:w+ow] - ii[h:h+oh, 0:ow] + ii[0:oh, 0:ow]
    s2 = ii2[h:h+oh, w:w+ow] - ii2[0:oh, w:w+ow] - ii2[h:h+oh, 0:ow] + ii2[0:oh, 0:ow]
    n = float(h * w)
    var = np.maximum(s2 - s1 * s1 / n, 1e-6)
    fh = 1
    while fh < H + h:
        fh <<= 1
    fw = 1
    while fw < W + w:
        fw <<= 1
    F = np.fft.rfft2(a, s=(fh, fw))
    G = np.fft.rfft2(t, s=(fh, fw))
    cc = np.fft.irfft2(F * np.conj(G), s=(fh, fw))
    return cc[0:oh, 0:ow] / (np.sqrt(var) * np.sqrt(tss))


def self_test():
    print("=== 20 档 S 表 ===")
    print("  %-6s %-9s %-11s %-8s" % ("档位", "scale", "S(px/uv)", "相对"))
    s0 = s_of_step(0)
    for i in (0, 1, 5, 10, 15, 19):
        s = s_of_step(i)
        print("  %2d     %6.1f    %8.0f   %.2fx" % (
            i, BASE_SCALE + SCALE_STEP * i, s, s / s0))

    print()
    print("=== 档位/S 往返 ===")
    ok = all(step_of_s(s_of_step(i)) == i for i in range(MAX_STEP + 1))
    print("  ", "PASS" if ok else "FAIL")

    print()
    print("=== 极限常量 vs 理论值 ===")
    vis_u = CLIENT_W / S_MIN
    vis_v = CLIENT_H / S_MIN
    print("  可视区 %.4f x %.4f uv" % (vis_u, vis_v))
    for nm, uc, vc, eu, ev in (("SW", UC_SW, VC_SW, vis_u / 2, 1 - vis_v / 2),
                               ("NE", UC_NE, VC_NE, 1 - vis_u / 2, vis_v / 2)):
        print("  %s 实测 (%.5f,%.5f)  理论 (%.5f,%.5f)  误差 (%.5f,%.5f)" % (
            nm, uc, vc, eu, ev, abs(uc - eu), abs(vc - ev)))

    print()
    print("=== 传送示例（从西南极限出发）===")
    cal = calib_from_extreme("SW")
    for nm, u, v in (("商店街周边", 0.31887, 0.69442),
                     ("沉船漩涡", 0.46777, 0.67843),
                     ("甜水农庄", 0.54040, 0.43291),
                     ("月牙湖岸", 0.29639, 0.61992)):
        x, y = cal.poi_to_screen(u, v)
        vis = "可见" if cal.visible(u, v) else "需平移"
        dx, dy = cal.pan_to_center(u, v)
        print("  %-10s (%5.0f,%5.0f) %-6s 平移(%+.0f,%+.0f)" % (nm, x, y, vis, dx, dy))
    return ok


if __name__ == "__main__":
    self_test()
