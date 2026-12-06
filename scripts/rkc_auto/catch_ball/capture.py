"""捕捉流程 —— catch_ball 模块内部。

一轮捕捉:
  1. 选目标(实时位置, 排除超龄数据)
  2. 检查状态: 游泳/攀爬/乘骑/战斗中都不能丢
  3. 距离过远 -> 交给 run_route 的走位靠近
  4. 投掷槽校验: 是精灵就中止(否则会直接进战斗)
  5. 长按RT瞄准 -> 边瞄准边转yaw -> 松手丢球
  6. 判定捕获(服务端 throw_log)
"""

import math, time

from ..common import position, player_state, get

from . import CATCH_MAX_DIST, TARGET_FRESH_MS
from . import target as T
from . import throw as TH


def blocked_reason():
    """当前是否有阻止丢球的状态。返回 (ok, 原因)。"""
    st = player_state()
    if not st or st.get("err"):
        return False, "状态读取失败"
    if st.get("inBattle"):
        return False, "战斗中"
    if st.get("swimming"):
        return False, "游泳中"
    if st.get("climbing"):
        return False, "攀爬中"
    if st.get("riding"):
        return False, "乘骑中(可丢, 需确认)"
    return True, ""


def last_throw_caught():
    """最近一次投掷是否捕获成功。"""
    r = TH.last_throw()
    if not r:
        return None
    return bool(r.get("caught"))


def capture_once(species=None, max_dist=CATCH_MAX_DIST, closer=None, log=print):
    """尝试捕捉一只。closer: 负责靠近的回调(可传 run_route 的走位)。

    返回 dict: {ok, reason, target, caught}
    """
    ok, why = blocked_reason()
    if not ok:
        if why == "战斗中":
            return {"ok": False, "reason": why, "caught": False}
        return {"ok": False, "reason": why, "caught": False}

    cand = T.nearest(max_dist=max_dist, species=species)
    if not cand:
        return {"ok": False, "reason": "无可捕捉目标", "caught": False}

    w = cand["w"]
    log("  目标 %s lv=%s 距离 %.0fcm" % (w.get("species"), w.get("lv"), cand["dist"]))

    if cand["dist"] > max_dist:
        if closer is None:
            return {"ok": False, "reason": "距离过远且无走位回调", "caught": False}
        log("  距离过远, 靠近...")
        if not closer(w.get("x"), w.get("y"), max_dist * 0.7):
            return {"ok": False, "reason": "靠近失败", "caught": False}
        cand = T.nearest(max_dist=max_dist * 1.5, species=species)
        if not cand:
            return {"ok": False, "reason": "靠近后目标丢失", "caught": False}
        w = cand["w"]

    bid, bname = TH.current_ball()
    if bid == 0:
        return {"ok": False, "reason": "投掷槽是精灵(会进战斗), 需先切球", "caught": False}
    if bid:
        log("  使用球种 %s(%s)" % (bname or "?", bid))

    angle = math.degrees(math.atan2((w.get("y") or 0) - (position().get("y") or 0),
                                 (w.get("x") or 0) - (position().get("x") or 0))) % 360
    ok2, err = TH.throw_at(angle, log=log)
    if not ok2:
        return {"ok": False, "reason": "瞄准失败", "caught": False}
    time.sleep(2.0)
    caught = last_throw_caught()
    return {"ok": True, "reason": "已丢出", "caught": bool(caught),
            "target": w.get("species"), "yaw_error": err}