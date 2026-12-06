"""丢球 —— catch_ball 模块内部。

丢球顺序(实测):
  1. 校验投掷槽是球(不是精灵)
  2. 长按 RT 进入瞄准 —— 此时客户端持续发包, 视角可实时调整
  3. 瞄准过程中一步把真实朝向转到目标方位
  4. 松手 = 丢球

注意: 转向必须与长按并行(不能先转再按), 否则丢球瞬间的视角不是目标方向。
"""

import time, threading

from ..common import (position, player_state, get, to180, real_heading, TURN_RATE,
                     THROW_SLOT_KIND)
from ..common import pad

from . import AIM_HOLD_MS, YAW_TOL_DEG


def current_slot():
    """当前投掷槽。返回 (kind, conf_id, name)。

    kind: "ball" 球 / "pet" 精灵 / None 未知

    判定依据(按权威性排序):
      1. 协议权威: 最近一次投掷(0x0200)的 item_conf_id —— 0=精灵, >0=球。
         web 角色页的丢球区用的就是这个字段。
      2. 参考: selected_ball.kind (0x0204 类型码, 源码枚举 MainUIChooseType:
         ITEM=0 球 / PET=1 精灵 / MAGIC=2 魔法) —— 仅辅助。
    """
    d = get("/api/script/throws?limit=1&window=0")
    rows = d.get("throws") or []
    if rows:
        r = rows[0]
        ic = r.get("itemConfId")
        if ic is not None:
            if int(ic) > 0:
                return "ball", int(ic), r.get("itemName") or ""
            return "pet", r.get("gid") or 0, r.get("itemName") or ""
    # 没有投掷记录时退回 selected_ball
    p = position()
    sb = p.get("selectedBall")
    kind = p.get("selectedBallKind")
    if sb:
        k = THROW_SLOT_KIND.get(kind if kind is not None else 0, "ball")
        return k, int(sb), ""
    return None, 0, ""


def current_ball():
    """当前投掷物是不是球。返回 (ball_conf_id, name); conf_id=0 表示是精灵(危险)。"""
    kind, cid, name = current_slot()
    if kind == "ball":
        return cid, name
    if kind == "pet":
        return 0, name
    return None, ""
    d = get("/api/script/throws?limit=3&window=0")
    for r in (d.get("throws") or []):
        ic = r.get("itemConfId")
        if ic is None:
            continue
        if int(ic) > 0:
            return int(ic), r.get("itemName") or ""
        return 0, r.get("itemName") or ""
    return None, ""


def is_spawning_ball():
    """投掷槽当前是不是球(而不是精灵)。"""
    bid, _ = current_ball()
    return bid is not None and bid > 0


def throw_at(world_angle, hold_ms=AIM_HOLD_MS, log=print):
    """把真实朝向转到 world_angle 并丢球。返回 (ok, yaw_error)。"""
    p = position()
    if not p.get("x"):
        return False, None
    cur_heading = real_heading(p.get("camYaw") or 0)
    err = to180(world_angle - cur_heading)
    log("    转向: 当前 %.0f 目标 %.0f 误差 %+.1f" % (cur_heading, world_angle, err))

    start = time.time()
    holder = threading.Thread(
        target=lambda: pad.trigger("rt", 255, hold_ms))
    holder.start()
    time.sleep(0.35)   # 等进入瞄准状态

    # 瞄准中: 一段式转向(此时 camYaw 才实时更新, 但读数会跳, 用开环更稳)
    if abs(err) > YAW_TOL_DEG:
        rx = 32000 if err > 0 else -32000
        ms = int(max(70, min(1500, abs(err) / TURN_RATE * 1000)))
        pad.rstick(rx=rx, ry=0, ms=ms)
        time.sleep(ms / 1000.0 + 0.12)

    # 等松手(松手即丢球)
    remain = hold_ms / 1000.0 - (time.time() - start)
    if remain > 0:
        time.sleep(remain)
    holder.join()
    time.sleep(1.2)
    return True, err


def last_throw():
    """最近一次投掷记录。"""
    d = get("/api/script/throws?limit=1&window=0")
    rows = d.get("throws") or []
    return rows[0] if rows else None