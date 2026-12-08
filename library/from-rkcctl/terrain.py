"""轨迹累积地形：从抓包轨迹还原真实地形高度。

为什么需要它：
  解包数据里没有地形模型（已确认：无 .umap/.mesh/landscape/heightmap 贴图），
  AREA_CONF 的 z 只是区域锚点高度（圣龙乐园跨度仅 26m，而实际游戏落差上百米）。
  唯一可靠的真实高度来源是**玩家实际走过的位置** —— 抓包每个移动包都带 xyz。

设计：
  20m x 20m 网格（世界坐标 / 2000 取整）。
  每格记录高度统计 + 水位 + 卡死次数。
  跑得越多，地形越完整；新场景第一次进入时是空白，不伪造数据。
"""
import json
import math
import os

# 网格精度：1 米。按用户要求「坐标精度可以设置为米」——
# 5 米太粗（会把相邻坡地平均掉、悬崖检测失效），厘米级又没必要。
# 内部仍用厘米做键（协议单位），对外接口用米。
GRID = 100           # 网格 = 1 米 = 100 厘米
Z_WATER_EPS = 50     # 判定"水面"的容差（厘米）


class Cell:
    __slots__ = ("zmin", "zmax", "zsum", "n", "water_z", "blocked", "last_ts")

    def __init__(self):
        self.zmin = None
        self.zmax = None
        self.zsum = 0
        self.n = 0
        self.water_z = None   # 触发游泳时记录的 z（水位）
        self.blocked = 0      # 卡死次数
        self.last_ts = 0

    def add(self, z, ts=0):
        if self.zmin is None or z < self.zmin:
            self.zmin = z
        if self.zmax is None or z > self.zmax:
            self.zmax = z
        self.zsum += z
        self.n += 1
        if ts:
            self.last_ts = ts

    @property
    def zavg(self):
        return self.zsum / self.n if self.n else None

    def to_dict(self):
        return {"zmin": self.zmin, "zmax": self.zmax, "zsum": self.zsum,
                "n": self.n, "water_z": self.water_z, "blocked": self.blocked,
                "last_ts": self.last_ts}

    @classmethod
    def from_dict(cls, d):
        c = cls()
        c.zmin = d.get("zmin")
        c.zmax = d.get("zmax")
        c.zsum = d.get("zsum", 0)
        c.n = d.get("n", 0)
        c.water_z = d.get("water_z")
        c.blocked = d.get("blocked", 0)
        c.last_ts = d.get("last_ts", 0)
        return c


