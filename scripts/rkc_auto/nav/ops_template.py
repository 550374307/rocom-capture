"""通用游戏操作模板 —— 所有涉及输入的动作都走这里。

2026-12-09。用户要求:

> 「我感觉涉及到大世界移动的，都要开威胁感知那些能力，你可以写好一个通用的
>   模板。正常测试跑图、传送的时候基于模板去用。除非是一些刻意需要关闭威胁
>   感知能力的验证，否则都用模板，这样不会走着特意撞到野生精灵。」

## 模板做三件事

1. **清理现场**（recover.recover_world）
   保证在大世界、无残留菜单、不在战斗。流程入口必调。

2. **威胁感知闸门**（safety_client + safety_checks）
   每次输入前查: 前方 blocked / 战斗 / 体力 / 附近野怪。
   除非显式 ignore_threat=True（仅在刻意验证时用）。

3. **用户活动守卫**（pad._guard_user）
   用户一动键鼠就等或让出。已在 pad 层实现，这里透传。

## 用法

    from rkc_auto.nav import ops_template as T

    T.move_to(tx, ty, reason="run_route")        # 带威胁感知
    T.teleport_to("王国城堡的魔力之源")            # 带现场清理
    T.move_to(tx, ty, ignore_threat=True)         # 刻意关掉（仅验证）

## 为什么统一在这里

散在各自脚本里会漏。用户实测反馈: 跑图时撞野怪、撞悬崖，
都是因为某个脚本忘了查 safety。
"""

import time

from . import safety_client as S
from . import safety_checks as SC
from .map import recover as REC

# 威胁判据参数
STAMINA_MIN_RATIO = 0.25
WILD_RADIUS_CM = 800.0


class ThreatBlocked(Exception):
    """威胁感知阻止了本次操作。"""


def check_threat(log=None, stamina_min=STAMINA_MIN_RATIO):
    """查一次威胁。返回 (可以继续, 原因)。"""
    st = S.state()
    if not st:
        return False, "\u65e0\u72b6\u6001\u6570\u636e"

    if st.get("inBattle"):
        return False, "\u5728\u6218\u6597\u4e2d"

    stop, why = S.should_stop(st)
    if stop:
        return False, why

    ratio = st.get("staminaRatio")
    if ratio is not None and ratio < stamina_min:
        return False, "\u4f53\u529b %.0f%% < %.0f%%" % (ratio * 100, stamina_min * 100)

    wilds = st.get("nearbyThreats")
    if wilds:
        try:
            risks = SC.check_wild_pets(st, wilds, radius=WILD_RADIUS_CM)
            if risks:
                return False, "\u9644\u8fd1\u91ce\u602a %d" % len(wilds)
        except Exception:
            pass

    return True, "OK"


def prepare(action="", log=None, max_rounds=8):
    """动作前置: 清理现场 + 威胁检查。返回 (就绪, 说明)。"""
    ok, why = REC.recover_world(max_rounds=max_rounds, log=log)
    if not ok:
        return False, "\u6e05\u7406\u5931\u8d25: " + why
    return check_threat(log=log)


def move_to(tx, ty, reason="", ignore_threat=False, log=None, **kw):
    """带威胁感知的移动。"""
    from ..run_route import move as M

    if not ignore_threat:
        ok, why = prepare(reason, log=log)
        if not ok:
            if log:
                log("  [\u6a21\u677f] \u963b\u6b62\u79fb\u52a8: %s" % why)
            raise ThreatBlocked(why)

    return M.move_to(tx, ty, log=log or print, **kw)


def teleport_to(name, log=None, ignore_threat=False):
    """带现场清理的传送（按名字）。返回 (成功, 说明)。"""
    from .map import teleport_v4 as TV

    if not ignore_threat:
        ok, why = prepare("teleport", log=log)
        if not ok:
            if log:
                log("  [\u6a21\u677f] \u963b\u6b62\u4f20\u9001: %s" % why)
            return False, "\u5a01\u80c1\u963b\u6b62: " + why

    v = TV.TeleportV4(verbose=bool(log))
    tgt = None
    for p in v.mana:
        if p.get("n") == name:
            tgt = p
            break
    if tgt is None:
        return False, "\u627e\u4e0d\u5230\u76ee\u6807: " + name

    return v.teleport(tgt)


def close_map(log=None):
    return REC.close_map_safe(log=log)