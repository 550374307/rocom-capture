import sys, time, math, ctypes, ctypes.wintypes as wt

"""选球 —— common 层(设备交互能力)。

机制(源码逆向 + 实测):
  1. 球槽图标在屏幕右下, 粉色圆形(999+) = 当前球
  2. 大世界场景 left_stick=WASD(走角色), right_stick=Mouse(移光标) —— 必须用 rstick
  3. 点球槽图标 -> 打开球列表 -> 选球 -> 客户端发 0x0204 切球包
  4. 切球后服务端 selected_ball 表记录当前球种

关键坑:
  - 游戏失焦时所有手柄输入被吞, 必须先 ensure_game_focus
  - IA_BallSelectStart(E) 在野外被 outside_catch_trigger 开关禁用, 不可用
  - SetCursorPos 被游戏独占锁定, 光标只能靠 rstick 移动
"""

sys.path.insert(0, 'D:/Portable/rkc_ctl')

import cv2
import numpy as np

from . import RO, PAD, get, to180, real_heading

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()


class _Cursor(ctypes.Structure):
    _fields_ = [("x", ctypes.c_long), ("y", ctypes.c_long)]


def _get(path, timeout=8):
    import json, ssl, urllib.request
    ctx = ssl._create_unverified_context()
    try:
        return json.loads(urllib.request.urlopen(RO + path, context=ctx, timeout=timeout).read().decode())
    except Exception:
        return {}


def _pad(path, data=None, timeout=25):
    import json, urllib.request
    try:
        req = urllib.request.Request(PAD + path,
                                    data=json.dumps(data).encode() if data else None,
                                    headers={"Content-Type": "application/json"})
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read().decode())
    except Exception as e:
        return {"err": str(e)[:60]}


def game_window():
    EW = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)
    wins = []
    def cb(h, l):
        b = ctypes.create_unicode_buffer(256)
        user32.GetWindowTextW(h, b, 256)
        if b.value.strip() == "洛克王国：世界":
            r = ctypes.wintypes.RECT()
            user32.GetWindowRect(h, ctypes.byref(r))
            wins.append((h, r.left, r.top, r.right - r.left, r.bottom - r.top))
        return 1
    user32.EnumWindows(EW(cb), 0)
    return wins[0] if wins else None


def ensure_focus():
    w = game_window()
    if not w:
        return False
    user32.SetForegroundWindow(w[0])
    time.sleep(0.6)
    return True


def cursor_pos():
    p = _Cursor()
    user32.GetCursorPos(ctypes.byref(p))
    return (p.x, p.y)


def grab_screen():
    W, H = user32.GetSystemMetrics(0), user32.GetSystemMetrics(1)
    desktop = user32.GetDC(0)
    mem = gdi32.CreateCompatibleDC(desktop)
    bmp = gdi32.CreateCompatibleBitmap(desktop, W, H)
    gdi32.SelectObject(mem, bmp)
    gdi32.BitBlt(mem, 0, 0, W, H, desktop, 0, 0, 0x00CC0020)
    class BMIH(ctypes.Structure):
        _fields_ = [("biSize", ctypes.c_uint32), ("biWidth", ctypes.c_int32), ("biHeight", ctypes.c_int32),
                    ("biPlanes", ctypes.c_uint16), ("biBitCount", ctypes.c_uint16), ("biCompression", ctypes.c_uint32),
                    ("biSizeImage", ctypes.c_uint32), ("biXPelsPerMeter", ctypes.c_int32), ("biYPelsPerMeter", ctypes.c_int32),
                    ("biClrUsed", ctypes.c_uint32), ("biClrImportant", ctypes.c_uint32)]
    bmi = BMIH()
    bmi.biSize = ctypes.sizeof(BMIH)
    bmi.biWidth = W
    bmi.biHeight = -H
    bmi.biPlanes = 1
    bmi.biBitCount = 24
    buf = ctypes.create_string_buffer(W * H * 3)
    gdi32.GetDIBits(mem, bmp, 0, H, buf, ctypes.byref(bmi), 0)
    arr = np.frombuffer(buf.raw, dtype=np.uint8).reshape(H, W, 3)[:, :, ::-1].copy()
    user32.ReleaseDC(0, desktop)
    gdi32.DeleteDC(mem)
    gdi32.DeleteObject(bmp)
    return arr


def move_cursor(target, max_steps=30, tol=20):
    """右摇杆(rstick)移动光标到 target(全屏物理坐标)。"""
    for step in range(max_steps):
        c = cursor_pos()
        dx = target[0] - c[0]
        dy = target[1] - c[1]
        if math.hypot(dx, dy) < tol:
            return True, c
        # 实测: rx<0 光标左移, ry>0 光标上移; 满幅约 0.53 px/ms
        rx = -20000 if dx < -12 else (20000 if dx > 12 else 0)
        ry = 20000 if dy < -12 else (-20000 if dy > 12 else 0)
        if rx == 0 and ry == 0:
            return False, c
        ms = max(60, min(900, int(math.hypot(dx, dy) / 0.53)))
        _pad("/pad/rstick", {"rx": rx, "ry": ry, "ms": ms})
        time.sleep(0.30)
    return False, cursor_pos()


def find_slot_icon(arr=None):
    """找右下角粉色球槽图标(当前球)。返回全屏物理坐标或 None。"""
    if arr is None:
        arr = grab_screen()
    w = game_window()
    if not w:
        return None
    L, T, WW, HH = w[1], w[2], w[3], w[4]
    reg = arr[T:T + HH, L:L + WW]
    r = reg[:, :, 2]; g = reg[:, :, 1]; b = reg[:, :, 0]
    mask = ((r > 170) & (g < 140) & (b > 100) & (b < 230)).astype("uint8") * 255
    n, lab, stats, cent = cv2.connectedComponentsWithStats(mask, 8)
    best = None
    for i in range(1, n):
        x, y, ww, hh, area = stats[i]
        if area < 700 or ww < 30 or hh < 30:
            continue
        if best is None or area > best[4]:
            best = (x, y, ww, hh, area)
    if best is None:
        return None
    x, y, ww, hh, area = best
    return (L + x + ww // 2, T + y + hh // 2)