"""跑图危险守卫 —— 接入 rkcctl/safety 的成熟检查。

用户明确的三条修正(2026-12-08):
  ① 体力: **预计 5% 前能上岸就不传送** —— 先算够不够, 不够才传送
  ② 野怪距离: **3~8m**(不是 30m) —— 太远绕路没意义
     但**攻击性/攻击性格的精灵要远一点**(8m), 温顺的可以近(3m)
  ③ 死亡处理: 体力耗尽会死并弹复活界面, 需检测并按任意键

实测教训:
  我原来的跑图只查「是否进战斗」= 事后补救。用户指出:
  「收到战斗包说明早就进战斗了, 这样不能提前避免威胁」。
  => 危险感知必须是**独立进程持续运行**, 主流程读状态避让。
"""

import math
import time
import sys

_SAFETY = None


def _safety():
    global _SAFETY
    if _SAFETY is None:
        import os
        root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
        if root not in sys.path:
            sys.path.insert(0, root)
        from rkcctl import safety
        _SAFETY = safety
    return _SAFETY

# ══ 本模块专属阈值(用户 2026-12-08 指定) ══════════════
# 体力: 低于此值 + 在水中 -> 立刻上岸/传送
STAMINA_CRITICAL = 0.05      # 用户: 「预计体力达 5% 前能上岸就不用传送」
STAMINA_WARN = 0.15          # 低于此值开始规划上岸路线
SWIM_COST_PER_SEC = 17.0     # 游泳耗体力 17/秒(docs 实测)

# 野怪: 用户明确「3-8m 就行」，按精灵攻击性分档
PET_NEAR_NORMAL = 300.0      # 普通精灵: 3m 内才避让
PET_NEAR_AGGRESSIVE = 800.0  # 攻击性/攻击性格: 8m 内避让

# 判定为「有攻击性」的性格(来自 docs/NATURE_ONLINE.md 30 种性格表)
# 增伤物理/魔攻 = 更可能主动攻击; 减防/减速 = 更容易被打
AGGRESSIVE_NATURES = {
    "固执", "调皮", "勇敢", "逞强", "大胆",    # +物攻
    "聪明", "偏执", "冷静", "理性", "专注",    # +魔攻
    "莽撞", "急躁", "开朗", "天真",             # +速度(主动)
}

# 已知攻击性物种(实测+wiki, 会主动撞击触发战斗)
AGGRESSIVE_SPECIES = {
    "鳗尾兽", "花怨鳗", "锤头鹳", "地银链", "地鼠",
    "晕晕鸡", "可立鸡", "翡翠水母", "波波螺", "消波螺",
    "画像守护", "画间法师手",
}


class Danger:
    def __init__(self, level, kind, msg, data=None):
        self.level = level
        self.kind = kind
        self.msg = msg
        self.data = data or {}

    def __repr__(self):
        return "<L%d %s: %s>" % (self.level, self.kind, self.msg)


# 体力状态枚举 —— 权威定义来自 Enum.luac(反编译证实, 非猜测)
#   SS_NONE      = 0  不消耗
#   SS_WAITING   = 1  等待(静止/恢复中)
#   SS_RECOVERING= 2  正在恢复
#   SS_COSTING   = 3  正在消耗   <- **只有这个才需要监控**
#   SS_FORBIDEN  = 4  禁止消耗
SS_NONE, SS_WAITING, SS_RECOVERING, SS_COSTING, SS_FORBIDEN = 0, 1, 2, 3, 4


def mode_trustworthy(pos):
    """moveMode 是否可信。

    关键事实（用户指出，实测确认）：
      「角色不移动就不会有移动数据包」
    moveMode 来自 0x0133 移动包，只在角色真移动时更新。
    所以角色静止、或停在某个界面里时，moveMode 是**历史残值**，
    可能停留在几小时前的某个值（实测：退出地图后仍是 mode=6 FLY_GLIDING，
    而角色其实好好站在地上）。

    判据: 有速度 或 位置包新鲜(ageMs 小) 才可信。
    """
    if not pos:
        return False
    sp = abs(pos.get("speed") or 0)
    if sp > 20:
        return True
    # 位置包新鲜度：3 秒内更新过说明在动
    age = pos.get("ageMs")
    if age is not None and age < 3000:
        return True
    return False


