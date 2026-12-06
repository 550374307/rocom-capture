"""战斗逃跑 —— common 层。

核心事实(实测 2026-12-07):
  1. 游戏窗口是 **1942x1136 全屏上的一个窗口**, 不是全屏。
     全屏抓图会把微信/编辑器等窗口一起抓进来, 模板匹配会误命中。
     => **只抓游戏窗口 rect 内的像素**。
  2. 置顶必须用 SetForegroundWindow + BringWindowToTop, 否则其他窗口遮挡;
     **绝不按 Alt**(会让游戏卡死)。
  3. **摇杆映射按场景不同**:
       大世界:    left_stick=WASD(走角色), right_stick=Mouse(移光标)
       战斗/地图: left_stick=Mouse(移光标), right_stick=Scroll/Arrows
     逃跑确认页属战斗场景 => 移光标用 **left_stick**。
  4. 只有 battleMode==1(普通PVE) 可逃; 其它 mode 界面没有逃跑按钮。

流程:
  focus_game() -> 置顶游戏窗口
  open_dialog() -> 按 B, 轮询在**游戏窗口内**匹配「是」按钮
  move_cursor() -> left_stick 移光标到按钮
  press a -> 点击
"""

import ctypes
import ctypes.wintypes as wt
import math
import time

import cv2
import numpy as np

from . import RO, PAD, get, to180, real_heading, account
from . import battle as B

TPL_PATH = "D:/Portable/rkc_ctl/btn_is.png"
MATCH_THRESHOLD = 0.85
GAME_TITLE = "洛克王国：世界"

# 匹配区域(相对游戏窗口的比例)。
# 实测「是」按钮在窗口内 **x=0.580, y=0.822**(弹窗偏下), 故区域取 x0.42~0.80, y0.62~0.96。
REGION_X = 0.42
REGION_Y = 0.62
REGION_W = 0.38
REGION_H = 0.34

user32 = ctypes.windll.user32
gdi32 = ctypes.windll.gdi32
user32.SetProcessDPIAware()

_cached_rect = [None]


def game_rect(refresh=False):
    """游戏窗口 rect (left, top, width, height)。找不到返回 None。"""
    if _cached_rect[0] is not None and not refresh:
        return _cached_rect[0]
    EW = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)
    found = []
    def cb(h, l):
        b = ctypes.create_unicode_buffer(256)
        user32.GetWindowTextW(h, b, 256)
        if b.value.strip() == GAME_TITLE:
            r = wt.RECT()
            user32.GetWindowRect(h, ctypes.byref(r))
            found.append((h, r.left, r.top, r.right - r.left, r.bottom - r.top))
        return 1
    user32.EnumWindows(EW(cb), 0)
    if not found:
        return None
    _cached_rect[0] = found[0]
    return found[0]


def focus_game():
    """把游戏窗口置顶。**绝不按 Alt**(会让游戏卡死)。"""
    r = game_rect(refresh=True)
    if not r:
        return False
    hwnd = r[0]
    fg = user32.GetForegroundWindow()
    b = ctypes.create_unicode_buffer(256)
    user32.GetWindowTextW(fg, b, 256)
    if b.value.strip() != GAME_TITLE:
        user32.BringWindowToTop(hwnd)
        user32.SetForegroundWindow(hwnd)
        time.sleep(0.25)
    return True


def _bitblt_full():
    """全屏抓图(必须从屏幕左上角抓, 窗口坐标直抓会得到全黑)。"""
    W, H = user32.GetSystemMetrics(0), user32.GetSystemMetrics(1)
    desktop = user32.GetDC(0)
    mem = gdi32.CreateCompatibleDC(desktop)
    bmp = gdi32.CreateCompatibleBitmap(desktop, W, H)
    gdi32.SelectObject(mem, bmp)
    gdi32.BitBlt(mem, 0, 0, W, H, desktop, 0, 0, 0x00CC0020)
    class BMIH(ctypes.Structure):
        _fields_ = [("biSize", ctypes.c_uint32), ("biWidth", ctypes.c_int32),
                    ("biHeight", ctypes.c_int32), ("biPlanes", ctypes.c_uint16),
                    ("biBitCount", ctypes.c_uint16), ("biCompression", ctypes.c_uint32),
                    ("biSizeImage", ctypes.c_uint32), ("biXPelsPerMeter", ctypes.c_int32),
                    ("biYPelsPerMeter", ctypes.c_int32), ("biClrUsed", ctypes.c_uint32),
                    ("biClrImportant", ctypes.c_uint32)]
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


