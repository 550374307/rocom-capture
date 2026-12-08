"""坐骑与飞行状态机 —— 按用户实际操作校正(2026-12-08)。

**重要**: 此前按 INPUT_SYSTEM.md 的 IMC 绑定写成「水中 E / 空中 E」是**错的**。
用户实际操作说明:

  陆地:     按 R 乘骑
  水中:     按 R 乘骑(不是 E)
  空中:     按空格 —— 不是召唤, 是飞行推进

## 完整的按键语义(用户原话)

  陆地 -> 空中:
    按空格起跳
      * 部分精灵有二段跳技能, 就没有空格起跳能力, 改用坐骑技能键起跳
    到空中后**再按一次空格** -> 自动切换乘坐飞行精灵起飞
    之后**每隔几秒按空格** -> 触发飞行提供限时向上的力, 维持飞行

  水中乘骑 -> 空中:
    按空格起跳到空中
    再按空格 -> 切飞行精灵起飞
    之后同样每隔几秒按空格维持

  空中 -> 陆地:
    飞行状态下**按空格** -> 缓慢下落
    快速落地: 按 X 取消乘坐
    快速下落技巧: X 取消 -> 快落地时按 R 或空格重新乘骑, **交替按**可快速下落
    极端做法: X 取消快速下落, 快落地时 R/空格 乘骑飞行精灵
      **该操作没操作好容易摔死**

## 按键语义全表(用户实测校正)

| 键 | 作用 | 备注 |
|----|------|------|
| **R** | 乘骑(陆地/水中) | **只能上, 不能下** —— 乘骑中按 R 无效 |
| **X** | 取消乘坐 / 取消攀爬 | **唯一的「下来」键** |
| **空格** | 起跳 / 起飞 / 维持飞行 / 缓慢下落 / 跳跃攀爬 | 含义随状态变 |
| **W** | 前进; 靠近墙自动攀爬; 攀爬中继续向上 | 攀爬无专用键 |
| **坐骑技能键** | 二段跳精灵的起跳 | 有二段跳就没空格起跳 |

## 攀爬(无专用按键)

- 靠近墙面**按 W 前进**自动攀爬
- 攀爬中按 **X** 取消
- 攀爬中按 **空格** 跳跃攀爬一段距离(更快, 额外扣体力)
- 攀爬**持续消耗体力**
- **乘坐精灵时无法触发攀爬**

## 由此得出的结构

同一个空格在不同状态下含义完全不同:

  地面骑乘 -> 起跳
  空中(未飞) -> 切飞行精灵起飞
  空中(已飞) -> 维持高度 / 缓慢下落

所以这不是「键位映射」, 是**状态机**。写死映射必然错。
"""

import time

# ── 移动模式(SceneMoveType) ──────────────────────────────
MODE_STATIC = 1
MODE_GROUND = 2
MODE_SPURT = 3
MODE_SWIM = 4
MODE_FLY_UP = 5
MODE_FLY_DOWN = 6
MODE_FLY_GLIDING = 7
MODE_FLY_STATIC = 8

# ── 键 ──────────────────────────────────────────────────
KEY_R = "r"          # 乘骑(只能上, 不能下 —— 乘骑中按 R 无效)
KEY_SPACE = " "      # 起跳 / 起飞 / 维持 / 下落
KEY_X = "x"          # 取消乘坐 / 取消攀爬(唯一的「下来」键)
# 坐骑技能键。**用右键, 不用 LShift**。
#
# 2026-12-09 用户实测确认(GAME_KEYMAPPING.md 2.4 节):
#   鼠标右键 = 万能坐骑技能键(飞行/陆地/水行精灵都能触发)
#   LShift   = 主坐骑技能, 效果取决于精灵种类
#
# 关键差异(名古龙类飞行精灵):
#   右键  -> 飞行(向上飞一段距离)  <- 这才是要的
#   LShift -> 悬停(持续扣体力), 不是飞行
#
# 所以二段跳精灵起跳必须用右键 —— 用 shift 会变成悬停。
# 对应手柄 East(B) -> RButton(见 tools/scene_ops.py 的 rightclick 约定)
KEY_SKILL = "b"      # 手柄 B / 鼠标右键(RButton)

# 陆地乘骑是 Released 触发, 需按住足够久
RIDE_HOLD_MS = 120

