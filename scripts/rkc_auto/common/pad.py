"""手柄原语 —— 只做「发什么输入」, 不含任何功能语义。

实测约定(2026-12-06, 大世界 WeGame 映射):
  stick: ly **正 = 上推 = W = 前进**; ly 负 = 后退(S 键)。左右推 = A/D 侧移。
  press("left"/"right"): 方向键 = 转向视角(走动中才生效)。
  rstick: 右摇杆 = Mouse(移光标), **不能转视角**。
  trigger("rt"): 右扳机 = LButton(左键)。

这些是设备映射事实, 不属于任何功能模块的约束。
"""

from . import post, ensure_focus



# ══ 用户活动守卫（2026-12-09）════════════════════════════════════
#
# 用户严厉指正：「你操作前不检查用户是否在操作吗？」
#
# 这是必须的礼貌，也是安全要求：
#   · 用户在手动操作时，脚本插进去会抢控制权，甚至把角色推回危险位置
#   · 本次事故：用户刚把角色从墙上弄下来，我立刻按键，又触发了剧情对话
#
# 判据: GetLastInputInfo —— 系统级「最后一次键盘/鼠标输入距今多久」。
# **不受虚拟手柄影响**（ViGEm 注入的是手柄 HID，不进键鼠消息队列）。
#
# 策略:
#   · 用户有活动（< USER_IDLE_MS）-> 默认等待，最多等 max_wait
#   · 等待超时 -> 抛 UserActive 异常，调用方干净退出，不硬抢
#   · 环境变量 ROCOM_IGNORE_USER=1 可禁用（用户明确授权无人值守时）

USER_IDLE_MS = 3000     # 键鼠静止超过 3 秒才算「用户离开」


class UserActive(Exception):
    """用户正在操作，脚本主动让出。"""


def user_idle_ms():
    """距最后一次键盘/鼠标输入的毫秒数。失败返回 -1。"""
    try:
        import ctypes
        from ctypes import wintypes

        class LASTINPUTINFO(ctypes.Structure):
            _fields_ = [("cbSize", wintypes.UINT), ("dwTime", wintypes.DWORD)]

        li = LASTINPUTINFO()
        li.cbSize = ctypes.sizeof(LASTINPUTINFO)
        if ctypes.windll.user32.GetLastInputInfo(ctypes.byref(li)):
            return int(ctypes.windll.kernel32.GetTickCount() - li.dwTime)
    except Exception:
        pass
    return -1


def user_active(threshold_ms=USER_IDLE_MS):
    """用户是否正在用键鼠。检测失败时返回 False（不阻塞）。"""
    import os
    if os.environ.get("ROCOM_IGNORE_USER") == "1":
        return False
    age = user_idle_ms()
    if age < 0:
        return False
    return age < threshold_ms


def wait_user_idle(max_wait_s=120, log=None, poll_s=0.5):
    """等用户离开键鼠。返回 True=可操作，False=超时。"""
    import time as _t
    if not user_active():
        return True
    if log:
        log("[用户活动] 正在操作，暂停等待…")
    t0 = _t.time()
    while _t.time() - t0 < max_wait_s:
        _t.sleep(poll_s)
        if not user_active():
            if log:
                log("[用户活动] 已离开（等了 %.0fs），继续" % (_t.time() - t0))
            return True
    if log:
        log("[用户活动] 等待超时 %ds，不操作" % max_wait_s)
    return False


def _guard_user(action=""):
    """所有输入前的最后一道闸。用户有活动就等，等不到就抛。"""
    import os
    if os.environ.get("ROCOM_IGNORE_USER") == "1":
        return
    if wait_user_idle(max_wait_s=120):
        return
    raise UserActive("用户持续操作，脚本主动让出")


def press(key, ms=120):
    """按一个物理键。left/right 是方向键(转向)。"""
    _guard_user("press")
    ensure_focus()
    return post("/pad/press", {"keys": key, "ms": ms})


def stick(lx=0, ly=0, ms=300, hold=False):
    """左摇杆。ly>0 上推=前进, ly<0 后退。

    hold=True 时服务端**结束不归零**，摇杆保持推到该位置。
    实测（2026-12-09）:
      hold=False 连续 5x1200ms -> 254 cm/s（每段起停，速度起不来）
      hold=True  连续 5x1200ms -> 416 cm/s（接近理论 377）
    """
    _guard_user("stick")
    ensure_focus()
    return post("/pad/stick", {"lx": int(lx), "ly": int(ly),
                               "ms": ms, "hold": bool(hold)})


def rstick(rx=0, ry=0, ms=300):
    """右摇杆(移光标)。不要用它转视角。"""
    _guard_user("rstick")
    ensure_focus()
    return post("/pad/rstick", {"rx": int(rx), "ry": int(ry), "ms": ms})


def trigger(side="rt", value=255, ms=300):
    """扳机。rt 在大世界=左键(LButton)。"""
    _guard_user("trigger")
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