def grab_region():
    """抓游戏窗口内的匹配区域 -> (arr, abs_x0, abs_y0)。

    **必须全屏抓再裁剪**: 直接把窗口坐标传给 BitBlt 会得到全黑
    (实测 mean=0.0), 因为游戏是独立 GPU 合成, 不在桌面 DC 的窗口坐标上。
    """
    r = game_rect()
    if not r:
        return None, 0, 0
    _, gl, gt, gw, gh = r
    x0 = gl + int(gw * REGION_X)
    y0 = gt + int(gh * REGION_Y)
    w = int(gw * REGION_W)
    h = int(gh * REGION_H)
    full = _bitblt_full()
    if full is None or full.shape[0] <= y0 + h or full.shape[1] <= x0 + w:
        return None, 0, 0
    arr = full[y0:y0 + h, x0:x0 + w].copy()
    return arr, x0, y0

def locate_is_button(arr=None, x0=None, y0=None):
    """在游戏窗口区域内匹配「是」按钮。返回 (abs_x, abs_y, score)。"""
    if arr is None:
        arr, ax, ay = grab_region()
        if arr is None:
            return None
        x0, y0 = ax, ay
    else:
        x0 = x0 or 0
        y0 = y0 or 0
    tpl = cv2.imread(TPL_PATH)
    if tpl is None:
        return None
    th, tw = tpl.shape[:2]
    if arr.shape[0] < th or arr.shape[1] < tw:
        return None
    res = cv2.matchTemplate(arr, tpl, cv2.TM_CCOEFF_NORMED)
    mn, mx, mnl, mxl = cv2.minMaxLoc(res)
    if mx < MATCH_THRESHOLD:
        return None
    return (mxl[0] + tw // 2 + x0, mxl[1] + th // 2 + y0, mx)

class _Cursor(ctypes.Structure):
    _fields_ = [("x", ctypes.c_long), ("y", ctypes.c_long)]


def cursor_pos():
    p = _Cursor()
    user32.GetCursorPos(ctypes.byref(p))
    return (p.x, p.y)


def in_battle():
    """是否在战斗中(抓包+图像双源交叉, 见 common/battle.py)。"""
    return B.in_battle()


def can_flee():
    """当前战斗是否可逃。PVE(battleMode==1) 可逃; PVP/特殊玩法不可逃。"""
    return bool(B.packet_state().get("canFlee"))


def _pad(path, data=None, t=20):
    import json
    import urllib.request
    try:
        req = urllib.request.Request(
            PAD + path,
            data=json.dumps(data).encode() if data else None,
            headers={"Content-Type": "application/json"})
        return json.loads(urllib.request.urlopen(req, timeout=t).read().decode())
    except Exception as e:
        return {"err": str(e)[:60]}


def move_cursor(target, max_steps=10, tol=28):
    """把光标移到 target(屏幕绝对坐标)。

    实测标定(2026-12-07, 战斗/纯鼠标场景 left_stick=Mouse, 300ms 采样):

    | 幅值 | lx 速度 | ly 速度 |
    |---|---|---|
    | 10000 | 0(死区) | 0(死区) |
    | 18000 | 0.43 px/ms | 0.41 px/ms |
    | 24000 | 0.86 px/ms | 0.97 px/ms |
    | **30000** | **1.60 px/ms** | **1.59 px/ms** |
    | 32767 | 1.95 px/ms | 撞边界不可用于长距 |

    因此用幅值 **30000**、速度 **1.6 px/ms**。
    符号: lx>0 向右; **ly>0 向上**(屏幕 y 减小), 即 ly 与屏幕 y 相反。
    """
    AMP = 30000
    SPD = 1.6          # px/ms @ AMP
    for _ in range(max_steps):
        c = cursor_pos()
        dx = target[0] - c[0]
        dy = target[1] - c[1]
        dist = math.hypot(dx, dy)
        if dist < tol:
            return True, c
        # 分轴独立: 各自按剩余距离算时长, 取大者作为本次推杆时长
        lx = -AMP if dx < -8 else (AMP if dx > 8 else 0)
        ly = AMP if dy < -8 else (-AMP if dy > 8 else 0)
        if lx == 0 and ly == 0:
            return False, c
        ms_x = abs(dx) / SPD if lx else 0
        ms_y = abs(dy) / SPD if ly else 0
        # 用 0.9 系数避免过冲, 封顶 700ms
        ms = int(max(40, min(700, max(ms_x, ms_y) * 0.9)))
        _pad("/pad/stick", {"lx": lx, "ly": ly, "ms": ms})
        time.sleep(ms / 1000.0 + 0.06)
    return False, cursor_pos()

def open_dialog(max_wait=1.0, poll=0.15):
    """按 B 打开逃跑确认页, 在游戏窗口内轮询匹配「是」按钮。"""
    _pad("/pad/press", {"keys": "b", "ms": 250})
    time.sleep(0.15)
    t0 = time.time()
    while True:
        hit = locate_is_button()
        if hit:
            return hit
        if time.time() - t0 >= max_wait:
            return None
        time.sleep(poll)


def button_hint():
    """「是」按钮的**预估**屏幕坐标(不抓图)。

    实测位置固定: 窗口内 x=0.580, y=0.822。
    弹窗前先用它把光标预置到位, 弹窗后只需微调, 省掉长距离移动。
    """
    r = game_rect()
    if not r:
        return None
    _, gl, gt, gw, gh = r
    return (gl + int(gw * 0.580), gt + int(gh * 0.822))


def flee_once():
    """执行一次逃跑。返回 True=成功。

    时序优化(实测 4.5s -> 目标更低):
      错误做法: 先移光标(3s) -> 再按B(0.5s) -> 再微调
      本实现: **立即按B**, 弹窗渲染(约0.3s)期间同时把光标往预置位推,
              然后抓图精确微调 -> 点击。
      按钮位置固定(x=0.580,y=0.822), 预置位误差仅 1px, 微调量很小。
    """
    if not in_battle():
        return True
    if not can_flee():
        return False
    if not focus_game():
        return False

    # 1) 先按 B(不等), 同时算出预置位
    _pad("/pad/press", {"keys": "b", "ms": 200})
    hint = button_hint()

    # 2) 弹窗渲染期间把光标推到预置位(小步, 不求精确)
    if hint:
        move_cursor(hint, max_steps=2, tol=45)

    # 3) 抓图精确定位(此时弹窗已出), 微调后点击
    hit = locate_is_button()
    if not hit:
        # 弹窗可能还没完全渲染, 再轮询一轮
        time.sleep(0.12)
        hit = locate_is_button()
    if not hit:
        return False
    move_cursor((hit[0], hit[1]), max_steps=2, tol=28)
    _pad("/pad/press", {"keys": "a", "ms": 200})

    # 4) 等战斗结束(只查抓包 0.015s)
    t0 = time.time()
    while time.time() - t0 < 2.0:
        time.sleep(0.05)
        if not B.in_battle_fast():
            return True
    return False

def flee(max_rounds=2):
    """退出战斗。不可逃的战斗直接返回 False。"""
    if not in_battle():
        return True
    if not can_flee():
        return False
    for _ in range(max_rounds):
        if not in_battle():
            return True
        if flee_once():
            return True
    return not in_battle()