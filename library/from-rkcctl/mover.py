"""精确移动：把「走 N 个单位」变成可重复的操作。

原理：
  摇杆是**绝对方向控制**（实测 lx=cos(方位), ly=-sin(方位)），角色朝该方向走。
  速度由「推杆幅度 x 保持时长」决定，但游戏内速度不是线性的：
  推满时约 V_MAX 单位/秒，推一半会慢但不成比例。

  因此标定采用**闭环 + 标定表**两步：
    1) calibrate() 实测若干幅度下的实际速度，得到 幅度->速度 曲线
    2) move() 用标定值算时长，走完再用抓包实测校正（残差 < tol 即成功）

  这样既「可重复」（同参数同距离），又「不机械」（见 humanize 模块叠加扰动）。
"""
import math
import time

from . import geo

# 实测标定默认值（正龙乐园/卡洛西亚实测，推满约 480 单位/秒）
DEFAULT_SPEED = {
    32767: 480.0,
    24000: 400.0,
    16000: 300.0,
    8000: 190.0,
}


class Mover:
    def __init__(self, pad, get_pos, get_map=None, speed_table=None):
        self.pad = pad                # rkc_client 模块
        self.get_pos = get_pos        # () -> dict(x,y,z,heading,stop)
        self.get_map = get_map        # (scene_res_id) -> geo.GameMap or None
        self.speed = dict(speed_table or DEFAULT_SPEED)

    # ---- 方向与幅度 ----

    def _dir_to_stick(self, deg, magnitude):
        r = math.radians(deg)
        return int(magnitude * math.cos(r)), int(-magnitude * math.sin(r))

    def _speed_for(self, magnitude):
        """查表插值出该幅度下的速度(单位/秒)。"""
        keys = sorted(self.speed)
        if magnitude <= keys[0]:
            return self.speed[keys[0]] * (magnitude / float(keys[0]))
        if magnitude >= keys[-1]:
            return self.speed[keys[-1]]
        for i in range(1, len(keys)):
            lo, hi = keys[i-1], keys[i]
            if lo <= magnitude <= hi:
                t = (magnitude - lo) / float(hi - lo)
                return geo.lerp(self.speed[lo], self.speed[hi], t)
        return self.speed[keys[-1]]

    # ---- 标定 ----

    def calibrate(self, magnitudes=(32000, 24000, 16000, 8000), ms=1200, samples=2):
        """实测各幅度下的速度，更新标定表。返回 {幅度: 单位/秒}。"""
        table = {}
        for mag in magnitudes:
            speeds = []
            for _ in range(samples):
                p0 = self.get_pos()
                hd = p0.get("heading") or 0
                lx, ly = self._dir_to_stick(hd, mag)
                self.pad.stick(lx, ly, ms)
                time.sleep(0.35)
                p1 = self.get_pos()
                d = geo.dist((p0["x"], p0["y"]), (p1["x"], p1["y"]))
                speeds.append(d / (ms / 1000.0))
                time.sleep(0.3)
            if speeds:
                table[mag] = sum(speeds) / len(speeds)
        self.speed.update(table)
        return table

    # ---- 精确移动 ----

    def move(self, distance, heading=None, magnitude=32000, tol=120, max_iters=4):
        """沿 heading(默认当前朝向)走 distance 单位，闭环校正到 tol 以内。

        返回 (实际位移, 迭代次数, 是否达标)
        """
        p0 = self.get_pos()
        origin = (p0["x"], p0["y"])
        if heading is None:
            heading = p0.get("heading") or 0

        remaining = float(distance)
        it = 0
        traveled = 0.0
        ok = False
        for it in range(1, max_iters + 1):
            if abs(remaining) < tol:
                ok = True
                break
            v = self._speed_for(magnitude)
            ms = int(abs(remaining) / v * 1000)
            ms = max(120, min(ms, 6000))          # 单次不超过 6 秒
            lx, ly = self._dir_to_stick(heading, magnitude)
            self.pad.stick(lx, ly, ms)
            time.sleep(0.30)
            p1 = self.get_pos()
            traveled = geo.dist(origin, (p1["x"], p1["y"]))
            remaining = distance - traveled
        if abs(remaining) < tol:
            ok = True
        return traveled, it, ok

    def move_to(self, target, tol=150, max_rounds=30, magnitude=32000, blocked_check=True):
        """走到世界坐标 target，逐轮校正方向。返回 (是否到达, 轮数, 卡住原因)"""
        stuck = 0
        last = None
        for i in range(max_rounds):
            p = self.get_pos()
            cur = (p["x"], p["y"])
            d = geo.dist(cur, target)
            if d < tol:
                return True, i, None

            # 边界与可走性检查
            gm = self.get_map(p.get("sceneResId")) if self.get_map else None
            if gm is not None:
                nx, ny = gm.clamp(target[0], target[1])
                target = (nx, ny)
                if not gm.walkable(cur[0], cur[1]):
                    # 当前就在非可走区（可能刚落点），先不管，继续走
                    pass

            want = geo.bearing(cur, target)
            lx, ly = self._dir_to_stick(want, magnitude)
            # 近了减速，避免冲过头
            if d < 800:
                lx, ly = int(lx * 0.6), int(ly * 0.6)
            ms = int(min(1600, max(250, d / self._speed_for(magnitude) * 1000)))
            self.pad.stick(lx, ly, ms)
            time.sleep(0.2)

            if blocked_check:
                p2 = self.get_pos()
                cur2 = (p2["x"], p2["y"])
                if last is not None and geo.dist(last, cur2) < 25:
                    stuck += 1
                    if stuck >= 3:
                        return False, i, "stuck"
                else:
                    stuck = 0
                last = cur2
        return False, max_rounds, "max_rounds"
