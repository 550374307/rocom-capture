"""七项安全检查：把抓包状态翻译成「能不能走、要不要逃」。

设计原则：
  1. 只读状态、不做动作 —— 检查与执行分离，便于单测和复用
  2. 返回结构化 Risk 列表，按严重度排序
  3. 未知数据不伪造判断（地形没走过就说"未知"，不说"安全"）

风险等级：
  CRITICAL  立刻中断当前动作（体力危急 / 下落中 / 已在水里）
  HIGH      必须改变路线（前方悬崖 / 前方水 / 战斗中）
  MEDIUM    需要避让（野怪 / NPC / 卡死格）
  LOW       提示（偏离路线）
"""

import math

from . import geo

# 风险等级
CRITICAL, HIGH, MEDIUM, LOW = 3, 2, 1, 0

LEVEL_CN = {3: "危急", 2: "高", 1: "中", 0: "低"}


class Risk:
    __slots__ = ("level", "kind", "msg", "data")

    def __init__(self, level, kind, msg, data=None):
        self.level = level
        self.kind = kind
        self.msg = msg
        self.data = data or {}

    def __repr__(self):
        return "<%s %s: %s>" % (LEVEL_CN.get(self.level, "?"), self.kind, self.msg)


# ---- 单项检查 ----

def check_stamina(st, low=0.25, critical=0.10):
    """检查体力。飞行依赖体力，耗尽会摔死且无法免伤。"""
    if not st or not st.get("ok"):
        return []          # 没数据不判断
    r = st.get("ratio", 1.0)
    if r < critical:
        return [Risk(CRITICAL, "stamina_critical",
                     "体力危急 %.0f%%，必须立刻落地" % (r * 100), {"ratio": r})]
    if r < low:
        return [Risk(HIGH, "stamina_low",
                     "体力偏低 %.0f%%，应找落点" % (r * 100), {"ratio": r})]
    return []


# ---- 体力消耗速率（rocokingdomtools 资料站，官方手册转录） ----
# 关键：体力是**攀爬/飞行/游泳/骑乘共用的同一个池**，不是分开的。
STAMINA_RATE = {
    "fly": 24.0,      # 飞行 23~42/秒，多数 24
    "swim": 17.0,     # 游泳 17~28/秒，多数 17
    "climb": 20.0,    # 攀爬（估）
    "ride": 0.0,      # 地面骑乘不耗（推断）
    "run": 0.0,       # 奔跑不耗（官方清单未列，推断）
}


def flight_seconds_left(st):
    """按当前体力估算还能飞多少秒。"""
    if not st or not st.get("ok"):
        return None, "无体力数据"
    cur = st.get("cur") or 0
    rate = STAMINA_RATE["fly"]
    if rate <= 0:
        return None, "速率未配置"
    return cur / rate, "剩余 %d 点 / %.0f 每秒 = %.0f 秒" % (cur, rate, cur / rate)


def check_flight_budget(st, need_seconds, safety_factor=1.5):
    """检查体力是否够飞 need_seconds。

    体力耗尽**不是滑翔下降，而是直接坠落并受伤**（官方手册原话：
    「可能会因体力耗尽而从高处坠落受伤」）。所以必须留足降落余量。
    """
    sec, why = flight_seconds_left(st)
    if sec is None:
        return []
    need = need_seconds * safety_factor
    if sec < need:
        return [Risk(HIGH, "flight_budget",
                     "体力仅够飞 %.0f 秒，需要 %.0f 秒（%.1f 倍余量）" % (sec, need, safety_factor),
                     {"seconds": sec, "need": need})]
    return []


def check_water_here(pos, terrain):
    """检查是否已经在水里（moveMode 11/12/13 = 游泳）。"""
    if not pos:
        return []
    mm = pos.get("moveMode")
    # 实测（2026-12-04）：moveMode=4 才是游泳（ProtoEnum.SceneRideAllType.SRAT_SWIM=4）；
    # 11/12/13 是另一套枚举（SceneMoveType 的 SWIM），两套都要认。
    if mm in (4, 11, 12, 13):
        return [Risk(CRITICAL, "in_water",
                     "已进入水中（moveMode=%d），需召唤水系坐骑或上岸" % mm,
                     {"moveMode": mm})]
    return []


def check_falling(pos, prev_pos, terrain=None):
    """检查是否在下落。moveMode 6/7/8 = 飞行/下落，配合 dz 判断。"""
    if not pos:
        return []
    mm = pos.get("moveMode")
    if mm not in (6, 7, 8):
        return []
    if not prev_pos:
        return [Risk(MEDIUM, "airborne", "在空中（moveMode=%d）" % mm, {"moveMode": mm})]
    dz = pos.get("z", 0) - prev_pos.get("z", 0)
    dxy = math.hypot(pos.get("x", 0) - prev_pos.get("x", 0),
                     pos.get("y", 0) - prev_pos.get("y", 0))
    if dz < -200 and dxy < 100:
        # 几乎垂直下坠
        return [Risk(CRITICAL, "falling",
                     "快速下坠 dz=%.0fcm dxy=%.0fcm" % (dz, dxy),
                     {"dz": dz, "dxy": dxy})]
    return [Risk(MEDIUM, "airborne", "在空中（moveMode=%d）" % mm, {"moveMode": mm})]