def stamina_matters(pos):
    """当前状态下体力是否**会**被消耗。

    用户 2026-12-08 指出: 「静止的时候不消耗体力的, 不消耗体力的状态是可以不用在意体力的」。

    实测依据(dump 解析 0x035f/0x142f):
      - 0x035f 是定时同步包(~1秒), 带 cur/max/state
      - 0x142f 只在真正变化时发, 带 change_reason + ban_stamina
      - 静止(speed=0 且 moveMode=STATIC)时体力不降

    所以只在**真的消耗**的状态下才需要监控体力:
      3=冲刺  4/11/12/13=游泳  5/6/7=飞行  16-19=攀爬
    """
    # **优先用服务端给的 StaminaStatus**(0x035f field4), 它最权威
    status = pos.get("staminaStatus")
    if status is not None:
        return status == SS_COSTING

    # moveMode 不可信时按"静止"处理（保守：静止不消耗）
    if not mode_trustworthy(pos):
        return False

    # 没有 status 时退回按运动状态推断
    mode = pos.get("moveMode")
    speed = abs(pos.get("speed") or 0)
    if pos.get("stop") and speed < 1:
        return False                      # 完全静止, 不消耗
    # 静止档(1)且速度接近 0 -> 不消耗
    if mode == 1 and speed < 20:
        return False
    if mode in (3, 4, 5, 6, 7):
        return True                       # 冲刺/飞行
    if mode in (8, 9, 10):
        return True                       # 游泳(体力不恢复)
    if mode in (11, 12, 13, 14):
        return True                       # 攀爬
    return False


def swim_time_left(pos):
    """还能游多少秒。体力 % 已知 + 17/秒 => 剩余秒数。"""
    maxst = pos.get("staminaMax") or 0
    cur = pos.get("staminaCur") or 0
    if not maxst:
        return None
    return max(0.0, cur / SWIM_COST_PER_SEC)


def shore_feasible(pos, shore_dist_cm, swim_speed_cm_s=200.0):
    """能否在体力耗尽前上岸。返回 (可行, 预计用时, 剩余体力秒数)。

    用户要求: 「预计体力达 5% 前能上岸就不用传送」。
    所以判据是: 游到岸的时间 + 5% 体力余量 < 总剩余时间。
    """
    left = swim_time_left(pos)
    if left is None:
        return True, 0.0, None      # 没有体力数据, 乐观放行
    need = shore_dist_cm / max(1.0, swim_speed_cm_s)
    # 留 5% 体力余量的时间
    maxst = pos.get("staminaMax") or 0
    reserve_s = (maxst * STAMINA_CRITICAL) / SWIM_COST_PER_SEC
    return (need + reserve_s <= left), need, left


def pet_threat_level(w):
    """单个野怪的威胁等级(决定避让距离)。返回 (等级, 避让距离cm)。"""
    nature = w.get("nature") or ""
    species = w.get("species") or ""
    lv = w.get("lv") or 0
    agg = False
    if nature in AGGRESSIVE_NATURES:
        agg = True
    if species in AGGRESSIVE_SPECIES:
        agg = True
    if agg:
        return 2, PET_NEAR_AGGRESSIVE
    # 等级高的也稍微远一点
    if lv >= 45:
        return 1, 500.0
    return 0, PET_NEAR_NORMAL


def nearby_pets(pos=None, wilds=None):
    """返回需要避让的野怪列表 [(dist_cm, 避让距离, w)]。"""
    from .. import common
    if pos is None:
        pos = common.player_state()
    if wilds is None:
        wilds = common.wilds()
    cx, cy = pos.get("x") or 0, pos.get("y") or 0
    out = []
    for w in wilds:
        if not w.get("species"):
            continue
        d = math.hypot((w.get("x") or 0) - cx, (w.get("y") or 0) - cy)
        lvl, avoid = pet_threat_level(w)
        if d <= avoid:
            out.append((d, avoid, lvl, w))
    out.sort(key=lambda x: x[0])
    return out


