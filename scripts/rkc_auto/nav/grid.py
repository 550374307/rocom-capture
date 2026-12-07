"""栅格地图 —— 把高度场/水域图变成可寻路的网格。

数据源(已验证精度):
  heightfield.raw  2521x2395, uint16 LE, 0xFFFF=nodata, 间距 200cm
                   worldZ_cm = 40000 + (raw - 32768)/128*200
                   精度: 60/60 瓦片与 UE 引擎值误差 0.0; 36609 锚点中位误差 1.06m
  waterfield.raw   同尺寸, bit-per-cell, 1=水, 973210 个水格
  原点 origin_world_cm = [256800, 332400]

类比汽车导航:
  这个模块就是「路网数据」——把连续的世界切成格子, 每格标出
  能不能走、多高、是不是水。A* 在上面跑就是路径规划。
"""

import json
import os

import numpy as np

DATA_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "navdata")

NODATA = 0xFFFF

# 可通行判定阈值(本模块专属)
MAX_STEP_CM = 200.0     # 相邻格最大高差(单步跨越能力)。200cm 间距下 200cm 高差 = 45度
MAX_SLOPE = 1.00        # 最大坡度(高差/间距), 1.0 = 45度
# 注: 早期设 120cm/0.6(31度) 过严 —— 实测航点间有 5866cm 落差的陡坡,
# 按 31 度会判为不可通行导致 A* 完全找不到路。放宽到 45 度后
# 陡坡仍能走, 只是代价高(A* 会优先选缓坡)。
WATER_PENALTY = 8.0     # 走水格的代价倍数(游泳耗体力, 尽量绕开)
SOFT_STEP_CM = 60.0     # 超过此高差算「吃力」, 额外加代价


class Grid:
    """一张世界的可寻路网格。"""

    def __init__(self, data_dir=None):
        d = data_dir or DATA_DIR
        with open(os.path.join(d, "heightfield.json"), encoding="utf-8") as f:
            meta = json.load(f)
        self.w = int(meta["width"])
        self.h = int(meta["height"])
        self.ox, self.oy = meta["origin_world_cm"]
        self.spacing = float(meta["spacing_cm"])
        self.meta = meta

        raw = np.fromfile(os.path.join(d, "heightfield.raw"), dtype="<u2")
        if raw.size != self.w * self.h:
            raise ValueError("heightfield 尺寸不符: %d != %d" % (raw.size, self.w * self.h))
        self.hraw = raw.reshape(self.h, self.w)

        z = np.full(self.hraw.shape, np.nan, dtype="float32")
        valid = self.hraw != NODATA
        z[valid] = 40000.0 + (self.hraw[valid].astype("float32") - 32768.0) / 128.0 * 200.0
        self.z = z
        self.valid = valid

        self.water = None
        wp = os.path.join(d, "waterfield.raw")
        if os.path.exists(wp):
            nb = (self.w * self.h + 7) // 8
            bits = np.fromfile(wp, dtype=np.uint8, count=nb)
            if bits.size == nb:
                self.water = np.unpackbits(bits)[: self.w * self.h].reshape(self.h, self.w).astype(bool)

    def to_cell(self, x, y):
        """世界坐标(cm) -> 格坐标 (col, row)。"""
        return (int(round((x - self.ox) / self.spacing)),
                int(round((y - self.oy) / self.spacing)))

    def to_world(self, c, r):
        return (self.ox + c * self.spacing, self.oy + r * self.spacing)

    def in_bounds(self, c, r):
        return 0 <= c < self.w and 0 <= r < self.h

    def height(self, c, r):
        if not self.in_bounds(c, r):
            return None
        v = self.z[r, c]
        return None if np.isnan(v) else float(v)

    def is_water(self, c, r):
        if self.water is None or not self.in_bounds(c, r):
            return False
        return bool(self.water[r, c])

    def passable(self, c, r):
        return self.height(c, r) is not None

    def step_cost(self, c0, r0, c1, r1, avoid_water=True):
        """相邻格移动代价。None = 不可通行(高差/坡度超限)。"""
        z0 = self.height(c0, r0)
        z1 = self.height(c1, r1)
        if z0 is None or z1 is None:
            return None
        dz = z1 - z0
        # 只用高差判定, **不再叠加坡度** —— 200cm 间距下 200cm 高差已等于 45 度,
        # 再加一道 MAX_SLOPE 会让 A* 比连通性预检更严格, 出现
        # 「预检说连通但 A* 找不到路」的不一致(实测踩过)。
        if abs(dz) > MAX_STEP_CM:
            return None
        cost = 1.0
        if abs(dz) > SOFT_STEP_CM:
            cost += (abs(dz) - SOFT_STEP_CM) / SOFT_STEP_CM * 0.8
        if avoid_water and self.is_water(c1, r1):
            cost *= WATER_PENALTY
        return cost

    def stats(self):
        n_valid = int(self.valid.sum())
        n_water = int(self.water.sum()) if self.water is not None else 0
        return {
            "size": [self.w, self.h],
            "spacing_cm": self.spacing,
            "origin": [self.ox, self.oy],
            "valid_cells": n_valid,
            "valid_ratio": round(n_valid / float(self.w * self.h), 4),
            "water_cells": n_water,
            "cov_m": [self.w * self.spacing / 100.0, self.h * self.spacing / 100.0],
        }