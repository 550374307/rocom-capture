"""拟人化：让操作不像机器。

机器特征（要避免的）：
  - 每次按键时长完全相同（350ms 精确重复）
  - 摇杆永远推满 32767
  - 移动是完美直线，中途零停顿
  - 永远走最短路径，从不绕路或走错
  - 24 小时不间断，反应时间恒定

本模块给每个动作叠加符合人类统计特征的小扰动：
  - 时长：正态分布，均值取基准，σ ≈ 12%
  - 幅度：95% 推满，5% 略轻（手滑/换手指）
  - 路径：偶尔小幅偏离再修正（人不会走完美直线）
  - 停顿：低概率随机短暂停顿（看手机、观察环境）
  - 反应：动作之间有 80~300ms 的随机延迟
"""
import random
import time
import math

class Humanizer:
    def __init__(self, seed=None, style="normal"):
        self.rng = random.Random(seed)
        # style 控制扰动强度
        cfg = {
            "precise": dict(ms_sigma=0.04, mag_drop=0.01, wander=0.0,  pause=0.0,  delay=(40, 110)),
            "normal":  dict(ms_sigma=0.12, mag_drop=0.05, wander=0.03, pause=0.02, delay=(80, 300)),
            "relaxed": dict(ms_sigma=0.20, mag_drop=0.12, wander=0.06, pause=0.06, delay=(150, 500)),
        }.get(style, {})
        self.cfg = cfg

    # ---- 时长 ----

    def ms(self, base_ms):
        """给按键/推杆时长加正态扰动。"""
        sigma = self.cfg["ms_sigma"]
        v = self.rng.gauss(base_ms, base_ms * sigma)
        return max(60, int(v))

    # ---- 幅度 ----

    def magnitude(self, max_mag=32000):
        """摇杆幅度：多数推满，少数略轻。"""
        if self.rng.random() < self.cfg["mag_drop"]:
            return int(max_mag * self.rng.uniform(0.72, 0.93))
        return max_mag

    # ---- 方向抖动 ----

    def jitter_heading(self, heading_deg, amount_deg=None):
        """给目标方位角加小抖动，让路径不是完美直线。"""
        if amount_deg is None:
            amount_deg = 360 * self.cfg["wander"]
        if amount_deg <= 0:
            return heading_deg
        return (heading_deg + self.rng.gauss(0, amount_deg / 2)) % 360

    # ---- 停顿 ----

    def maybe_pause(self):
        """低概率随机停顿，模拟人类分心。返回停顿秒数(可能为0)。"""
        if self.rng.random() < self.cfg["pause"]:
            d = self.rng.uniform(0.6, 2.4)
            time.sleep(d)
            return d
        return 0.0

    # ---- 反应延迟 ----

    def delay(self):
        """动作之间的反应时间。"""
        lo, hi = self.cfg["delay"]
        d = self.rng.uniform(lo, hi) / 1000.0
        time.sleep(d)
        return d

    # ---- 组合：拟人推杆 ----

    def stick(self, pad, heading, base_ms, max_mag=32000):
        """按拟人方式推一次杆。"""
        mag = self.magnitude(max_mag)
        hd = self.jitter_heading(heading)
        ms = self.ms(base_ms)
        r = math.radians(hd)
        lx = int(mag * math.cos(r))
        ly = int(-mag * math.sin(r))
        pad.stick(lx, ly, ms)
        self.delay()
        return lx, ly, ms