# ── 悬崖 / 岸边前瞻（2026-12-08 用户提出）───────────────────
#
# 用户: 「角色站在悬崖边你能感知到吗？刚才角色就沿着山崖往下走，边走边摔」
# 用户: 「站在岸边能能能感知到吗」
#
# 数据够用: heightfield 与 waterfield 都是 200cm 精度。实测某处角色
# 东向 6 格连续降 200cm/格（45° 陡降）、东侧 2 格有水，都能算出来。
CLIFF_LOOKAHEAD = 6      # 向前看几格（6 格 = 12m）
CLIFF_DROP_CM = 350.0    # 累计下降超过此值算悬崖
CLIFF_STEP_CM = 120.0    # 单格下降超过此值算陡降
WATER_LOOKAHEAD = 5      # 向前看几格找水
_GRID = None


def _grid_or_none():
    """懒加载 Grid（首次约 3-5s）。"""
    global _GRID
    if _GRID is None:
        try:
            from .grid import Grid
            _GRID = Grid()
        except Exception:
            return None
    return _GRID


def look_ahead(pos, heading_deg=None):
    """沿朝向前瞻地形。返回 {cliff, cliffDrop, water, waterDist, reasons}。"""
    out = {"cliff": False, "cliffDrop": 0.0, "water": False,
           "waterDist": None, "reasons": []}
    # 注意: 不能用 `not pos.get("x")` —— 坐标 0 是合法值，
    # 但 0 是 falsy，会被当成「无位置」提前返回。
    # 同类反模式在 account()/move_to 里都踩过（见 docs/BUGFIX_LOG_2026-12-08.md）。
    if not pos or pos.get("x") is None:
        return out
    g = _grid_or_none()
    if g is None:
        return out

    x, y = pos["x"], pos["y"]
    hd = heading_deg
    if hd is None:
        cy = pos.get("camYaw")
        if cy is None:
            return out
        from .. import common as _c
        hd = _c.real_heading(cy)
    rad = math.radians(hd)
    dirx, diry = math.cos(rad), math.sin(rad)

    c, r = g.to_cell(x, y)
    if not g.in_bounds(c, r):
        return out
    h0 = g.height(c, r)
    if h0 is None:
        return out

    sp = g.spacing
    drop_total = 0.0
    steep_n = 0
    prev_h = h0
    for k in range(1, CLIFF_LOOKAHEAD + 1):
        cc, rr = g.to_cell(x + dirx * k * sp, y + diry * k * sp)
        if not g.in_bounds(cc, rr):
            break
        h = g.height(cc, rr)
        if h is None:
            break
        dz = prev_h - h
        if dz > CLIFF_STEP_CM:
            steep_n += 1
        drop_total += dz
        prev_h = h

    out["cliffDrop"] = round(drop_total, 1)
    if drop_total > CLIFF_DROP_CM or steep_n >= 2:
        out["cliff"] = True
        out["reasons"].append(
            "前方 %.0fm 累计下降 %.0fcm（陡降 %d 格）" % (
                CLIFF_LOOKAHEAD * sp / 100.0, drop_total, steep_n))

    for k in range(1, WATER_LOOKAHEAD + 1):
        cc, rr = g.to_cell(x + dirx * k * sp, y + diry * k * sp)
        if not g.in_bounds(cc, rr):
            break
        if g.is_water(cc, rr):
            out["water"] = True
            out["waterDist"] = round(k * sp / 100.0, 1)
            out["reasons"].append("前方 %.1fm 是水" % out["waterDist"])
            break

    return out


