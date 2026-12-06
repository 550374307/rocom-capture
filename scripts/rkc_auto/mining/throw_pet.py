"""精灵投掷 —— mining 模块内部。

与 catch_ball 的区别(用户明确要求):
  捕捉精灵 -> 丢**球**   (catch_ball 模块)
  采矿/战斗 -> 投**精灵** (本模块)

协议层区分: 投精灵时 item_conf_id=0, gid 是精灵实例 id。
所以投掷槽必须先切到精灵(ThrowItemType=PET)。

本模块专属约束:
  THROW_HOLD_MS  长按RT进入瞄准的时长
  SLOT_TIMEOUT   投掷后确认落位的超时
"""

import math, time

from ..common import (position, get, to180, real_heading, TURN_RATE,
                     THROW_SLOT_KIND)
from ..common import pad

from . import SLOT_TIMEOUT

# ── 本模块专属常量 ──────────────────────────────
THROW_HOLD_MS = 3000

def current_slot_type():
    """当前投掷槽是什么。返回 (kind, id, name): kind in ("ball","pet",None)。

    kind=1 -> 球; kind=2 -> 精灵/其它。投精灵采集必须确认 kind 是精灵。
    """
    # 协议权威: 0x0200 的 item_conf_id, 0=精灵 >0=球
    d = get("/api/script/throws?limit=1&window=0")
    rows = d.get("throws") or []
    if rows:
        r = rows[0]
        ic = r.get("itemConfId")
        if ic is not None:
            if int(ic) > 0:
                return ("ball", int(ic), r.get("itemName") or "")
            return ("pet", r.get("gid") or 0, r.get("itemName") or "")
    # 无投掷记录时退回 selected_ball
    p = position()
    sb = p.get("selectedBall")
    kind = p.get("selectedBallKind")
    if sb:
        return (THROW_SLOT_KIND.get(kind if kind is not None else 0, "ball"), int(sb), "")
    return (None, 0, "")


def team_members():
    """编队内精灵(1-5 号)。返回 [{idx, gid, species}]。"""
    d = get("/api/pets?team=1")
    if isinstance(d, dict):
        d = d.get("pets") or d.get("team") or []
    out = []
    for p in (d or []):
        out.append({"idx": p.get("pos") or p.get("teamPos") or 0,
                    "gid": p.get("gid"),
                    "species": p.get("species") or p.get("name")})
    return out


def throw_pet_to(world_angle, hold_ms=THROW_HOLD_MS, log=print):
    """把精灵投掷到指定方位。返回 (ok, yaw_error)。"""
    p = position()
    if not p.get("x"):
        return False, None
    cur = real_heading(p.get("camYaw") or 0)
    err = to180(world_angle - cur)
    log("    投精灵: 朝向 %.0f 目标 %.0f 误差 %+.1f" % (cur, world_angle, err))
    start = time.time()
    holder = threading.Thread(
        target=lambda: pad.trigger("rt", 255, hold_ms))
    holder.start()
    time.sleep(0.35)
    if abs(err) > 6:
        rx = 32000 if err > 0 else -32000
        ms = int(max(70, min(1500, abs(err) / TURN_RATE * 1000)))
        pad.rstick(rx=rx, ry=0, ms=ms)
        time.sleep(ms / 1000.0 + 0.12)
    remain = hold_ms / 1000.0 - (time.time() - start)
    if remain > 0:
        time.sleep(remain)
    holder.join()
    time.sleep(1.0)
    return True, err