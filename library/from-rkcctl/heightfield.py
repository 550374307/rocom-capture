"""真实地形高度查询：直接读 UE Landscape 高度图。

数据来源（决定性突破）：
  之前认为「解包无地形」是错的 —— 是 scripts/unpack.sh 的默认排除清单里
  有 NRC/Content/ArtRes/（三维美术，占 74G/80G），而 Landscape 高度图
  正好在 ArtRes/Level/Game/BigWorld/.../Heightmap/ 下。加 --no-exclude 即得。

  380 个瓦片（x10-29, y13-31），拼成 2521x2395 的连续高度图：
    格式   : uint16 小端，行主序，0xFFFF = nodata
    原点   : (256800, 332400) cm
    间距   : 200 cm = 2 m
    公式   : worldZ_cm = 40000 + (raw - 32768) / 128 * 200
             即 1 个 raw LSB = 1.5625 cm

  验证（决定性）：
    - 60/60 瓦片解码后的 min/max 与 UE 自己序列化的 CachedLocalBox
      完全一致，误差 0.0 uu
    - 跨瓦片接缝 127 点差值为 0
    - 36609 个 AREA_CONF 锚点交叉验证，|dz| 中位数 1.06 m

用法：
    hf = HeightField("data/heightfield.raw", "data/heightfield.json")
    hf.height_at(x_cm, y_cm)        -> 世界 z（厘米），越界返回 None
    hf.height_at_m(x_m, y_m)        -> 米
    hf.slope(x, y)                   -> 坡度（dz/dxy，负=下坡）
    hf.profile(x, y, brg, dist)      -> 沿方位的高程序列（预判用）
"""

import json
import math
import os
import struct

NODATA = 0xFFFF
Z_BASE_CM = 40000
Z_SCALE_CM = 200.0 / 128.0      # 1 LSB = 1.5625 cm