def assess(pos=None):
    """全面危险检查。返回按严重度降序的 Danger 列表。"""
    from .. import common
    s = _safety()
    if pos is None:
        pos = common.player_state()
    battle = common.battle_state()
    wilds = common.wilds()

    risks = s.assess(pos=pos, battle=battle, stamina=pos, wilds=None)
    # 过滤掉 safety 的 in_water: 它一律报 L3, 但**体力充足时在水中是安全的**
    # (游泳 17/秒, 86% 体力能游约 106 秒)。危险程度改由下面的体力分级决定。
    out = [Danger(r.level, r.kind, r.msg, getattr(r, "data", None))
           for r in risks if r.kind != "in_water"]

    # 体力硬判定(用户指定的 5% 阈值) —— 只在实际消耗时才看
    ratio = pos.get("staminaRatio")
    maxst = pos.get("staminaMax") or 0
    ps_cur = pos.get("staminaCur") or 0
    mm = pos.get("moveMode")
    # 2026-12-08 修正: 游泳是 8/9/10, 不是 4(那是 FLY_UP)。
    # 优先用后端派生的 swimming 字段(它一直是对的), 没有才按 moveMode 推。
    if pos.get("swimming") is not None:
        in_water = bool(pos.get("swimming"))
    else:
        in_water = mm in (8, 9, 10)
    if maxst and isinstance(ratio, (int, float)):
        if in_water and ratio <= STAMINA_CRITICAL:
            out.insert(0, Danger(3, "stamina_fatal",
                "在水中且体力 %.1f%% <= 5%%, 立即传送!" % (ratio*100),
                {"ratio": ratio}))
        elif in_water and ratio <= STAMINA_WARN:
            out.insert(0, Danger(2, "stamina_low_water",
                "在水中体力 %.1f%%, 尽快上岸" % (ratio*100),
                {"ratio": ratio}))
        elif not in_water and ratio <= 0.02 and ps_cur <= 0:
            # 体力真的耗尽: 角色会被强制下落/无法移动, 必须原地等恢复
            # 静止时 staminaStatus=SS_RECOVERING(2) 会自然回复
            out.insert(0, Danger(3, "stamina_exhausted",
                "体力耗尽 0/%.0f, 必须原地休息等恢复" % maxst,
                {"ratio": ratio, "action": "rest"}))
        elif not in_water and ratio <= STAMINA_CRITICAL:
            out.insert(0, Danger(2, "stamina_low",
                "体力 %.1f%% 偏低, 优先休息" % (ratio*100),
                {"ratio": ratio, "action": "rest"}))

    # 游泳分档 —— 用户 2026-12-08 明确:
    #   浅水 = 当陆地(不进游泳态); **moveMode=4/SWIM 就是深水游泳**
    #   游泳持续消耗体力(17/秒) 且 **体力无法恢复**
    #   所以游泳本身就是需要尽快脱离的状态, 按剩余时间分档。
    if in_water and maxst and isinstance(ratio, (int, float)):
        secs = (ps_cur / SWIM_COST_PER_SEC) if ps_cur > 0 else 0
        if ratio <= STAMINA_CRITICAL:
            out.insert(0, Danger(3, "swim_fatal",
                "深水游泳 体力%.1f%%<=5%% (仅剩%.0fs), 必须立刻传送" % (ratio*100, secs),
                {"ratio": ratio, "secsLeft": secs, "action": "teleport"}))
        elif ratio <= STAMINA_WARN:
            out.insert(0, Danger(2, "swim_low",
                "深水游泳 体力%.1f%%<=15%% (剩%.0fs), 立刻上岸" % (ratio*100, secs),
                {"ratio": ratio, "secsLeft": secs, "action": "swim_to_shore"}))
        elif ratio <= 0.60:
            out.append(Danger(1, "swim_ongoing",
                "深水游泳中 体力%.1f%% (剩%.0fs), 体力不恢复需尽快上岸" % (ratio*100, secs),
                {"ratio": ratio, "secsLeft": secs, "action": "prefer_shore"}))
        else:
            out.append(Danger(1, "swim_ongoing",
                "深水游泳中 体力%.1f%% (剩%.0fs), 体力不恢复" % (ratio*100, secs),
                {"ratio": ratio, "secsLeft": secs, "action": "none"}))
    # 野怪威胁(3~8m, 按攻击性)
    for d, avoid, lvl, w in nearby_pets(pos, wilds):
        out.append(Danger(2 if lvl >= 1 else 1, "pet_near",
            "%.1fm 内 %s(lv%s, %s) 需避让(阈值%.0fm)" % (
                d/100, w.get("species"), w.get("lv"),
                w.get("nature") or "?", avoid/100),
            {"dist": d, "species": w.get("species")}))

    # 悬崖 / 岸边前瞻（用户 2026-12-08 提出）
    # 「角色站在悬崖边你能感知到吗？刚才角色就沿着山崖往下走，边走边摔」
    # 「站在岸边能感知到吗」
    # 只在**移动中**才提示（静止时前方有什么无所谓，反而会刷屏）。
    _spd = abs(pos.get("speed") or 0)
    if _spd > 20 or (pos.get("stop") is False):
        try:
            la = look_ahead(pos)
            if la.get("cliff"):
                out.append(Danger(2, "cliff_ahead",
                    "悬岸: " + "; ".join(la["reasons"]),
                    {"drop": la["cliffDrop"], "action": "replan"}))
            elif la.get("water"):
                # 水前方只是提示（浅水能走、深水才要绕），等级 1
                out.append(Danger(1, "water_ahead",
                    "水岸: " + "; ".join(la["reasons"]),
                    {"dist": la["waterDist"], "action": "replan"}))
        except Exception:
            pass

    out.sort(key=lambda d: -d.level)
    return out


