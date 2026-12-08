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

## 判定与代价的分层(2026-12-09 合并)

    能不能走   -> CLIMB_STEP_CM / JUMP_MAX_CM 两档（走不过去就返回 None）
    走过去多久 -> SPEED_CMS + RATE 时间/体力模型

这两层此前是**两个会话各自实现的**, 现已合并:
  两档判定来自 A 会话（实测 dump 84431 个移动包得出 160cm 跳跃上限）
  时间/体力来自 B 会话（用户要求「加入体力/时间成本」）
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

# 跳跃的额外代价: 跳跃要按空格+扣体力, 能走就别跳。
JUMP_PENALTY = 1.5

# 攀爬判定的高差门槛。2026-12-08 校准: 原来 >120 就判攀爬,
# 结果 435m 路径算出 630 秒(等效 69cm/s), 大量缓坡被误判成爬行导致成本爆炸。
# 游戏里 60~150cm/格的坡是能直接走上去的。
CLIMB_THRESHOLD_CM = 150.0

# 涉水代价。2026-12-08 从 8.0 提到 50.0 —— 实测 A* 会为了省几步路直接游河,
# 而桥往往就在不远处。50 倍让「绕桥」远比「游泳」划算:
#   过河游 2000cm 代价 = 10 格 x 50 = 500
#   绕桥多走 3000cm   = 15 格 x 1  = 15
WATER_PENALTY = 50.0

SOFT_STEP_CM = 60.0     # 超过此高差算「吃力」, 额外加代价

# 体力预算: 爬坡/跳跃/游泳都从同一个池扣。
STAMINA_PER_JUMP = 12.0
STAMINA_PER_CLIMB_100CM = 4.0


class Grid:
    """一张世界的可寻路网格。"""

    # ══ 移动方式与成本(2026-12-08 用户要求加入体力/时间成本)══════
    #
    # 用户明确的三条规则:
    #   ① 体力模型分「好友牵手」和「单人」:
    #       牵手时恢复速度基本跟上消耗 -> 不用管体力
    #       单人时不落地**不能恢复** -> 体力不足就要规划落地
    #   ② 时间成本: 传送耗时 vs 直接走的耗时, 要综合比较
    #   ③ 各模式的体力消耗与能走的距离需要实测/逆向
    SPEED_CMS = {
        "walk":  309.0,    # 地面移动实测中位(协议层无独立走路档)
        "run":   377.0,    # 长推 ly=32767 实测
        "spurt": 610.0,    # 代码注释
        "swim":  200.0,    # 估计
        "fly":   400.0,    # 估计
        "climb":  90.0,    # MaxClimbingSpeed(攀爬组件)
    }
    # 每秒体力变化(正=恢复, 负=消耗)
    RATE = {
        "walk":  +440.0,   # 实测: 地面移动零消耗且恢复
        "run":   +440.0,
        "spurt": -125.0,   # 配置值
        "swim":  -25.0,    # 实测
        "fly":   -58.0,    # 实测滑翔
        "climb": -20.0,    # 逆向, <300 时 -10
    }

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

    # ── 地形判定(第一层: 能不能走) ────────────────────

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
        """这一步要扣多少体力(跳跃 + 爬升 + 游泳)。"""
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
            st += 17.0 * 1.7
        return st

    # ── 代价模型(第二层: 走过去多久/多少体力) ──────────

    def step_cost_detail(self, c0, r0, c1, r1, avoid_water=True,
                         stamina_left=None, handhold=False,
                         stamina_weight=0.002):
        """相邻格移动代价(含时间与体力)。返回 (cost, mode) 或 None。

        cost 单位约等于「秒」: 时间 + 体力净消耗 * stamina_weight。
        体力恢复时该项为负 -> A* 自然优先选能恢复的路径。

        可通行判定用两档(CLIMB_STEP_CM / JUMP_MAX_CM), 与 step_kind 一致。
        """
        z0 = self.height(c0, r0)
        z1 = self.height(c1, r1)
        if z0 is None or z1 is None:
            return None
        dz = z1 - z0
        adz = abs(dz)

        if adz > JUMP_MAX_CM:
            return None

        # 决定移动方式
        in_water = self.is_water(c1, r1)
        if in_water:
            mode = "swim"
        elif adz > CLIMB_THRESHOLD_CM:
            mode = "climb"
        elif adz > CLIMB_STEP_CM:
            mode = "jump"   # 需要跳跃, 比走慢
        else:
            mode = "walk"

        if avoid_water and in_water:
            mode_penalty = WATER_PENALTY
        else:
            mode_penalty = 1.0

        # 跳跃额外加价(要按空格+扣体力)
        if mode == "jump":
            mode_penalty *= JUMP_PENALTY

        dist = self.spacing
        speed = self.SPEED_CMS.get(mode, 166.0)
        t = dist / max(1.0, speed)          # 秒

        # 体力项
        if handhold:
            rate = +10.0
        elif mode == "climb":
            rate = -20.0
            if stamina_left is not None and stamina_left < 300:
                rate = -10.0
        elif mode == "jump":
            rate = -60.0    # 跳跃瞬时消耗大
        else:
            rate = self.RATE.get(mode, 0.0)
        e = rate * t

        if stamina_left is not None and e < 0 and (-e) > stamina_left:
            return None

        # 下坡落差代价(2026-12-09 接入)
        # 依据 gamedata/falldamage.go: 落差 >15m 开始扣血, >47m 摔死。
        # 单步落差小, 但连续下坡会累积 —— 这里只惩罚陡降。
        if dz < -200:
            t += (adz - 200) / 100.0 * 0.5

        # 代价 = 时间 + 体力消耗惩罚。
        #
        # 【2026-12-09 合并时定稿】只惩罚**消耗**, 不奖励**恢复**。
        #
        # 为什么不奖励恢复: 平地 RATE[walk]=+440/秒, 而一格只走 0.65 秒,
        # 恢复额 285 是时间 0.65 的 400 倍 —— 一旦参与计算, 代价会被
        # 拉到下限, 所有平地代价相同, A* 失去区分能力。
        # 而且「恢复快」本来就是站着的效果, 不该影响选路。
        #
        # 所以: 只有 e<0(消耗)才加代价, e>0(恢复)不加也不减。
        cost = t
        if e < 0:
            cost += (-e) * stamina_weight
        if cost < 0.01:
            cost = 0.01
        cost *= mode_penalty
        return cost, mode

    def step_cost(self, c0, r0, c1, r1, avoid_water=True,
                  stamina_left=None, handhold=False):
        """相邻格移动代价(向后兼容的简化接口)。"""
        r = self.step_cost_detail(c0, r0, c1, r1, avoid_water,
                                  stamina_left, handhold)
        return None if r is None else r[0]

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