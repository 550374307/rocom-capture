"""攀爬/卡死检测 —— 2026-12-09，判据来自用户实测。

## 核心判据（用户 2026-12-09 给出，直接可靠）

> 「大世界爬墙的时候，如果有障碍物卡住，前后左右总有一个按键按了游戏角色
>   是能正常移动的。如果真的卡住，可以尝试按跳跃，观察体力是否扣减，
>   **是的话就是爬墙上了，陆地跳跃不扣体力**；
>   空中非乘骑状态人物无法按下空格跳跃；水中非乘骑也是无法跳跃。」

所以按 A 分三种结果：

```
  体力扣了 + z 不变         -> 攀爬（爬墙跳，按空格跳爬一段）
  体力不扣 + z 上升         -> 陆地跳跃（正常）
  体力不扣 + z 不变 + 无响应 -> 空中/水中非乘骑（按键被忽略）
```

## 实测验证（2026-12-09 11:36，角色挂在房檐上）

```
  按 A 前:  体力 774   z=1263   ageMs=113s(位置包停更)
  按 A 后:  体力 574   z=1263   ageMs=0s(位置包恢复)
            -200       不变      输入确实到达了游戏
```

体力精确扣 200 点，z 纹丝不动 —— **确证攀爬**。

## 与旧判据的关系

旧的 stall_state（心跳活+位置包停）**只作为前置筛选**，
因为它有歧义：玩家挂机看菜单也是这个特征。
真正的确证必须靠这个跳跃试探。

## 为什么之前的 suspect_climbing 不够

guard.suspect_climbing 用四个间接信号加权，本场景只得 2 分（「可疑」），
而且它只在 danger_monitor 调用，跑图路径完全没用。
跳跃试探是**主动取证**，不是被动猜。
"""

import time

from ..common import player_state
from ..common import pad

# 位置包停滞的前置筛选（只用来决定「要不要做跳跃试探」）
STALL_AGE_MS = 8000   # 8s 就足够判定（实测攀爬时位置包立即停更）
ALIVE_HB_MS = 5000

# 跳跃耗体力判据
CLIMB_JUMP_STAMINA = 60    # 扣超过这个值就认为是攀爬跳（实测 -200）
JUMP_PROBE_WAIT_S = 1.2

# 脱出：长按 Y (North -> 键盘 X)
KEY_UNCLIMB = "y"
UNCLIMB_HOLD_MS = 900


def probe_climb(log=None):
    """用跳跃试探判定是否在攀爬。**这会真的按 A**。

    返回 dict:
      climbing  bool    是否在攀爬
      staminaDelta int  体力变化
      zDelta    int     高度变化
      reason    str     判定依据
    """
    before = player_state()
    sc0 = before.get("staminaCur") or 0
    z0 = before.get("z") or 0

    pad.press("a", ms=130)
    time.sleep(JUMP_PROBE_WAIT_S)

    after = player_state()
    sc1 = after.get("staminaCur") or 0
    z1 = after.get("z") or 0
    ds = sc1 - sc0
    dz = z1 - z0

    if ds < -CLIMB_JUMP_STAMINA and abs(dz) < 100:
        why = "\u4f53\u529b %+d \u4e14 z %+d -> \u6500\u722c\u8df3" % (ds, dz)
        res = {"climbing": True, "staminaDelta": ds, "zDelta": dz, "reason": why}
    elif ds >= -CLIMB_JUMP_STAMINA and dz > 50:
        why = "\u4f53\u529b %+d \u4e14 z %+d -> \u9646\u5730\u8df3\u8dc3\uff08\u6b63\u5e38\uff09" % (ds, dz)
        res = {"climbing": False, "staminaDelta": ds, "zDelta": dz, "reason": why}
    elif ds >= -CLIMB_JUMP_STAMINA and abs(dz) <= 50:
        why = "\u4f53\u529b %+d \u4e14 z %+d -> \u7a7a\u4e2d/\u6c34\u4e2d\u975e\u4e58\u9a91\uff08\u8df3\u4e0d\u4e86\uff09" % (ds, dz)
        res = {"climbing": False, "staminaDelta": ds, "zDelta": dz, "reason": why}
    else:
        why = "\u4f53\u529b %+d z %+d -> \u4e0d\u786e\u5b9a" % (ds, dz)
        res = {"climbing": False, "staminaDelta": ds, "zDelta": dz, "reason": why}

    if log:
        log("  [\u63a2\u6d4b] " + why)
    res["wasStalled"] = (before.get("ageMs") or 0) > STALL_AGE_MS
    return res