def check_cliff_ahead(pos, target, terrain, lookahead_m=5.0, drop_threshold_m=5.0):
    """检查前方是否有悬崖。

    lookahead_m       : 向前探测多少米（按用户要求用米）
    drop_threshold_m  : 落差超过多少米算悬崖
    """
    if not pos or not target:
        return []
    scene = pos.get("sceneResId")
    if not scene:
        return []
    x, y, z = pos.get("x", 0), pos.get("y", 0), pos.get("z", 0)
    brg = geo.bearing((x, y), target)
    rad = math.radians(brg)
    h0 = terrain.height_at(scene, x, y)
    if h0 is None:
        h0 = z
    risks = []
    lookahead = int(lookahead_m * 100)
    drop_threshold = int(drop_threshold_m * 100)
    for dist in (lookahead // 2, lookahead):
        px = x + dist * math.cos(rad)
        py = y - dist * math.sin(rad)
        if not terrain.known(scene, px, py):
            continue
        hp = terrain.height_at(scene, px, py)
        if hp is None:
            continue
        drop = h0 - hp
        if drop > drop_threshold:
            risks.append(Risk(HIGH, "cliff_ahead",
                              "前方 %.1fm 处落差 %.1fm，需召唤飞行坐骑" % (dist / 100.0, drop / 100.0),
                              {"drop": drop, "dist": dist}))
            break
    return risks


def check_water_ahead(pos, target, terrain, lookahead_m=5.0):
    """检查前方是否有水（lookahead_m 单位：米）。"""
    if not pos or not target:
        return []
    scene = pos.get("sceneResId")
    if not scene:
        return []
    x, y = pos.get("x", 0), pos.get("y", 0)
    brg = geo.bearing((x, y), target)
    rad = math.radians(brg)
    lookahead = int(lookahead_m * 100)
    for dist in (lookahead // 2, lookahead):
        px = x + dist * math.cos(rad)
        py = y - dist * math.sin(rad)
        if terrain.is_likely_water(scene, px, py):
            return [Risk(HIGH, "water_ahead",
                         "前方 %.1fm 处疑似水域，需召唤水系坐骑" % (dist / 100.0),
                         {"dist": dist})]
    return []


def check_battle(battle):
    """检查战斗状态。"""
    if not battle or not battle.get("inBattle"):
        return []
    if battle.get("canFlee"):
        return [Risk(HIGH, "in_battle",
                     "进入战斗（第 %s 回合），可逃跑" % battle.get("round", "?"),
                     {"canFlee": True, "round": battle.get("round")})]
    return [Risk(CRITICAL, "in_battle_no_flee",
                 "进入不可逃战斗（mode=%s），需等待结束" % battle.get("battleMode"),
                 {"canFlee": False, "mode": battle.get("battleMode")})]


def check_wild_pets(pos, wilds, radius=800):
    """检查附近野生宠物（会被碰瓷进战斗）。"""
    if not pos or not wilds:
        return []
    x, y = pos.get("x", 0), pos.get("y", 0)
    near = []
    for w in wilds:
        d = math.hypot(w.get("x", 0) - x, w.get("y", 0) - y)
        if d < radius:
            near.append({"name": w.get("name"), "dist": d, "x": w.get("x"), "y": w.get("y")})
    if not near:
        return []
    near.sort(key=lambda v: v["dist"])
    n = near[0]
    return [Risk(MEDIUM, "wild_pet_near",
                 "附近有野生 %s，距 %.1fm" % (n["name"] or "?", n["dist"] / 100),
                 {"pets": near})]


def check_blocked(pos, terrain, threshold=2):
    """检查当前格是否是已知卡死点。"""
    if not pos:
        return []
    scene = pos.get("sceneResId")
    if not scene:
        return []
    if terrain.is_blocked(scene, pos.get("x", 0), pos.get("y", 0), threshold):
        return [Risk(MEDIUM, "blocked_cell",
                     "当前格曾多次卡死，建议绕行",
                     {"scene": scene})]
    return []


def check_route_deviation(pos, target, max_dev=3000):
    """检查是否严重偏离路线（用于长距离跑图）。"""
    if not pos or not target:
        return []
    d = geo.dist((pos.get("x", 0), pos.get("y", 0)), target)
    if d > max_dev:
        return [Risk(LOW, "route_far",
                     "距目标 %.0fm（较远）" % (d / 100), {"dist": d})]
    return []


# ---- 汇总 ----

def assess(pos, prev_pos=None, battle=None, stamina=None,
           wilds=None, target=None, terrain=None, in_flight=0):
    """跑全部检查，返回按严重度降序的 Risk 列表。"""
    risks = []
    risks += check_stamina(stamina)
    if in_flight:
        risks += check_flight_budget(stamina, float(in_flight))
    risks += check_water_here(pos, terrain)
    risks += check_falling(pos, prev_pos, terrain)
    risks += check_battle(battle)
    if terrain is not None:
        risks += check_blocked(pos, terrain)
        if target:
            risks += check_cliff_ahead(pos, target, terrain)
            risks += check_water_ahead(pos, target, terrain)
            risks += check_route_deviation(pos, target)
    risks += check_wild_pets(pos, wilds)
    risks.sort(key=lambda r: -r.level)
    return risks


def worst(risks):
    """返回最高等级风险（无风险返回 None）。"""
    return risks[0] if risks else None
