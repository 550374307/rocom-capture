"""安全接入 —— 把服务端的 safety / terrainAhead 变成跑图决策。

2026-12-09 接入。此前 `internal/server/safety.go` 的 SafetyAdviceOf 和
`player_state` 的 terrainAhead 字段都实现了，但**脚本层 0 处引用** ——
等于造了零件没装到车上。

## 数据来源

`GET /api/script/player_state` 现在返回两个新字段（一次调用全拿到，不用额外请求）：

```json
{
  "terrainAhead": {
    "blocked": true, "worstSlopePct": 624.0, "maxDrop": 3027.0,
    "waterRatio": 0.8, "reason": ["cliff", "water"], "lookM": 30
  },
  "safety": {
    "actions": [{"kind": "pre_ride_fly", "urgency": "must", "mustOnGround": true, ...}],
    "summary": "..."
  }
}
```

## 与旧逻辑的关系

旧 `MotionGuard` 只看战斗（赋值跳变）。现在多一层地形预判：

```
MotionGuard.poll()     战斗/中断检测（原有）
SafetyGuard.poll()     地形/体力/安全动作（新增）
```

两个都要看 —— 战斗要停，悬崖要绕。
"""

from .. import common

# 紧急度排序（数值越大越急）
URGENCY_RANK = {
    "none": 0,
    "info": 1,
    "should": 2,
    "must": 3,
    "critical": 4,
}

# 这些动作**必须在地面**才能执行（空中无法召唤/起飞）
# 来源：docs/PREVENT_FALL.md + safety.go 的 MustOnGround
GROUND_ONLY = {"pre_ride_fly", "pre_ride_swim", "ground_rest"}


def state():
    """取一次 player_state（含 terrainAhead / safety）。"""
    return common.player_state() or {}


def terrain_ahead(st=None):
    """取前方地形风险。无数据返回 None。"""
    s = st if st is not None else state()
    return s.get("terrainAhead") or None


def safety(st=None):
    """取安全动作建议。无数据返回 None。"""
    s = st if st is not None else state()
    return s.get("safety") or None


def top_action(st=None):
    """取最紧急的一个动作。无动作返回 None。"""
    sf = safety(st)
    if not sf:
        return None
    acts = sf.get("actions") or []
    if not acts:
        return None
    return max(acts, key=lambda a: URGENCY_RANK.get(a.get("urgency"), 0))


def should_stop(st=None):
    """是否应该立即停下（前方过不去）。

    返回 (stop, reason)。

    判据：terrainAhead.blocked 为真 —— 即前方 30m 内有悬崖/水/屏障
    导致这条路走不通。这时继续推摇杆只会撞墙或掉下去。
    """
    ta = terrain_ahead(st)
    if not ta:
        return False, ""
    if ta.get("blocked"):
        rs = ta.get("reasons") or ta.get("reason") or []
        why = ",".join(rs) if isinstance(rs, list) else str(rs)
        return True, "前方不通(%s) 最陡%.0f%% 落差%.0fcm" % (
            why or "?",
            ta.get("worstSlopePct") or 0,
            ta.get("maxDrop") or 0)
    return False, ""


def danger_level(st=None):
    """把地形风险折算成 0~3 的等级，供日志/降速用。

    0 安全 / 1 注意 / 2 危险 / 3 极危
    """
    ta = terrain_ahead(st)
    if not ta:
        return 0, "无数据"
    if ta.get("blocked"):
        return 3, "不通"
    drop = ta.get("maxDrop") or 0
    slope = ta.get("worstSlopePct") or 0
    water = ta.get("waterRatio") or 0
    # 落差 > 1500cm（15m）开始扣血，见 gamedata/falldamage.go
    if drop > 1500 or slope > 120:
        return 2, "落差%.0fcm 坡%.0f%%" % (drop, slope)
    if drop > 800 or slope > 80 or water > 0.5:
        return 1, "落差%.0fcm 水%.0f%%" % (drop, water * 100)
    return 0, "OK"


def stamina_ok(st=None, need_ratio=0.25):
    """体力是否够（低于阈值要停下回复）。"""
    s = st if st is not None else state()
    r = s.get("staminaRatio")
    if r is None:
        return True, "无体力数据"
    if r < need_ratio:
        return False, "体力 %.0f%% < %.0f%%" % (r * 100, need_ratio * 100)
    return True, "体力 %.0f%%" % (r * 100)


def ride_advice(st=None):
    """是否该上坐骑。返回 (should_ride, reason)。

    纯腿跑图满体力只跑 360m（见 GAME_MECHANICS.md），必须坐骑。
    """
    s = st if st is not None else state()
    if s.get("riding"):
        return False, "已在骑乘"
    mode = s.get("moveMode") or 0
    # 地面模式才能召唤（1 静止 / 2 移动 / 3 冲刺）
    if mode not in (1, 2, 3):
        return False, "当前模式 %d 不能召唤" % mode
    if s.get("inBattle"):
        return False, "战斗中"
    ok, why = stamina_ok(s, 0.25)
    if not ok:
        return False, why
    return True, "地面且体力充足，可召唤坐骑"


class SafetyGuard:
    """跑图循环里逐帧检查地形/体力。与 MotionGuard 互补。

    用法:
        g = SafetyGuard()
        while moving:
            if g.poll():
                log(g.reason)
                break
    """

    # 前方不通时连续命中多少次才真停（避免偶发抖动）
    CONFIRM = 2

    def __init__(self):
        self.reason = ""
        self.level = 0
        self._hits = 0

    def poll(self):
        """返回 True 表示该停下。"""
        st = state()
        stop, why = should_stop(st)
        if stop:
            self._hits += 1
            if self._hits >= self.CONFIRM:
                self.reason = why
                self.level = 3
                return True
        else:
            self._hits = 0

        # 体力见底也要停
        ok, sway = stamina_ok(st, 0.15)
        if not ok:
            self.reason = sway
            self.level = 2
            return True

        self.level, _ = danger_level(st)
        return False

    def reset(self):
        self.reason = ""
        self.level = 0
        self._hits = 0

# ══ 细粒度检查委托（2026-12-09 由 rkcctl/safety.py 并入）══════════
#
# 分工:
#   safety_checks  单项检查（10 个 check_*），返回 Risk 列表，可单测
#   safety_client  聚合决策（SafetyGuard），跑图循环里直接用
#
# 本文件的 SafetyGuard 走「快速路径」——只查最关键的两项（前方阻断+体力）。
# 需要完整评估时调 detailed()。

def detailed(st=None, pos=None, target=None, battle=None, wilds=None,
             terrain=None):
    """完整七项检查。委托给 safety_checks.assess。

    与 SafetyGuard 的区别:
      SafetyGuard  跑图循环里每帧用的轻量版（只查 2 项，带去抖）
      detailed     需要完整诊断时用（10 项检查，返回 Risk 列表）

    参数全部可选 —— 传 None 的项会自动跳过或用 state() 补齐。
    """
    from . import safety_checks as SC
    s = st if st is not None else state()
    if pos is None:
        pos = s if s.get("hasPosition") else None
    if battle is None:
        battle = {"inBattle": s.get("inBattle")}
    risks = SC.assess(pos=pos, target=target, battle=battle,
                      wilds=wilds, terrain=terrain)
    return risks


def worst_risk(st=None):
    """返回最严重的一项 Risk（无风险返回 None）。"""
    risks = detailed(st)
    if not risks:
        return None
    return max(risks, key=lambda r: getattr(r, "level", 0))