# 飞行维持: 每隔几秒按一次空格补充向上力。
#
# 2026-12-09 实测校准(dump 85821 个移动包, 1952 个飞行包, 31 个上升脉冲):
#   脉冲间隔  中位 2.99s  P25 1.57s  P75 4.43s  最小 0.68  最大 12.60
#   脉冲高度  中位 910cm  最大 2709cm
#
# 关键: **脉冲周期就是按键周期**, 不是游戏强制的 —— 所以自动化要自己定节奏。
#
# 2026-12-09 精细实测(dump 85831 个移动包):
#
#   [脉冲上升高度]  34 个脉冲

#     轻按     -> 不固定(159~1237), 是触发不完整, 不可依赖
#     => 自动化必须**按满**, 才能拿到可预测的 1418cm
#
#   [下坠速率] 两种状态确实不同
#     飞行中(mode6/ride1)  中位 547 cm/s  P25 193(滑翔阻力)  P75 785
#     取消骑乘后(ride0)    中位 428 cm/s  P25 322              P75 632
#     => 取消后更快但差距不大; 飞行中主动下压 P75 反而更高(785)
#
#   [落地撞击]  211 次落地事件
#     撞击前速率  中位 822  P90 1235  最大 2875 cm/s
#     速度变化量  中位 837  最大 2860 cm/s (落地后基本归零)
#
# 维持高度临界值 = 1418 / 547 = 2.59s(用满按的 1418 和飞行中下坠 547)
#
# **但体力才是真瓶颈, 不是高度** —— 2026-12-09 实测双峰结构:
#
#   按空格推进   单次扣 160~213 点(瞬时 500~694 点/秒)
#   滑翔维持     131~141 点/秒(不按键也一直扣)
#   平均         68.3 点/秒
#
#   满体力 2100 只飞了 30.8 秒(实测 00:06:57->00:07:23, 1819->0)
#
# 按 2400ms 一次: 30s 内按 12 次 x ~180 点 = 2160 点, 刚好耗尽。
# 拉长到 2800ms: 30s 内按 10 次 = 1800 点, 留 300 点给滑翔, 更安全。
# 高度会掉一些(2.8s > 2.59s 临界值), 但飞行距离够用:
#   30 秒 x 平均 500cm/s = 150m, 够跨过大部分地形。
FLAP_INTERVAL_MS = 2800

# 体力模型(实测双峰)
STAMINA_PER_FLAP = 180.0      # 单次推进扣的体力(160~213 的中位)
STAMINA_FLY_PER_SEC = 135.0   # 滑翔每秒扣的体力(131~141 的中位)

# 飞行总消耗(实测平均, 与按不按空格无关)。
# 2100 / 68.3 = 30.7 秒, 与实测 30.8 秒吻合。
FLY_STAMINA_PER_SEC = 68.3

# 单次按键的固定上升量(实测 1416cm, 变异系数 4.22%)。
# 按键是数字信号, 没有力度差异 —— 每次都是这个值。
FLAP_RISE_CM = 1416

# 飞行中下坠速率(实测中位)。用于预估「不按键能撑多久」。
FALL_RATE_FLYING = 547.0
# 取消骑乘后的下坠速率(实测中位)。比飞行中略慢, 但没阻力保护。
FALL_RATE_UNRIDDEN = 428.0

# 落地保护: 距地面低于这个高度才允许 X 取消, 否则容易摔死
#
# 2026-12-09 实测校准(8 个 dump 样本 + 用户受控实验):
#
#   落差      伤害
#   <15m      不扣血(9.7m / 9.9m 实测都不扣)
#   15~17m    扣 1(用户实测 3050->1350 = 17m 扣1)
#   17~42m    线性 1->4
#   42~47m    线性 4->6
#   >=47m     扣满 6 = 摔死(用户: 6300->1350 = 49.5m 摔死)
#
# 用户原话: 「50m 左右应该是摔死的阈值」—— 与数据吻合(47.6m 已摔死)。
#
# 所以 15m 以下是安全的, 取 FallHurtCm 作保守上限。
SAFE_CANCEL_HEIGHT_CM = 1500




def flight_seconds(stamina_cur, interval_ms=None):
    """剩余体力还能飞多少秒。

    模型(实测校准): 体力按每秒 68.3 点匀速掉, 与按不按空格无关 ——
    按空格只是把消耗「集中」到那一下(瞬时 500~694 点/秒),
    不按键时降到 131~141 点/秒, 两者加权后平均就是 68.3。

    验证: 2100 / 68.3 = 30.7 秒, 与实测 30.8 秒吻合。

    所以间隔长短**不影响总续航**, 只影响高度维持和消耗的平滑度。
    """
    if stamina_cur <= 0:
        return 0.0
    return stamina_cur / FLY_STAMINA_PER_SEC