class TerrainMemory:
    """按场景维护的地形记忆。"""

    def __init__(self, path=None):
        self.path = path
        self.scenes = {}    # scene_res_id -> {(gx,gy): Cell}
        self.water_level = {}  # scene_res_id -> 估算水位
        if path and os.path.exists(path):
            self.load()

    # ---- 网格 ----

    @staticmethod
    def cell_of(x, y):
        return (int(x) // GRID, int(y) // GRID)

    # ---- 记录 ----

    def observe(self, scene, x, y, z, move_mode=0, ts=0):
        """记录一个足迹点。move_mode 11/12/13 = 游泳，据此推断水位。"""
        cells = self.scenes.setdefault(scene, {})
        key = self.cell_of(x, y)
        c = cells.get(key)
        if c is None:
            c = Cell()
            cells[key] = c
        c.add(z, ts)
        # 实测（2026-12-04）：moveMode=4 才是游泳（SRAT_SWIM=4）；11/12/13 是另一套枚举
        if move_mode in (4, 11, 12, 13):
            # 游泳状态下的 z 就是水面高度
            if c.water_z is None or z < c.water_z:
                c.water_z = z

    def mark_blocked(self, scene, x, y):
        """记录一次卡死（该格视为动态障碍）。"""
        cells = self.scenes.setdefault(scene, {})
        key = self.cell_of(x, y)
        c = cells.get(key)
        if c is None:
            c = Cell()
            cells[key] = c
        c.blocked += 1


    # ---- 米制接口（对外用米，内部厘米） ----

    def height_at_m(self, scene, x_m, y_m):
        """按米查询高度（返回米）。"""
        h = self.height_at(scene, int(x_m * 100), int(y_m * 100))
        return None if h is None else h / 100.0

    def water_at_m(self, scene, x_m, y_m):
        w = self.water_at(scene, int(x_m * 100), int(y_m * 100))
        return None if w is None else w / 100.0

    def known_m(self, scene, x_m, y_m):
        return self.known(scene, int(x_m * 100), int(y_m * 100))

    def observe_m(self, scene, x_m, y_m, z_m, move_mode=0, ts=0):
        """按米记录足迹。"""
        self.observe(scene, int(x_m * 100), int(y_m * 100), int(z_m * 100), move_mode, ts)

    # ---- 查询 ----

    def height_at(self, scene, x, y):
        """返回该点的已知高度；未知返回 None（不伪造）。"""
        cells = self.scenes.get(scene) or {}
        c = cells.get(self.cell_of(x, y))
        return c.zavg if c else None

    def height_range(self, scene, x, y):
        cells = self.scenes.get(scene) or {}
        c = cells.get(self.cell_of(x, y))
        if not c:
            return None
        return (c.zmin, c.zmax)

    def known(self, scene, x, y):
        cells = self.scenes.get(scene) or {}
        return self.cell_of(x, y) in cells

    def is_blocked(self, scene, x, y, threshold=2):
        cells = self.scenes.get(scene) or {}
        c = cells.get(self.cell_of(x, y))
        return bool(c and c.blocked >= threshold)

    def water_at(self, scene, x, y):
        """返回该点的水位；未知返回 None。"""
        cells = self.scenes.get(scene) or {}
        c = cells.get(self.cell_of(x, y))
        return c.water_z if c else None

    def scene_water_level(self, scene):
        """该场景的估算水位：所有 water_z 的中位数。"""
        if scene in self.water_level:
            return self.water_level[scene]
        cells = self.scenes.get(scene) or {}
        ws = sorted(c.water_z for c in cells.values() if c.water_z is not None)
        if not ws:
            return None
        v = ws[len(ws) // 2]
        self.water_level[scene] = v
        return v

    def is_likely_water(self, scene, x, y, drop=30):
        """该点是否可能是水：有已知高度且低于水位 drop 厘米。"""
        wl = self.scene_water_level(scene)
        if wl is None:
            return False
        h = self.height_at(scene, x, y)
        if h is None:
            return False
        return h <= wl + drop

    def stats(self, scene=None):
        if scene is not None:
            cells = self.scenes.get(scene) or {}
            return {"scene": scene, "cells": len(cells),
                    "water": self.scene_water_level(scene)}
        return {"scenes": {s: len(c) for s, c in self.scenes.items()}}

    # ---- 持久化 ----

    def save(self, path=None):
        path = path or self.path
        if not path:
            return
        out = {}
        for scene, cells in self.scenes.items():
            out[str(scene)] = {("%d,%d" % k): c.to_dict() for k, c in cells.items()}
        tmp = path + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(out, f, ensure_ascii=False)
        os.replace(tmp, path)

    def load(self, path=None):
        path = path or self.path
        if not path or not os.path.exists(path):
            return
        with open(path, encoding="utf-8") as f:
            d = json.load(f)
        for scene, cells in d.items():
            m = {}
            for k, v in cells.items():
                gx, gy = k.split(",")
                m[(int(gx), int(gy))] = Cell.from_dict(v)
            self.scenes[int(scene)] = m
        self.water_level = {}


def slope(dz, dxy):
    """坡度：高度变化 / 水平距离。负数表示下坡。"""
    if dxy <= 0:
        return 0.0
    return dz / dxy