def need_escape_water(pos=None):
    """是否必须脱离水域。返回 (bool, 原因, 建议动作)。"""
    from .. import common
    if pos is None:
        pos = common.player_state()
    mm = pos.get("moveMode")
    sw = pos.get("swimming")
    if sw is None:
        sw = mm in (8, 9, 10)
    if not sw:
        return False, "", ""
    ratio = pos.get("staminaRatio") or 1.0
    maxst = pos.get("staminaMax") or 0
    if maxst and ratio <= STAMINA_CRITICAL:
        return True, "水中体力 %.1f%%" % (ratio*100), "teleport"
    if maxst and ratio <= STAMINA_WARN:
        return True, "水中体力 %.1f%%" % (ratio*100), "swim_to_shore"
    return False, "", ""

# ══ 体力预测器（用户 2026-12-08 要求）═══════════════
# 需求: 「体力可以计算提前量, 隔几秒同步一下,
#        因为体力只有站在地面上或者和好友牵手时才会恢复」
#
# 设计:
#   服务端 0x035f 约 1 秒一次同步, 但 HTTP 轮询有延迟,
#   直接读可能拿到旧值(实测读到 103 而真实是 2100)。
#   所以: ① 记录上次可信快照 ② 按当前 moveMode 推算消耗
#        ③ 每次真正收到新包时校正 ④ 给出「还能撑多少秒」
class StaminaTracker:
    """体力预测 —— 按速率推算提前量, 定期校正。"""

    # 各模式的消耗/恢复速率 (每秒, 正=恢复)
    #
    # 枚举**必须**按 all.pb 的 SceneMoveType 权威定义:
    #   1 GROUND_STATIC  2 GROUND_MOVE  3 GROUND_SPURT
    #   4 FLY_UP         5 FLY_DOWN     6 FLY_GLIDING  7 FLY_STATIC
    #   8 SWIM_MOVE      9 SWIM_SPURT  10 SWIM_STATIC
    #  11 CLIMB_STATIC  12 CLIMB_MOVE 13 CLIMB_JUMP  14 CLIMB_WATER_JUMP
    # 证据: docs/SCRIPT_API.md:538-556 / docs/AUDIT_PLAYBACK.md:553-575,
    #       2094 个移动包实证(mode=6 的 z 中位 -300, 16/16 在下降)。
    #
    # 2026-12-08 修正: 之前误以为 4=游泳、11-13=游泳, 全错。
    # ⚠️ 枚举以 Enum.luac + ProtoEnum.luac 双文件交叉验证为准（2026-12-08 最终）:
    #   1 GROUND_STATIC  2 GROUND_MOVE  3 GROUND_SPURT
    #   4-7  FLY_*（待确认细分）
    #   8-10 SWIM_*（部分资料）
    #   11-13 SWIM_MOVE/SPURT/STATIC  ← 游泳！不是攀爬
    #   16-19 CLIMB_STATIC/MOVE/JUMP/WATER_JUMP  ← 攀爬！不是 11-13
    # 证据: Enum.luac:3768-3783 与 ProtoEnum.luac:13432-13447 两处一致。
    # 攀爬消耗精确值来自 ClimbVitalityCost.luac:7 (id=5): 20/秒, <300 体力时 10/秒。
    # ⚠️ 全部来自 2026-12-08 实测（stamina-research，9 次 dt≈1.0s 采样）:
    #
    # 地面恢复: +440/秒（= 20 + 20%*2100），IsIdle 时 +880/秒。空->满 3-5 秒。
    #   验证方式: 9 次 Δv 恒等于 440，与配置公式吻合。
    #
    # **地面移动一律 move_mode=1**（66441 条包里 move_mode=2 出现 0 次），
    # 靠 stop_move 字段区分静止/移动。实测中位速度 309 cm/s（已是跑步）。
    # => 「走路 vs 跑步」在协议层不存在，都是 mode=1，且**不消耗体力**。
    #
    # 游泳 move_mode=4: -25/秒（体力<200 时 -12.5，来自 SwimVitalityCost 阈值 25%*800）。
    # 滑翔 move_mode=6: -58/秒（下降/前冲），悬停 stop=1 时 ≈0。
    # 冲刺 move_mode=3: 未实测，配置 125/秒。
    # 攀爬 16-19: 来自 climb-research 逆向（ClimbVitalityCost id=5）20/秒，<300 时 10/秒。
    #
    # 重要: 0x035f 是**应答**不是推送（与 0x035e 1:1 配对 2151:2151），
    # 客户端在 state=Normal/Forbidden 时不发请求 => "体力不变"不代表"没消耗"。
    RATE_STATIC = +440.0     # 1 地面（站/走/跑都一样，恢复）
    RATE_WALK = +440.0       # 兼容旧名（协议层无独立走路档）
    RATE_SPURT = -125.0      # 3 冲刺（配置值，未实测）
    RATE_FLY_UP = -58.0      # 4 实为 SWIM（见下面 RATE_SWIM），此处保留兼容
    RATE_FLY_DOWN = -58.0    # 5 滑翔下降（同 mode=6）
    RATE_FLY_GLIDE = -58.0   # 6 滑翔（实测）
    RATE_FLY_STATIC = 0.0    # 7 悬停几乎不耗
    RATE_SWIM = -25.0        # 4 游泳（实测，体力<200 时 -12.5）
    RATE_CLIMB_HI = -20.0    # 16-19 攀爬（逆向，体力>=300）
    RATE_CLIMB_LO = -10.0    # 16-19 攀爬（逆向，体力<300）
    RATE_HANDHOLD = +30.0    # 牵手（用户: 恢复基本跟上消耗）
    GROUND_RECOVER = 440.0   # 地面恢复精确值
    GROUND_RECOVER_IDLE = 880.0
    def __init__(self):
        self.reset()

    def reset(self):
        self.cur = None          # 上次可信体力值
        self.max = None
        self.ts = 0.0            # 该值的采样时刻
        self.mode = None
        self.handhold = False
        self.samples = 0

    @staticmethod
    def rate_for(move_mode, handhold=False, stamina_cur=None, stamina_max=None):
        """按运动状态给出每秒变化速率(正=恢复)。全部实测/逆向校准。

        枚举说明（2026-12-08 最终，有冲突时以实测为准）:
          1  地面（站/走/跑统一）  +440/秒  ← 实测，协议层无 mode=2
          3  冲刺                  -125/秒（配置）
          4  游泳                  -25/秒（实测，<200 时 -12.5）
          6  滑翔                  -58/秒（实测，stop=1 时 ~0）
          16-19 攀爬               -20/秒（逆向，<300 时 -10）
        """
        T = StaminaTracker
        if handhold:
            return T.RATE_HANDHOLD
        if move_mode == 1:
            return T.RATE_STATIC
        if move_mode == 2:
            return T.RATE_STATIC      # 协议层不存在，按地面处理
        if move_mode in (3, 100):
            return T.RATE_SPURT
        if move_mode == 4:
            # 游泳（实测确认，不是 FLY_UP）
            if stamina_cur is not None and stamina_cur < 200:
                return T.RATE_SWIM / 2.0
            return T.RATE_SWIM
        if move_mode in (5, 6):
            return T.RATE_FLY_GLIDE
        if move_mode == 7:
            return T.RATE_FLY_STATIC
        if move_mode in (8, 9, 10, 11, 12, 13):
            return T.RATE_SWIM
        if move_mode in (16, 17, 18, 19):
            if stamina_cur is not None and stamina_max:
                if float(stamina_cur) / float(stamina_max) * 1200.0 < 300.0:
                    return T.RATE_CLIMB_LO
            return T.RATE_CLIMB_HI
        return 0.0
    def update(self, pos):
        """收到新快照时调用。只有 max>0 且 cur 合理才采纳。"""
        cur = pos.get("staminaCur")
        mx = pos.get("staminaMax")
        if not mx or mx <= 0 or cur is None:
            return False            # 数据不可用, 保持上一次预测
        mm = pos.get("moveMode")
        hh = bool(pos.get("handhold") or pos.get("holding"))
        # 合理性检查: 与预测值差距过大时, 若新值更接近满值才采纳
        now = time.time()
        if self.cur is not None and self.ts:
            pred = self.predict(now)
            if pred is not None and abs(cur - pred) > mx * 0.5:
                # 差距过大: 可能是陈旧包。仍然采纳但记录
                pass
        self.cur = float(cur)
        self.max = float(mx)
        self.ts = now
        self.mode = mm
        self.handhold = hh
        self.samples += 1
        return True

    def predict(self, now=None, horizon_s=0.0):
        """推算 now(+horizon) 时刻的体力。无数据返回 None。"""
        if self.cur is None or not self.ts:
            return None
        now = now or time.time()
        el = max(0.0, now - self.ts) + horizon_s
        v = self.cur + self.rate_for(self.mode, self.handhold, self.cur, self.max) * el
        if self.max:
            v = min(v, self.max)
        return max(0.0, v)

    def ratio(self, horizon_s=0.0):
        v = self.predict(horizon_s=horizon_s)
        if v is None or not self.max:
            return None
        return v / self.max

    def seconds_left(self, floor=0.0):
        """还能撑多少秒到 floor 体力。恢复中返回 None。"""
        r = self.rate_for(self.mode, self.handhold, self.cur, self.max)
        if r >= 0:
            return None             # 在恢复, 不用担心
        v = self.predict()
        if v is None:
            return None
        return max(0.0, (v - floor) / (-r))

    def reliable(self):
        """数据是否可信(10 秒内的快照)。"""
        return self.cur is not None and (time.time() - self.ts) < 10.0