def stall_state(st=None):
    """前置筛选：连接活着但位置包停了。只用于决定要不要做跳跃试探。"""
    s = st if st is not None else player_state()
    age = s.get("ageMs") or 0
    hb = s.get("heartbeatMs") or 0
    mode = s.get("moveMode") or 0
    stalled = age > STALL_AGE_MS and 0 < hb < ALIVE_HB_MS
    ev = []
    if age > STALL_AGE_MS:
        ev.append("\u4f4d\u7f6e\u5305 %ds \u672a\u66f4\u65b0" % (age / 1000))
    if 0 < hb < ALIVE_HB_MS:
        ev.append("\u5fc3\u8df3 %dms \u6b63\u5e38" % hb)
    ev.append("moveMode=%d" % mode)
    return {"stalled": stalled, "ageMs": age, "hbMs": hb,
            "moveMode": mode, "evidence": ev}


def unclimb(log=print, tries=2):
    """从攀爬脱出。长按 Y (North -> 键盘 X = 取消攀爬)。"""
    for i in range(tries):
        log("  [\u8131\u56f0] \u7b2c %d \u6b21\u957f\u6309 Y (%dms)" % (i + 1, UNCLIMB_HOLD_MS))
        pad.press(KEY_UNCLIMB, ms=UNCLIMB_HOLD_MS)
        time.sleep(1.5)
        s = player_state()
        if (s.get("ageMs") or 0) < STALL_AGE_MS:
            log("  [\u8131\u56f0] \u6210\u529f\uff0c\u4f4d\u7f6e\u5305\u6062\u590d" )
            return True, "\u4f4d\u7f6e\u5305\u6062\u590d"
    return False, "\u957f\u6309 Y \u672a\u8131\u51fa"


def observe_still(seconds=2.5, log=None):
    """连续观察：位置是否真的一动不动。

    比单看 ageMs 可靠 —— ageMs 会被心跳/别的包重置。
    记录 (x,y,z) 在 seconds 内的变化量。
    """
    import math as _m
    first = player_state()
    x0 = first.get("x") or 0
    y0 = first.get("y") or 0
    z0 = first.get("z") or 0
    n = 0
    t_end = time.time() + seconds
    while time.time() < t_end:
        time.sleep(0.4)
        player_state()
        n += 1
    last = player_state()
    x1 = last.get("x") or 0
    y1 = last.get("y") or 0
    z1 = last.get("z") or 0
    moved = _m.hypot(x1 - x0, y1 - y0)
    res = {"still": moved < 200 and abs(z1 - z0) < 100,
           "moved_cm": moved, "zDelta": z1 - z0, "samples": n}
    if log:
        log("  [观察] %.1fs 内移动 %.0fcm  z%+d  -> %s" % (
            seconds, moved, z1 - z0, "静止" if res["still"] else "在动"))
    return res

def ensure_mobile(log=print, probe_if_stalled=True):
    """确保角色能动。

    判据链（按可靠性递增）:
      1. 位置包停更 (ageMs)        -> 弱信号，可能只是挂机
      2. 连续观察位移 < 2m         -> 更强，确实不动
      3. 跳跃试探耗体力但不升高    -> 确证攀爬（用户给的判据）

    只在 2 成立时才做 3（因为 3 会真的按 A，有代价）。
    """
    st = player_state()
    age = st.get("ageMs") or 0

    # 弱信号：位置包太新，先观察
    obs = observe_still(seconds=2.5, log=log)
    if not obs["still"]:
        return True, "在移动", obs

    log("  [检查] 连续 %.1fs 未移动 (ageMs=%ds)" % (2.5, age / 1000))

    if not probe_if_stalled:
        return False, "静止但未探测", obs

    # 确证：跳跃试探
    res = probe_climb(log=log)
    if res["climbing"]:
        ok, why = unclimb(log=log)
        return ok, why, res

    return True, "静止但不是攀爬（%s）" % res["reason"], res
