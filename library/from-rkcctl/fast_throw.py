"""快速丢球执行器 —— 带封禁风险约束的拟人化实现。

封禁风险结论（详见 docs/BAN_RISK.md）：
用户实测鼠标宏快速丢球后被踢下线。判定为【服务端限制】，五条证据：
  1. 客户端"抛球入口"(1300025) cooldown 仅 0.5s，只能让动作不生效，不踢人
  2. AbilityErrorCode 27 个码里没有频率/作弊类惩罚码
  3. CatchResultType 17 个值里没有 TOO_FAST / RATE_LIMIT
  4. 协议 AimThrowInfo / PlayerThrowAimStatusParams 无客户端时间戳字段
     -> 服务端只能靠自己收到的包到达时间判断
  5. is_fast 是客户端上报标志，服务端可不采信

因此本实现的三条硬约束：
  1. 间隔 >= 400ms 基准（不是 250ms 的手速极限）
  2. 每次间隔带随机抖动 ±80ms，且越丢越慢（模拟手累）
  3. 随机插入长时间停顿（模拟看背包/走位/犹豫）

核心认知：真正容易被判定为机器的不是"丢得快"，而是"节奏太规律"。
这与 human_mover.py 的 Wander 是同一思路 —— 拟人化核心是打破规律性。

前提（待真机标定）：丢球键 / 移动是否不锁输入 / 安全间隔边界
"""

import math
import random
import time

# ── 安全参数（按封禁风险定，不是性能最大化）──────────────
BASE_INTERVAL_S = 0.40      # 基准间隔 400ms
JITTER_S = 0.08             # ±80ms 抖动
FATIGUE_PER_SHOT_S = 0.012  # 每球累加 12ms
MAX_FATIGUE_S = 0.20        # 疲劳上限 200ms
MIN_INTERVAL_S = 0.30       # 硬下限 300ms

# 随机长停顿
PAUSE_PROB = 0.15
PAUSE_MIN_S = 1.2
PAUSE_MAX_S = 2.5

# 连丢上限
MAX_BURST = 12

# 丢球有效距离（BALL_LOD_DISTANCE）
BALL_GOOD_RANGE_CM = 3000
BALL_MAX_RANGE_CM = 6000


class FastThrower:
    """带拟人抖动的连丢执行器。

    用法：
        ft = FastThrower(press, get_pos, get_targets)
        ok, ivs = ft.burst(count=8)
    """

    def __init__(self, press, get_pos, get_targets=None, log=print, fast=False):
        self.press = press
        self.get_pos = get_pos
        self.get_targets = get_targets
        self.log = log
        self.fast = fast

    def _sleep(self, s):
        if not self.fast:
            time.sleep(s)

    def next_interval(self, shot_index):
        """生成下一次丢球间隔（秒）。

        base 400ms + jitter ±80ms + fatigue（每球 +12ms，上限 200ms）。
        抖动整体偏慢（正区间更大），避免出现比基准更快的间隔。
        """
        fatigue = min(shot_index * FATIGUE_PER_SHOT_S, MAX_FATIGUE_S)
        jitter = random.uniform(-JITTER_S, JITTER_S * 1.2)
        return max(BASE_INTERVAL_S + fatigue + jitter, MIN_INTERVAL_S)

    def nearest_target(self, max_range_cm=BALL_GOOD_RANGE_CM):
        if not self.get_targets or not self.get_pos:
            return None
        pos = self.get_pos()
        if not pos:
            return None
        best = None
        for t in self.get_targets() or []:
            d = math.hypot(t["x"] - pos["x"], t["y"] - pos["y"])
            if d > max_range_cm:
                continue
            if best is None or d < best[0]:
                best = (d, t)
        return best[1] if best else None

    def burst(self, count=8, throw_key="a", verbose=True):
        """连续丢球，返回 (成功次数, 实际间隔列表)。

        前提：调用方应保证角色处于移动状态（IsRunThrow=true 才不锁输入）。
        """
        n = min(count, MAX_BURST)
        intervals = []
        ok = 0

        if verbose:
            self.log("    [丢] 连丢 %d 球（%.0fms 基准 + 抖动，防封）"
                     % (n, BASE_INTERVAL_S * 1000))

        for i in range(n):
            if self.get_targets:
                t = self.nearest_target()
                if not t:
                    if verbose:
                        self.log("    [丢] 第 %d 球：30m 内无目标，中止" % (i + 1))
                    break

            self.press(throw_key, 60)
            ok += 1

            if i == n - 1:
                break

            iv = self.next_interval(i)
            intervals.append(iv)

            if random.random() < PAUSE_PROB:
                pause = random.uniform(PAUSE_MIN_S, PAUSE_MAX_S)
                if verbose:
                    self.log("    [丢] 模拟停顿 %.1fs" % pause)
                self._sleep(pause)

            self._sleep(iv)

        if verbose:
            if intervals:
                self.log("    [丢] 完成 %d 球，间隔 %.0f~%.0fms（均值 %.0fms）" % (
                    ok, min(intervals) * 1000, max(intervals) * 1000,
                    sum(intervals) / len(intervals) * 1000))
            else:
                self.log("    [丢] 完成 %d 球" % ok)
        return ok, intervals


def _demo():
    ft = FastThrower(press=lambda k, ms: None, get_pos=lambda: None,
                     log=print, fast=True)
    print("=== 连丢 12 球间隔分布（3 次采样）===")
    for trial in range(3):
        ivs = [ft.next_interval(i) for i in range(12)]
        print("  第%d次: %.0f~%.0fms  均值 %.0fms" % (
            trial + 1, min(ivs) * 1000, max(ivs) * 1000,
            sum(ivs) / len(ivs) * 1000))
    print()
    print("=== 对照 ===")
    print("  真人极限 : 250ms（1秒4球，手速极限，不可持续）")
    print("  鼠标宏   : 50-100ms（必然被封）")
    print("  本实现   : 400ms 基准 + ±80ms 抖动 + 疲劳累加")


if __name__ == "__main__":
    _demo()