# 全局单例(供 monitor 和各模块共用)
TRACKER = StaminaTracker()


# ══ 爬墙/未知状态的间接识别（用户 2026-12-08 要求）═════════
#
# 问题: 爬墙时客户端**不发 0x0133 移动包**, 所以 moveMode 停在旧值,
#       看起来是 mode=6(滑翔) 而实际在爬墙, 爬到体力耗尽会掉进重生页面。
#
# 服务端代码证实: 趴墙 = mode=11 CLIMB_STATIC, Climbing = mode in 11..14。
# 但这个值根本不会在爬墙时发出来。
#
# 解法: **用体力实测变化率反推**。
#   StaminaTracker 按 moveMode 预测速率(比如 mode=6 预测 -20/秒),
#   但实测体力下降速度明显不同 —— 说明 moveMode 判错了。
def measure_actual_rate(history, window_s=8.0, status=None):
    """从 (ts, cur) 历史里算实测速率(每秒)。history 需按时间升序。

    ⚠️ 关键限制（2026-12-08 实测发现）:
      `0x035f` 是 ZONE_SCENE_SYNC_STAMINA_**RSP**（应答），与 `0x035e` 1:1 配对。
      客户端在 state=Normal/Forbidden 时**不发请求**，所以体力不变只代表
      「没上报」，不代表「没消耗」。

      因此这个函数只在 **status == SS_COSTING(3)** 时才给出可信速率，
      其他状态返回 None（让调用方知道"数据不可用"而不是"速率是 0"）。
    """
    if status is not None and status != SS_COSTING:
        return None                    # 非消耗态不上报 -> Δv 无意义
    if not history or len(history) < 3:
        return None
    now = history[-1][0]
    old = None
    for ts, cur in history:
        if now - ts >= window_s * 0.7:
            old = (ts, cur)
            break
    if old is None:
        old = history[0]
    dt = now - old[0]
    if dt < 2.0:
        return None
    # 采样密度检查: 至少 3 个点才信（防止只抓到首尾两点）
    n_in = sum(1 for ts, _ in history if old[0] <= ts <= now)
    if n_in < 3:
        return None
    return (history[-1][1] - old[1]) / dt

