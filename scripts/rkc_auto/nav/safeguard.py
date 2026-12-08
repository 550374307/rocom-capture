"""跑图安全兜底 —— 处理「角色卡死」这类无法用输入解决的死局。

实测教训(2026-12-08 早上):
  角色体力耗尽(0/2100)卡在滑翔态(moveMode=6) z=1403,
  所有输入(Space/X/推杆/start/ESC/select)全部无反应,
  位置包停止刷新(age>360秒), 传送也打不开地图。

结论: 存在无法通过虚拟手柄解决的状态。必须尽早识别并止损。
"""

import time

# 判定阈值
STUCK_AGE_MS = 90000        # 位置包超过 90 秒没刷新 = 卡死
STUCK_POS_CM = 50.0         # 位置变化 < 50cm 视为未移动


def is_frozen(pos=None, wait_s=0):
    """判断角色是否卡死。返回 (frozen, reason)。

    「卡死」定义(实测): 位置包 age 持续增长且位置不变。
    注意: 正常静止时 age 也会增长(因为不发移动包), 所以要看 speed/stop 字段。
    """
    from .. import common
    if pos is None:
        pos = common.position()
    age = pos.get("ageMs") or 0
    if age < STUCK_AGE_MS:
        return False, "age %.0fs 未超阈值" % (age/1000)
    # age 大但如果在真的静止(切菜单/站着不动)也算正常, 需要看实际能否移动
    # 这里只能报"疑似", 由调用方实测移动来确认
    return True, "位置包 %.0f 秒未刷新" % (age/1000)


def probe_move(ms=1200):
    """实测能否移动: 推杆一小段, 看位置变化。返回 (moved_cm, before, after)。"""
    import math
    from .. import common
    from ..common import pad
    p0 = common.position()
    if not p0.get("x"):
        return 0.0, p0, p0
    try:
        pad.stick(lx=0, ly=28000, ms=ms)
    except Exception:
        pass
    time.sleep(ms/1000.0 + 0.6)
    try:
        pad.neutral()
    except Exception:
        pass
    p1 = common.position()
    if not p1.get("x"):
        return 0.0, p0, p1
    d = math.hypot((p1.get("x") or 0)-(p0.get("x") or 0),
                   (p1.get("y") or 0)-(p0.get("y") or 0))
    return d, p0, p1


def diagnose():
    """完整诊断: 返回 dict 描述当前是否卡死。"""
    from .. import common
    from ..common import battle as B
    pos = common.position()
    ps = common.player_state()
    out = {
        "pos": (pos.get("x"), pos.get("y"), pos.get("z")),
        "ageMs": pos.get("ageMs"),
        "moveMode": ps.get("moveMode"),
        "stamina": ps.get("staminaCur"),
        "uiState": ps.get("uiState"),
        "inBattle": B.in_battle_fast(),
    }
    frozen, why = is_frozen(pos)
    out["suspectedFrozen"] = frozen
    out["frozenReason"] = why
    if frozen:
        moved, p0, p1 = probe_move()
        out["probeMoved"] = round(moved, 1)
        out["reallyFrozen"] = moved < STUCK_POS_CM
        out["moveMode"] = ps.get("moveMode")
    return out