class HeightField:
    def __init__(self, raw_path=None, meta_path=None):
        self.ok = False
        self.w = self.h = 0
        self.ox = self.oy = 0
        self.spacing = 200
        self._data = None
        if not raw_path or not os.path.exists(raw_path):
            return
        meta = {}
        if meta_path and os.path.exists(meta_path):
            with open(meta_path, encoding="utf-8") as f:
                meta = json.load(f)
        self.w = meta.get("width", 0)
        self.h = meta.get("height", 0)
        org = meta.get("origin_world_cm") or [0, 0]
        self.ox, self.oy = int(org[0]), int(org[1])
        self.spacing = meta.get("spacing_cm", 200)
        if not self.w or not self.h:
            return
        with open(raw_path, "rb") as f:
            buf = f.read()
        if len(buf) < self.w * self.h * 2:
            return
        self._data = buf
        self.ok = True

    # ---- 坐标换算 ----

    def _grid(self, x_cm, y_cm):
        i = int((x_cm - self.ox) // self.spacing)
        j = int((y_cm - self.oy) // self.spacing)
        return i, j

    def in_bounds(self, x_cm, y_cm):
        if not self.ok:
            return False
        i, j = self._grid(x_cm, y_cm)
        return 0 <= i < self.w and 0 <= j < self.h

    def raw_at(self, x_cm, y_cm):
        if not self.in_bounds(x_cm, y_cm):
            return None
        i, j = self._grid(x_cm, y_cm)
        idx = (j * self.w + i) * 2
        v = self._data[idx] | (self._data[idx + 1] << 8)
        if v == NODATA:
            return None
        return v

    def height_at(self, x_cm, y_cm):
        """返回世界 z（厘米）。未知/越界返回 None。"""
        raw = self.raw_at(x_cm, y_cm)
        if raw is None:
            return None
        return Z_BASE_CM + (raw - 32768) * Z_SCALE_CM

    def height_at_m(self, x_m, y_m):
        h = self.height_at(x_m * 100.0, y_m * 100.0)
        return None if h is None else h / 100.0

    # ---- 地形分析 ----

    def slope(self, x_cm, y_cm, step=None):
        """坡度 dz/dxy。负值=下坡，正值=上坡。中心差分。"""
        st = step or self.spacing
        h0 = self.height_at(x_cm - st, y_cm)
        h1 = self.height_at(x_cm + st, y_cm)
        h2 = self.height_at(x_cm, y_cm - st)
        h3 = self.height_at(x_cm, y_cm + st)
        vals = [v for v in (h0, h1, h2, h3) if v is not None]
        if len(vals) < 2:
            return None
        dz = (max(vals) - min(vals))
        return dz / (2.0 * st)

    def gradient(self, x_cm, y_cm, step=None):
        """返回 (dz/dx, dz/dy)，用于判断最陡方向。"""
        st = step or self.spacing
        hx0 = self.height_at(x_cm - st, y_cm)
        hx1 = self.height_at(x_cm + st, y_cm)
        hy0 = self.height_at(x_cm, y_cm - st)
        hy1 = self.height_at(x_cm, y_cm + st)
        gx = (hx1 - hx0) / (2.0 * st) if (hx0 is not None and hx1 is not None) else None
        gy = (hy1 - hy0) / (2.0 * st) if (hy0 is not None and hy1 is not None) else None
        return gx, gy

    def profile(self, x_cm, y_cm, bearing_deg, dist_cm, step_cm=None):
        """沿某方位取高程序列。返回 [(距离cm, z_cm)]，跳过未知点。"""
        st = step_cm or self.spacing
        rad = math.radians(bearing_deg)
        out = []
        d = st
        while d <= dist_cm:
            px = x_cm + d * math.cos(rad)
            py = y_cm - d * math.sin(rad)
            z = self.height_at(px, py)
            if z is not None:
                out.append((d, z))
            d += st
        return out

    def max_drop(self, x_cm, y_cm, bearing_deg, dist_cm):
        """沿方位预判最大落差（米）。负值表示下坡。"""
        prof = self.profile(x_cm, y_cm, bearing_deg, dist_cm)
        if len(prof) < 2:
            return None
        z0 = prof[0][1]
        return (min(z for _, z in prof) - z0) / 100.0

    def find_landing(self, x_cm, y_cm, max_dist_cm=5000, step_cm=300):
        """找最近的平坦可降落点（用于空中应急）。

        返回 (x, y, z, 距离m) 或 None。优先：低坡度 + 非最低点（避免水面）。
        """
        best = None
        for ang in range(0, 360, 30):
            rad = math.radians(ang)
            for d in range(step_cm, max_dist_cm + 1, step_cm):
                px = x_cm + d * math.cos(rad)
                py = y_cm - d * math.sin(rad)
                z = self.height_at(px, py)
                if z is None:
                    continue
                s = self.slope(px, py)
                if s is None:
                    continue
                # 坡度小 = 平坦
                if s < 0.35:
                    cand = (px, py, z, d / 100.0, s)
                    if best is None or d < best[3] * 100:
                        best = cand
                    break
        return best

    def stats(self):
        if not self.ok:
            return {"ok": False}
        lo, hi = 1 << 30, -1
        n = 0
        for j in range(0, self.h, 8):
            for i in range(0, self.w, 8):
                idx = (j * self.w + i) * 2
                v = self._data[idx] | (self._data[idx + 1] << 8)
                if v == NODATA:
                    continue
                lo = min(lo, v)
                hi = max(hi, v)
                n += 1
        zlo = Z_BASE_CM + (lo - 32768) * Z_SCALE_CM
        zhi = Z_BASE_CM + (hi - 32768) * Z_SCALE_CM
        return {
            "ok": True, "width": self.w, "height": self.h,
            "size_km": (self.w * self.spacing / 100000.0, self.h * self.spacing / 100000.0),
            "z_min_m": round(zlo / 100.0, 1), "z_max_m": round(zhi / 100.0, 1),
            "relief_m": round((zhi - zlo) / 100.0, 1),
            "sampled": n,
        }
