"""闭环移动器 v4 —— 修正控制律。

关键 bug 修复（v3 的错误）：
  v3 把误差累加到 theta 上，但 heading 在每段移动后都会变化，
  累加会把历史误差带进来，导致振荡（实测 θ=186° 时一次 -26°，一次 -112°）。

  正确关系（已实测确认）：
    world_deg = heading + theta      （theta 在 ±90° 内有效）
    => theta = want_deg - heading    （每段重新计算，不累加）

  实测证据：
    ly=-32767 (θ=0) 时「位移方位 - heading = 0.1°」=> world = heading ✓

  另一发现：**必须推满 32767**，低于 24000 完全不动（死区）。

  分段策略：
    单段 800ms（约 3m），每段重读 heading 重算 θ，
    剩余距离不足一段时缩短时长，避免冲过头。
"""

import math
import time

MAG_FULL = 32767
SEG_MS = 400
SPEED_CMS = 380.0     # 实测 3.8 m/s     # 实测 3.8 m/s


class ClosedLoopMover:
    def __init__(self, get_pos, stick_fn, neutral_fn, log=print):
        self.get_pos = get_pos
        self.stick = stick_fn
        self.neutral = neutral_fn
        self.log = log

    def _push(self, theta_deg, ms):
        r = math.radians(theta_deg)
        lx = int(MAG_FULL * math.sin(r))
        ly = int(-MAG_FULL * math.cos(r))
        self.stick(lx, ly, ms)
        time.sleep(0.15)     # 等输入生效
        self.neutral()
        time.sleep(0.85)     # 等位置更新（抓包延迟 1-2s，取 0.85s 折中）

    def walk_to(self, tx, ty, tol_m=3.0, max_iter=60, verbose=True):
        total = 0.0
        stuck = 0

        for i in range(max_iter):
            p = self.get_pos()
            if not p:
                time.sleep(0.3)
                continue
            dx, dy = tx - p["x"], ty - p["y"]
            dist = math.hypot(dx, dy)
            if dist <= tol_m * 100:
                if verbose:
                    self.log("    到达（%d 段，累计 %.1fm）" % (i, total))
                return True, i, total

            want = math.degrees(math.atan2(dy, dx))
            heading = p.get("heading", 0.0)

            # 核心：每段重算，不累加
            theta = want - heading
            while theta > 180:
                theta -= 360
            while theta < -180:
                theta += 360

            # 剩余不足一段就缩短
            ms = SEG_MS
            if dist < SPEED_CMS * SEG_MS / 1000.0 * 100:
                ms = max(280, int(dist / SPEED_CMS * 1000))

            p0 = p
            self._push(theta, ms)
            p1 = self.get_pos()
            if not p1:
                continue
            moved = math.hypot(p1["x"] - p0["x"], p1["y"] - p0["y"]) / 100.0
            total += moved

            if moved < 0.4:
                stuck += 1
                if verbose:
                    self.log("    [%d] 未移动 %d 次 (θ=%.0f°)" % (i + 1, stuck, theta))
                if stuck >= 5:
                    # 连续不动：可能界面遮挡/战斗中/失焦
                    self.log("    连续 %d 次未移动，判定受阻" % stuck)
                    return False, i, total
                continue

            stuck = 0
            actual = math.degrees(math.atan2(p1["y"] - p0["y"], p1["x"] - p0["x"]))
            if verbose:
                self.log("    [%d] h=%.0f° θ=%.0f° 实际%.0f° 期望%.0f° 走%.1fm 剩%.1fm" % (
                    i + 1, heading, theta, actual, want, moved, dist / 100))

        return False, max_iter, total
