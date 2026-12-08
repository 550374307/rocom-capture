"""坐骑能力 —— 按移动状态选键召唤/收起坐骑。

2026-12-08 新增。之前跑图全程步行, 实测数据说明这不可行:

  GAME_MECHANICS.md 实测队伍:
    魔力猫 800cm/s 26/s 续航 38s 跑 308m
    火神   720cm/s 20/s 续航 50s 跑 360m
    步行   ~377cm/s(跑步档), 不耗体力但极慢

  纯靠腿跑图: 4km 路线要 17 分钟; 骑火神约 5.5 分钟(含体力回复)。

## 关键: 骑乘键随移动状态变化(INPUT_SYSTEM.md 实测)

  | 场景 | IMC                        | 键 | Trigger  |
  |------|----------------------------|----|----------|
  | 陆地 | IMC_PlayerAbilityNormal    | R  | Released |
  | 水中 | IMC_PlayerAbilityWater     | E  | Pressed  |
  | 空中 | IMC_PlayerAbilityAir       | E  | Pressed  |
  | 攀爬 | IMC_PlayerAbilityClimb     | E  | Pressed  |

三条推论(踩过的坑):
  1. 水里按 R 无效, 必须按 E
  2. 陆地是 **Released** 触发 —— 短按可能因按住时间不足失效
  3. 骑乘中再按 R 是**收起**(IMC_PlayerAbilityOnPet)

WeGame 映射: R -> North(长按 X), E -> DPadRight
"""

import time

# ── 移动模式(SceneMoveType, 见 docs/protocol.md) ──────────
MODE_STATIC = 1
MODE_GROUND = 2
MODE_SPURT = 3
MODE_SWIM = 4
MODE_FLY_UP = 5
MODE_FLY_DOWN = 6
MODE_FLY_GLIDING = 7
MODE_FLY_STATIC = 8

# 游戏内按键(不是 WeGame 手柄键)
KEY_RIDE_LAND = "r"      # 陆地: 召唤/收起, Released 触发
KEY_RIDE_OTHER = "e"     # 水/空/攀爬: 召唤

# 陆地骑乘是 Released 触发, 按下要保持足够久才生效。
# 实测: 短于 80ms 的点击客户端可能识别不到。
RIDE_HOLD_MS = 120


def is_ground_mode(m):
    """是否在地面(可召唤陆地坐骑)。"""
    return m in (MODE_STATIC, MODE_GROUND, MODE_SPURT)


def is_water_mode(m):
    return m == MODE_SWIM


def is_air_mode(m):
    return m in (MODE_FLY_UP, MODE_FLY_DOWN, MODE_FLY_GLIDING, MODE_FLY_STATIC)


def ride_key_for(move_mode):
    """按移动状态选骑乘键。

    这是本模块存在的核心理由 —— 写死一个键必然有一半场景失效。
    返回 (key, hold_ms, reason)。
    """
    if is_ground_mode(move_mode):
        return KEY_RIDE_LAND, RIDE_HOLD_MS, "陆地: R(Released 触发, 需按住 %dms)" % RIDE_HOLD_MS
    if is_water_mode(move_mode):
        return KEY_RIDE_OTHER, 0, "水中: E(陆地按 R 无效)"
    if is_air_mode(move_mode):
        return KEY_RIDE_OTHER, 0, "空中: E(但空中无法召唤, 见 PREVENT_FALL)"
    # 攀爬 11-14
    if 11 <= move_mode <= 14:
        return KEY_RIDE_OTHER, 0, "攀爬: E"
    return KEY_RIDE_LAND, RIDE_HOLD_MS, "未知模式 %d, 按陆地处理" % move_mode


class RideState:
    """跟踪坐骑状态, 避免重复召唤。"""

    def __init__(self):
        self.riding = False
        # -1e9 而不是 0: 初始状态必须允许立即切换。
        # 用 0 的话, 传入的 now_ms 若小于 SETTLE_MS(如测试里的 1000),
        # 会被误判为「刚切换过」。
        self.last_toggle_ms = -1_000_000_000
        # 刚切换后的静默期: 协议是事件驱动的, 状态变化要等下一个移动包才上报,
        # 这期间重复按键会「召唤了又收起」。
        self.SETTLE_MS = 1200

    def observe(self, ride_move, now_ms=None):
        """吃一个移动包的 ride_move 字段(1=乘骑), 更新内部状态。"""
        self.riding = (ride_move == 1)
        return self.riding

    def can_toggle(self, now_ms=None):
        """现在能不能再按骑乘键(避开切换后的静默期)。"""
        now = now_ms if now_ms is not None else int(time.time() * 1000)
        return (now - self.last_toggle_ms) >= self.SETTLE_MS

    def mark_toggled(self, now_ms=None):
        self.last_toggle_ms = now_ms if now_ms is not None else int(time.time() * 1000)


def plan_ride(move_mode, riding, stamina_ratio, stamina_ok=True):
    """决定这一轮要不要动坐骑。

    返回 dict: {action, key, holdMs, reason}
      action: "ride" | "unride" | "none"

    判据:
      - 已在骑乘 -> 不动(除非体力见底要下马回复)
      - 未骑乘 + 在地面 + 体力够 -> 召唤
      - 未骑乘 + 在水中 -> 召唤水系(若队伍有)
      - 体力 < 25% -> 下马回复(骑乘也耗体力, 不如站地面)
    """
    key, hold, why = ride_key_for(move_mode)

    if riding:
        # 骑乘中体力见底: 下马站着回(回复 20/次, 延迟 150s, 比骑着耗光强)
        if stamina_ok and stamina_ratio < 0.25:
            return {"action": "unride", "key": KEY_RIDE_LAND, "holdMs": RIDE_HOLD_MS,
                    "reason": "体力 %.0f%% < 25%%, 下马回复" % (stamina_ratio * 100)}
        return {"action": "none", "key": None, "holdMs": 0, "reason": "已在骑乘"}

    # 未骑乘
    if not is_ground_mode(move_mode) and not is_water_mode(move_mode):
        return {"action": "none", "key": None, "holdMs": 0,
                "reason": "当前模式 %d 不能召唤(空中/攀爬)" % move_mode}

    if stamina_ok and stamina_ratio < 0.25:
        return {"action": "none", "key": None, "holdMs": 0,
                "reason": "体力 %.0f%% 不足, 先站着回复" % (stamina_ratio * 100)}

    return {"action": "ride", "key": key, "holdMs": hold, "reason": why}