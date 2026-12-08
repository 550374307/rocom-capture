"""起飞 —— 从地面到滞空，然后切飞行精灵飞起来。

2026-12-09 建立。核心是用户口述的真实流程（比文档更准）:

  「不用乘骑，直接双击就能飞行；
    陆地乘骑状态下，需跳跃或者释放坐骑技能使得角色腾空，然后才能按空格起飞」

  「队伍必须有飞行精灵，否则无法生效」

## 两条路径

  路径 A（未乘骑）: 双击 A 即可起飞
      A(起跳) -> 滞空 -> A(切换飞行精灵+起飞)

  路径 B（乘骑中）: 必须先腾空
      A(起跳) 或 B(坐骑技能) -> 腾空 -> A(起飞)

## 关键参数: 0.5 秒

  用户: 「0.5S 间隔双击空格，只要主世界队列有飞行精灵，就会自动切换」

  含义: 第一次 A 起跳，角色在空中约 0.5 秒（落地前必须按第二次）。
  这是一个**时间窗**，不是固定延迟 —— 按早了角色还在上升按不动，
  按晚了已经落地。

## 成功判据（抓包，非像素）

  moveMode = 5  flying_down    飞行·下降
  moveMode = 6  flying_glide   飞行·滑翔

  天地图角色页的「移动」卡片直接显示这个。
  失败特征: moveMode 仍是 1/2（静止/步行），或 riding=False。

## 已知限制

  · 协议**没有当前坐骑的 gid** —— 只能靠 moveMode 推断起飞成功，
    不能确认「骑的是哪只精灵」。RideMove(field 18) 只有布尔。
  · 「队伍里有没有飞行精灵」无法从协议直接查（无队伍接口）。
    只能靠起飞结果反推: 双击后没起飞 => 队伍里大概率没有飞行精灵。
"""

import time

from ..common import player_state
from ..common import pad

# 飞行相关的 moveMode 取值（internal/server/api_script_player_state.go）
MODE_FLY_DOWN = 5   # 飞行·下降
MODE_FLY_GLIDE = 6  # 飞行·滑翔

# 起跳到滞空的时间窗。用户实测 0.5 秒。
LIFTOFF_GAP_MS = 500

# 起飞后等待状态变化的最长时间
CONFIRM_TIMEOUT_MS = 3000


def is_flying(st=None):
    """当前是否处于飞行状态。"""
    s = st if st is not None else player_state()
    mode = s.get("moveMode") or 0
    return mode in (MODE_FLY_DOWN, MODE_FLY_GLIDE)


def is_airborne(st=None):
    """是否在空中（半径判断，含静止在空中）。

    为什么需要这个: 飞行中按 A 会往上推（滑翔/爬升），
    而不是重新起飞。要先知道自己在哪一态。
    """
    s = st if st is not None else player_state()
    mode = s.get("moveMode") or 0
    # 5/6 是飞行；7 在 moveModeLabel 里算「静止」，但乘骑时 7 可能是空中悬停
    return mode in (MODE_FLY_DOWN, MODE_FLY_GLIDE, 7)


def takeoff(gap_ms=LIFTOFF_GAP_MS, confirm_timeout_ms=CONFIRM_TIMEOUT_MS,
            log=print, guard=None):
    """从地面起飞。返回 (成功, 说明)。

    流程（用户口述）:
      A 起跳 -> 空中 -> A 切换飞行精灵并起飞

    如果已在飞行，直接返回成功，不做任何动作。
    """
    st = player_state()
    if is_flying(st):
        log("  [起飞] 已在飞行中，跳过")
        return True, "已在飞行"

    mode = st.get("moveMode") or 0
    riding = st.get("riding")

    if riding:
        log("  [起飞] 乘骑中(mode=%d)，先腾空" % mode)
        # 乘骑时按 A 是「起跳」，起跳后滞空再按 A 才能切飞行精灵
    else:
        log("  [起飞] 未乘骑，双击 A 起飞")

    # 第一次 A: 起跳 / 腾空
    r1 = pad.press("a", ms=100)
    if r1.get("err"):
        return False, "按键失败: " + r1["err"]

    time.sleep(gap_ms / 1000.0)

    # 第二次 A: 滞空中切换飞行精灵并起飞
    r2 = pad.press("a", ms=100)
    if r2.get("err"):
        return False, "按键失败: " + r2["err"]

    # 等状态变化
    t_end = time.time() + confirm_timeout_ms / 1000.0
    while time.time() < t_end:
        time.sleep(0.15)
        st2 = player_state()
        if is_flying(st2):
            log("  [起飞] 成功, moveMode=%d (飞行)" % st2.get("moveMode"))
            return True, "起飞成功"

    # 失败诊断
    st3 = player_state()
    m3 = st3.get("moveMode")
    log("  [起飞] 失败, 仍是 moveMode=%d %s" % (m3, st3.get("moveModeLabel")))
    return False, "未起飞(mode=%d)" % m3


def land_if_flying(log=print):
    """如果正在飞，落到地面。

    落地方式: 停止按 A 让角色自然滑翔下降，
    或按 X（back -> Escape）取消坐骑。
    """
    st = player_state()
    if not is_flying(st):
        return True, "未在飞行"
    log("  [落地] 等待自然下降")
    t_end = time.time() + 8000 / 1000.0
    while time.time() < t_end:
        time.sleep(0.3)
        if not is_flying():
            log("  [落地] 已落地")
            return True, "已落地"
    return False, "超时未落地"


def flap_up(log=print):
    """飞行中向上推进一次。

    实测: 单次脉冲固定上升 1416cm（17 样本，变异系数 4.22%），
    消耗 160~213 点体力。FLAP_INTERVAL_MS=2800。
    """
    if not is_flying():
        return False, "未在飞行"
    pad.press("a", ms=120)
    log("  [飞行] 向上脉冲一次")
    return True, "已推进"