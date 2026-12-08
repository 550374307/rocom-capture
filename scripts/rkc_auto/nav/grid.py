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

# ── 可通行判定阈值 ──────────────────────────────────────
# 2026-12-08 重定: 之前 MAX_STEP_CM=200(45度) 允许直接爬悬崖, 实测角色会
# 卡在陡坡中间体力耗尽, 不上不下。改成两档:
#
#   走上去   <= CLIMB_STEP_CM    正常行走可越过的高差
#   跳上去   <= JUMP_MAX_CM      按跳跃键可越过的额外高差(扣体力)
#   过不去   >  JUMP_MAX_CM      不可通行
#
# JUMP_MAX_CM 的实测依据(dump 84431 个移动包筛地面模式下的 z 上升):
#   单包 dz 中位 33cm, P90 92cm, 最大 167cm
# 与 ADVANCED_OPS.md 的陆跳参数吻合(初速 520cm/s -> 理论最高 138cm,
# 跑动起跳叠加初速后可达 167cm)。取 160cm 留 7cm 余量。
CLIMB_STEP_CM = 120.0   # 正常行走能越过的高差(约 31 度)
JUMP_MAX_CM   = 160.0   # 跳跃能越过的高差(实测最大 167)
JUMP_STEP_CM  = 160.0   # 单次跳跃可跨越的高差上限

# 跳跃的额外代价: 跳跃要按空格+扣体力, 能走就别跳。
# 1.5 表示「跳一格相当于走 1.5 格」, 让 A* 优先选可走的路。
JUMP_PENALTY = 1.5

# 涉水代价。2026-12-08 从 8.0 提到 50.0 —— 实测 A* 会为了省几步路直接游河,
# 而桥往往就在不远处。50 倍让「绕桥」远比「游泳」划算:
#   过河游 2000cm 代价 = 10 格 x 50 = 500
#   绕桥多走 3000cm   = 15 格 x 1  = 15
# 只要桥在 50 格(100m)内, A* 都会选桥。
WATER_PENALTY = 50.0

SOFT_STEP_CM = 60.0     # 超过此高差算「吃力」, 额外加代价

# 体力预算: 爬坡/跳跃/游泳都从同一个池扣。
# GAME_MECHANICS.md: 飞行 24/秒, 游泳 17/秒, 攀爬也在扣(ON_UPDATE_VITALITY_COST)。
# 跳跃一次扣多少没有精确实测, 按「一次跳 = 0.5 秒攀爬」估 = 12 点。
STAMINA_PER_JUMP = 12.0
STAMINA_PER_CLIMB_100CM = 4.0   # 每爬升 100cm 的体力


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
        """相邻格移动代价。None = 不可通行。

        两档判定(2026-12-08 重定):
          |dz| <= CLIMB_STEP_CM   正常走上去
          |dz| <= JUMP_MAX_CM     需要跳跃(代价 x JUMP_PENALTY)
          |dz| >  JUMP_MAX_CM     过不去

        旧版 MAX_STEP_CM=200 把「跳才能上」和「走就能上」混为一谈,
        结果 A* 会规划直接爬 45 度陡坡, 角色爬到一半体力耗尽卡住。
        """
        z0 = self.height(c0, r0)
        z1 = self.height(c1, r1)
        if z0 is None or z1 is None:
            return None
        adz = abs(z1 - z0)

        if adz > JUMP_MAX_CM:
            return None

        cost = 1.0
        if adz > CLIMB_STEP_CM:
            # 必须跳: 加代价, 让 A* 优先选能走的路
            cost *= JUMP_PENALTY
        elif adz > SOFT_STEP_CM:
            cost += (adz - SOFT_STEP_CM) / SOFT_STEP_CM * 0.8

        if avoid_water and self.is_water(c1, r1):
            cost *= WATER_PENALTY

        # 下坡落差代价（2026-12-09 接入）
        # 依据 gamedata/falldamage.go 的实测模型:
        #   落差 < 15m    不扣血
        #   15 ~ 17m      扣 1（开始扣血）
        #   17 ~ 42m      线性 1 -> 4
        #   42 ~ 47m      线性 4 -> 6
        #   >= 47m        扣满 6 = 摔死
        # A* 是逐步搜索，单步落差很小，但连续下坡会累积。
        # 这里只对单步下坡 > 2m 加价，让 A* 偏好缓坡绕开陡降。
        # 注意用带符号的 dz = z1 - z0（adz 是绝对值，看不出上下）。
        dz = z1 - z0
        if dz < -200:
            cost += (abs(dz) - 200) / 100.0 * 0.5
        return cost

    def step_kind(self, c0, r0, c1, r1):
        """这一步的动作类型: "walk" / "jump" / None(不可通行)。

        跑图脚本据此决定按不按跳跃键 —— 光有代价不够, 执行层要知道动作。
        """
        z0 = self.height(c0, r0)
        z1 = self.height(c1, r1)
        if z0 is None or z1 is None:
            return None
        adz = abs(z1 - z0)
        if adz > JUMP_MAX_CM:
            return None
        return "jump" if adz > CLIMB_STEP_CM else "walk"

    def step_stamina(self, c0, r0, c1, r1):
        """这一步要扣多少体力(跳跃 + 爬升 + 游泳)。

        体力是全局共享池(飞行/游泳/攀爬/跳跃同池), 跑图要算总账。
        """
        z0 = self.height(c0, r0)
        z1 = self.height(c1, r1)
        if z0 is None or z1 is None:
            return 0.0
        dz = z1 - z0
        adz = abs(dz)
        st = 0.0
        if adz > CLIMB_STEP_CM:
            st += STAMINA_PER_JUMP
        if dz > 0:
            st += (dz / 100.0) * STAMINA_PER_CLIMB_100CM
        if self.is_water(c1, r1):
            st += 17.0 * 1.7   # 游泳 17/秒, 一格 200cm 约 1.7 秒
        return st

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