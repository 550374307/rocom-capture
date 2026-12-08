"""坐骑跳跃能力：二连跳、体力消耗、方向控制。

数据来源（解包 + 反编译，全部实测）：
  ALL_RIDE_PET.basic_movement_list  -> 该坐骑支持的移动方式
  RIDE_BASIC_MOVEMENT.vitality_cost -> 体力消耗
    min_start            起跳消耗
    cost_per_seconds     持续消耗/秒
    decay_threshold_percent  体力低于此百分比时减速
    decay_percent        减速幅度
  VITALITY_CONF[1]     体力池
    max_vitality         1000
    vitality_recover     20（每次回复量）
    vitality_recover_delay  150（脱战后多久开始回复，单位 tick/秒）

反编译 RideAllJumpAbility 得到的关键机制：
  - 普通跳跃走 DoJump() 分支，**不扣 start_cost**（只有 SRAA_FLYUP 才扣）
  - 跳跃方向 = 准星方向（CharacterMovement:Jump 用当前 Rotation）
  - 二连跳由坐骑的 DoubleJumpCD + MaxChargedPoint 控制
  - 体力耗尽后进入衰减（decay_percent=50% 减速），不是直接坠落

所以「跳跃消耗体力」的真实含义是：
  **骑乘状态下持续消耗**（走路就扣 20/秒），跳跃本身只是位移手段，
  真正要盯的是「剩余体力 ÷ 每秒消耗 = 还能跑多久」。
"""

import json
import math
import os


class RideProfile:
    """一只坐骑的移动能力。"""

    def __init__(self, pid, data):
        self.pid = str(pid)
        self.name = data.get("n", "")
        self.moves = {}
        for m in data.get("moves") or []:
            k = m.get("kind", "other")
            # 同类型取速度更快的那个
            cur = self.moves.get(k)
            if cur is None or (m.get("speed") or 0) > (cur.get("speed") or 0):
                self.moves[k] = m

    def speed(self, kind="ground"):
        m = self.moves.get(kind)
        return (m or {}).get("speed") or 0

    def cost_per_sec(self, kind="ground"):
        m = self.moves.get(kind)
        return (m or {}).get("costPerSec") or 0

    def cost_start(self, kind="ground"):
        m = self.moves.get(kind)
        return (m or {}).get("costStart") or 0

    def can(self, kind):
        return kind in self.moves

    def seconds_left(self, cur_vitality, kind="ground"):
        """按当前体力还能跑多少秒（不含回复）。"""
        c = self.cost_per_sec(kind)
        if c <= 0:
            return 1e9
        return cur_vitality / c

    def distance_left(self, cur_vitality, kind="ground"):
        """按当前体力还能跑多远（米）。"""
        s = self.speed(kind)
        return self.seconds_left(cur_vitality, kind) * s / 100.0

    def __repr__(self):
        return "<RideProfile %s %s ground=%.0f/s cost=%.0f/s>" % (
            self.pid, self.name, self.speed(), self.cost_per_sec())


class RideLibrary:
    """全部坐骑的移动能力库。"""

    def __init__(self, path=None):
        self.vitality = {"max_vitality": 1000, "vitality_recover": 20,
                         "vitality_recover_delay": 150}
        self.pets = {}
        if path and os.path.exists(path):
            with open(path, encoding="utf-8") as f:
                d = json.load(f)
            self.vitality.update(d.get("vitality") or {})
            for pid, v in (d.get("pets") or {}).items():
                self.pets[pid] = RideProfile(pid, v)

    def get(self, pid):
        return self.pets.get(str(pid))

    def best(self, kind="ground", min_speed=0):
        """挑最省体力的（同等速度下续航优先）。"""
        cands = [p for p in self.pets.values() if p.can(kind) and p.speed(kind) >= min_speed]
        if not cands:
            return None
        cands.sort(key=lambda p: (p.cost_per_sec(kind), -p.speed(kind)))
        return cands[0]

    def fastest(self, kind="ground"):
        cands = [p for p in self.pets.values() if p.can(kind)]
        if not cands:
            return None
        cands.sort(key=lambda p: -p.speed(kind))
        return cands[0]

    # ---- 体力调度 ----

    @property
    def max_vitality(self):
        return self.vitality.get("max_vitality", 1000)

    @property
    def recover_per_tick(self):
        return self.vitality.get("vitality_recover", 20)

    def recover_seconds(self, need):
        """回复 need 点体力需要多少秒（每 tick 回 20）。"""
        r = self.recover_per_tick
        if r <= 0:
            return 0
        return need / float(r)

    def plan_legs(self, dist_m, prof, cur_vitality, margin=0.35):
        """把一段距离拆成若干「跑 + 休息」的段。

        返回 [(run_seconds, rest_seconds), ...]
        margin: 体力降到 max*margin 就休息（默认 35%，比衰减阈值 25% 更早）

        为什么要留余量：RIDE_BASIC_MOVEMENT.decay_threshold_percent = 25，
        体力低于 25% 会 decay_percent=50% 减速；低于 0 会强制下坐骑。
        """
        if prof is None:
            return []
        speed = prof.speed() / 100.0  # m/s
        cost = prof.cost_per_sec()
        if speed <= 0 or cost <= 0:
            return []
        floor_v = self.max_vitality * margin
        usable = max(0.0, cur_vitality - floor_v)
        legs = []
        left = dist_m
        while left > 0.5:
            run_s = usable / cost
            run_m = run_s * speed
            if run_m >= left:
                legs.append((left / speed, 0.0))
                break
            legs.append((run_s, 0.0))
            left -= run_m
            # 休息回满
            rest_s = self.recover_seconds(self.max_vitality - floor_v)
            legs.append((0.0, rest_s))
            usable = self.max_vitality - floor_v
        return legs


# ---- 跳跃 ----

JUMP_COOLDOWN = 0.5      # SCENE_ABILITY_CONF 1300069 玩家跳跃 cd=0.5
DOUBLE_JUMP_CD = 1.0     # BP_NewRide_HuoYu.DoubleJumpCD（估，需实测确认）


def jump_sequence(count=1, gap=JUMP_COOLDOWN * 1000):
    """生成跳跃动作序列。

    count: 跳跃次数（火神等支持 2 连跳）
    gap:   两次跳跃间隔（毫秒）

    返回 [(按space, 时长ms), ...]
    注意：游戏内跳跃方向 = 准星方向，所以跳之前要先转准星（摇杆 push）。
    """
    return [("space", int(gap))] * max(1, count)


def aim_then_jump(pad, heading_deg, magnitude=32000):
    """先朝目标方向推杆（让准星转过去），再跳。

    这是「跳跃方向=准星」的实现：跳跃本身不带方向，
    必须先让角色朝向目标。
    """
    import math
    r = math.radians(heading_deg)
    pad.stick(int(magnitude * math.cos(r)), int(-magnitude * math.sin(r)), 120)
    return jump_sequence(1)
