"""手柄原语 —— 只做「发什么输入」, 不含任何功能语义。

实测约定(2026-12-06, 大世界 WeGame 映射):
  stick: ly **正 = 上推 = W = 前进**; ly 负 = 后退(S 键)。左右推 = A/D 侧移。
  press("left"/"right"): 方向键 = 转向视角(走动中才生效)。
  rstick: 右摇杆 = Mouse(移光标), **不能转视角**。
  trigger("rt"): 右扳机 = LButton(左键)。

这些是设备映射事实, 不属于任何功能模块的约束。
"""

from . import post, ensure_focus


def press(key, ms=120):
    """按一个物理键。left/right 是方向键(转向)。"""
    ensure_focus()
    return post("/pad/press", {"keys": key, "ms": ms})


def stick(lx=0, ly=0, ms=300):
    """左摇杆。ly>0 上推=前进, ly<0 后退。"""
    ensure_focus()
    return post("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": ms})


def rstick(rx=0, ry=0, ms=300):
    """右摇杆(移光标)。不要用它转视角。"""
    ensure_focus()
    return post("/pad/rstick", {"rx": int(rx), "ry": int(ry), "ms": ms})


def trigger(side="rt", value=255, ms=300):
    """扳机。rt 在大世界=左键(LButton)。"""
    ensure_focus()
    return post("/pad/trigger", {"side": side, "value": value, "ms": ms})


def neutral():
    return post("/pad/neutral", {})


def state():
    import json, urllib.request
    from . import PAD
    try:
        return json.loads(urllib.request.urlopen(PAD + "/pad/state", timeout=5).read().decode())
    except Exception as e:
        return {"err": str(e)[:60]}