def flap_count(stamina_cur, interval_ms=None):
    """这些体力还能按几次推进。"""
    iv = interval_ms if interval_ms is not None else FLAP_INTERVAL_MS
    secs = flight_seconds(stamina_cur)
    return int(secs * 1000.0 / iv)

def is_ground_mode(m):
    return m in (MODE_STATIC, MODE_GROUND, MODE_SPURT)


def is_water_mode(m):
    return m == MODE_SWIM


def is_air_mode(m):
    return m in (MODE_FLY_UP, MODE_FLY_DOWN, MODE_FLY_GLIDING, MODE_FLY_STATIC)


def is_climb_mode(m):
    return 11 <= m <= 14


# ── 坐骑种类 ────────────────────────────────────────────
KIND_NONE = "none"
KIND_LAND = "land"
KIND_WATER = "water"
KIND_FLY = "fly"


def ride_key(move_mode):
    """召唤坐骑的键。陆地和水里都是 R。"""
    if is_ground_mode(move_mode) or is_water_mode(move_mode):
        return KEY_R, RIDE_HOLD_MS
    # 空中不能召唤(见 PREVENT_FALL.md: 高空无法召唤)
    return None, 0


class RideState:
    """跟踪坐骑/飞行状态。"""

    def __init__(self):
        self.riding = False
        self.kind = KIND_NONE       # land / water / fly
        self.airborne = False       # 是否已离地
        self.last_toggle_ms = -1_000_000_000
        self.last_flap_ms = -1_000_000_000
        self.SETTLE_MS = 1200       # 切换后的静默期(等协议上报)

    def observe(self, ride_move, move_mode, now_ms=None):
        """吃一个移动包, 更新状态。"""
        self.riding = (ride_move == 1)
        self.airborne = is_air_mode(move_mode)
        if not self.riding:
            self.kind = KIND_NONE
        elif is_water_mode(move_mode):
            self.kind = KIND_WATER
        elif is_air_mode(move_mode):
            # 空中还骑着 = 已经是飞行精灵(或正在切)
            self.kind = KIND_FLY
        elif is_ground_mode(move_mode):
            self.kind = KIND_LAND
        return self.riding

    def can_toggle(self, now_ms=None):
        now = now_ms if now_ms is not None else int(time.time() * 1000)
        return (now - self.last_toggle_ms) >= self.SETTLE_MS

    def mark_toggle(self, now_ms=None):
        self.last_toggle_ms = now_ms if now_ms is not None else int(time.time() * 1000)

    def need_flap(self, now_ms=None):
        """飞行中是否需要补一次空格维持高度。"""
        now = now_ms if now_ms is not None else int(time.time() * 1000)
        return (now - self.last_flap_ms) >= FLAP_INTERVAL_MS

    def mark_flap(self, now_ms=None):
        self.last_flap_ms = now_ms if now_ms is not None else int(time.time() * 1000)