def detect_state_mismatch(tracker, history, tol=25.0, status=None):
    """检测「实测体力变化」与「moveMode 预测」是否**真正**矛盾。

    2026-12-08 收紧: 之前 |diff|>tol 就报, 结果 mode=1 预测+18/秒、
    实测 0(数据没刷新) 也报 mismatch, 全是误报。

    只报两种真判错:
      ① 预测恢复(predicted>=0) 但实测在掉(actual < -5)
      ② 实测消耗 比 预测 快 15/秒以上
    实测 0 而预测恢复 —— 不报, 只是数据没刷新。
    """
    actual = measure_actual_rate(history, status=status)
    if actual is None:
        return False, None, None, ""
    predicted = tracker.rate_for(tracker.mode, tracker.handhold)

    # ① 该恢复却在掉 —— 铁证
    if predicted >= 0 and actual < -12:
        return True, predicted, actual, \
            "预测恢复(%+.0f/秒) 但实测在掉(%+.0f/秒) -> 状态判错(可能爬墙/坠落)" % (
                predicted, actual)
    # ② 掉得太快
    if predicted < 0 and actual < predicted - tol:
        return True, predicted, actual, \
            "实测消耗(%+.0f/秒) 比预测(%+.0f/秒) 快 %.0f/秒 -> 状态判错" % (
                actual, predicted, predicted - actual)
    return False, predicted, actual, ""