def plan_action(st, move_mode, want_fly=False, want_land=False,
                stamina_ratio=1.0, stamina_ok=True,
                ground_z=None, cur_z=None, has_double_jump=False, want_climb_fast=False,
                now_ms=None):
    """决定这一轮按什么键。

    参数:
      want_fly    是否要飞过去(前方有悬崖/水, 或目标很远)
      want_land   是否要落地
      ground_z    脚下地面高度(厘米), 给落地保护用
      cur_z       当前高度(厘米)
      has_double_jump  该坐骑是否有二段跳技能(有二段跳就没有空格起跳)

    返回 {action, key, holdMs, reason}
      action: ride | unride | jump | takeoff | flap | descend | cancel | none
    """
    now = now_ms if now_ms is not None else int(time.time() * 1000)

    # ── 1. 空中 ──────────────────────────────────────
    if st.airborne or is_air_mode(move_mode):
        # 1a. 还没切飞行精灵 -> 按空格起飞
        if st.kind != KIND_FLY:
            return {"action": "takeoff", "key": KEY_SPACE, "holdMs": 0,
                    "reason": "空中按空格 -> 切飞行精灵起飞"}

        # 1b. 要落地
        if want_land:
            h = None
            if ground_z is not None and cur_z is not None:
                h = cur_z - ground_z
            if h is not None and h < SAFE_CANCEL_HEIGHT_CM:
                return {"action": "cancel", "key": KEY_X, "holdMs": 0,
                        "reason": "离地 %.1fm < %.1fm, 可安全按 X 取消" % (h / 100, SAFE_CANCEL_HEIGHT_CM / 100)}
            return {"action": "descend", "key": KEY_SPACE, "holdMs": 0,
                    "reason": "按空格缓慢下落(高 %.1fm, 暂不取消)" % ((h or 0) / 100)}

        # 1c. 维持飞行: 每隔几秒补一次
        if st.need_flap(now):
            return {"action": "flap", "key": KEY_SPACE, "holdMs": 0,
                    "reason": "维持飞行(每 %dms 补一次)" % FLAP_INTERVAL_MS}
        return {"action": "none", "key": None, "holdMs": 0, "reason": "飞行中, 等下一次维持"}

    # ── 2. 水中 ──────────────────────────────────────
    if is_water_mode(move_mode):
        if not st.riding:
            return {"action": "ride", "key": KEY_R, "holdMs": RIDE_HOLD_MS,
                    "reason": "水中按 R 乘骑水系坐骑"}
        if want_fly:
            return {"action": "jump", "key": KEY_SPACE, "holdMs": 0,
                    "reason": "水中按空格起跳到空中(再按一次切飞行)"}
        return {"action": "none", "key": None, "holdMs": 0, "reason": "水中骑乘中"}

    # ── 3. 地面 ──────────────────────────────────────
    if is_ground_mode(move_mode):
        if st.riding:
            if want_fly:
                k = KEY_SKILL if has_double_jump else KEY_SPACE
                why = ("二段跳精灵: 按右键起跳(左shift 会变悬停)" if has_double_jump
                       else "按空格起跳(空中再按一次切飞行)")
                return {"action": "jump", "key": k, "holdMs": 0, "reason": why}
            if stamina_ok and stamina_ratio < 0.25:
                return {"action": "unride", "key": KEY_X, "holdMs": 0,
                        "reason": "体力 %.0f%% < 25%%, 收起坐骑站着回复" % (stamina_ratio * 100)}
            return {"action": "none", "key": None, "holdMs": 0, "reason": "骑乘中"}

        # 未骑乘
        if want_fly:
            # 要飞: 先 R 骑上, 下一轮再起跳
            return {"action": "ride", "key": KEY_R, "holdMs": RIDE_HOLD_MS,
                    "reason": "要飞: 先按 R 骑上, 下一轮起跳"}
        if stamina_ok and stamina_ratio < 0.25:
            return {"action": "none", "key": None, "holdMs": 0,
                    "reason": "体力 %.0f%% 不足, 先回复" % (stamina_ratio * 100)}
        return {"action": "ride", "key": KEY_R, "holdMs": RIDE_HOLD_MS,
                "reason": "按 R 乘骑(步行太慢: 满体力仅跑 360m)"}

    # ── 4. 攀爬(11-14) ────────────────────────────────
    # 攀爬**没有专用按键** —— 靠近墙面按 W 前进就自动攀爬。
    # 攀爬中:
    #   W      继续向上
    #   X      取消攀爬(下来)
    #   空格   跳跃攀爬一段距离(更快, 但额外扣体力)
    # 攀爬持续消耗体力; 乘坐精灵时**无法**触发攀爬。
    if is_climb_mode(move_mode):
        # 体力见底就别硬爬了, 按 X 下来
        if stamina_ok and stamina_ratio < 0.15:
            return {"action": "cancel", "key": KEY_X, "holdMs": 0,
                    "reason": "攀爬中体力 %.0f%% < 15%%, 按 X 取消攀爬" % (stamina_ratio * 100)}
        # 要快点上去: 空格跳跃攀爬(省时间但更耗体力)
        if want_climb_fast and stamina_ok and stamina_ratio > 0.4:
            return {"action": "climb_jump", "key": KEY_SPACE, "holdMs": 0,
                    "reason": "空格跳跃攀爬(更快, 体力 %.0f%% 充足)" % (stamina_ratio * 100)}
        return {"action": "climb", "key": None, "holdMs": 0,
                "reason": "攀爬中(W 继续向上, 空格跳爬, X 取消)"}

    return {"action": "none", "key": None, "holdMs": 0, "reason": "模式 %d 无动作" % move_mode}