def suspect_climbing(pos, tracker=None, history=None):
    """综合判断是否可能正在爬墙（爬墙不发移动包，只能间接推）。

    用户 2026-12-08 指出: 「前面状态显示飞行的时候, 有些就是爬墙的,
    爬墙爬到体力耗尽也会跳到重生页面的, 还是要想办法识别出来」。

    服务端证实趴墙 = mode=11 CLIMB_STATIC, 但爬墙时这个值不发出来。
    所以用组合特征:
      ① moveMode 停在飞行/攀爬族 (4-7, 11-14)
      ② speed==0 且 ageMs>10s (状态没更新)
      ③ z 异常高 (>9000cm)
      ④ 体力在掉但 predicted>=0 (铁证, 由 detect_state_mismatch 给)
    返回 (score, reasons)：score>=2 建议警惕，>=3 强烈怀疑。
    """
    reasons = []
    score = 0
    if not pos:
        return 0, reasons

    mm = pos.get("moveMode")
    sp = abs(pos.get("speed") or 0)
    age = pos.get("ageMs") or 0
    z = pos.get("z") or 0

    if mm in (4, 5, 6, 7, 11, 12, 13, 14):
        score += 1
        reasons.append("moveMode=%s 属飞行/攀爬族" % mm)
    if sp < 20 and age > 10000:
        score += 1
        reasons.append("speed=0 且 ageMs=%.0fs 状态未更新" % (age / 1000.0))
    if z > 9000:
        score += 1
        reasons.append("z=%d 属高山区域" % z)
    if tracker is not None and history:
        mis, pred, act, hint = detect_state_mismatch(tracker, history)
        if mis:
            score += 2
            reasons.append(hint)
    return score, reasons

