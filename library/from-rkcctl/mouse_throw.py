"""鼠标注入丢球 —— 直接发真实鼠标事件，绕开虚拟手柄的转换延迟。

## 关键：必须先把光标移进游戏窗口

SendInput 的 MOUSEEVENTF_LEFTDOWN 是**在光标当前位置**按下。
若光标还在编辑器/浏览器窗口上，点出来的是别的窗口，游戏根本收不到。
实测踩坑：焦点=True 但 BEGIN 增量 0，就是因为光标不在游戏里。

## 前后粘连

右键抬起后若立刻开始下一次左键按下，两个事件粘连，游戏侧可能合并/丢弃。
序列末尾补一个短间隔（10ms）隔开。

## 用户实测的最短可行序列

    左键按下 160ms -> 左键抬起
    间隔 120ms
    右键按下 10ms -> 右键抬起
    间隔 10ms（防粘连）
"""

import ctypes
import time
from ctypes import wintypes

user32 = ctypes.WinDLL("user32", use_last_error=True)

INPUT_MOUSE = 0
MOUSEEVENTF_LEFTDOWN = 0x0002
MOUSEEVENTF_LEFTUP = 0x0004
MOUSEEVENTF_RIGHTDOWN = 0x0008
MOUSEEVENTF_RIGHTUP = 0x0010


class MOUSEINPUT(ctypes.Structure):
    _fields_ = [
        ("dx", wintypes.LONG), ("dy", wintypes.LONG),
        ("mouseData", wintypes.DWORD), ("dwFlags", wintypes.DWORD),
        ("time", wintypes.DWORD), ("dwExtraInfo", ctypes.POINTER(ctypes.c_ulong)),
    ]


class _U(ctypes.Union):
    _fields_ = [("mi", MOUSEINPUT)]


class INPUT(ctypes.Structure):
    _fields_ = [("type", wintypes.DWORD), ("u", _U)]


def _send(flags):
    inp = INPUT(type=INPUT_MOUSE, u=_U(mi=MOUSEINPUT(0, 0, 0, flags, 0, None)))
    if user32.SendInput(1, ctypes.byref(inp), ctypes.sizeof(INPUT)) != 1:
        raise RuntimeError("SendInput 失败 err=%s" % ctypes.get_last_error())


# ── 用户实测序列 ──
LEFT_HOLD_MS = 160
GAP_MS = 120
RIGHT_HOLD_MS = 10
TAIL_MS = 10          # 右键抬起后到下一发左键按下
CYCLE_MS = 320        # 160+120+10+10+缓冲
MIN_CYCLE_MS = 300

GAME_HWND = 1117048


class MouseThrower:
    def __init__(self, log=print, cycle_ms=CYCLE_MS, hwnd=GAME_HWND):
        self.log = log
        self.cycle = max(cycle_ms, MIN_CYCLE_MS)
        self.hwnd = hwnd

    # ── 窗口与光标 ──
    def focus_and_center(self):
        """置前并把光标移到客户区中心 —— 缺一不可。"""
        try:
            user32.ShowWindow(self.hwnd, 9)          # SW_RESTORE
            user32.BringWindowToTop(self.hwnd)
            user32.SetForegroundWindow(self.hwnd)
        except Exception:
            pass
        time.sleep(0.25)
        r = wintypes.RECT()
        user32.GetClientRect(self.hwnd, ctypes.byref(r))
        pt = wintypes.POINT((r.right - r.left) // 2, (r.bottom - r.top) // 2)
        user32.ClientToScreen(self.hwnd, ctypes.byref(pt))
        user32.SetCursorPos(pt.x, pt.y)
        time.sleep(0.12)
        return (user32.GetForegroundWindow() == self.hwnd, (pt.x, pt.y))

    # ── 底层 ──
    @staticmethod
    def left_down():  _send(MOUSEEVENTF_LEFTDOWN)
    @staticmethod
    def left_up():    _send(MOUSEEVENTF_LEFTUP)
    @staticmethod
    def right_down(): _send(MOUSEEVENTF_RIGHTDOWN)
    @staticmethod
    def right_up():   _send(MOUSEEVENTF_RIGHTUP)

    # ── 一发 ──
    def one(self):
        t0 = time.perf_counter()
        self.left_down()
        time.sleep(LEFT_HOLD_MS / 1000.0)
        self.left_up()
        time.sleep(GAP_MS / 1000.0)
        self.right_down()
        time.sleep(RIGHT_HOLD_MS / 1000.0)
        self.right_up()
        time.sleep(TAIL_MS / 1000.0)      # 防粘连
        return (time.perf_counter() - t0) * 1000

    def burst(self, count=8, verbose=True):
        ok, pos = self.focus_and_center()
        if verbose:
            self.log("    聚焦=%s 光标=(%d,%d)" % (ok, pos[0], pos[1]))
            self.log("    [鼠丢] %d 球 左%d -> %d -> 右%d -> %d  周期 %dms" % (
                count, LEFT_HOLD_MS, GAP_MS, RIGHT_HOLD_MS, TAIL_MS, self.cycle))
        cycles = []
        t_start = time.perf_counter()
        for i in range(count):
            if i > 0:
                target = t_start + i * self.cycle / 1000.0
                wait = target - time.perf_counter()
                if wait > 0:
                    time.sleep(wait)
            c = self.one()
            cycles.append(c)
            if verbose:
                self.log("      第%2d发 %.0fms" % (i + 1, c))
        return {"sent": count, "cycles": cycles,
                "total_ms": (time.perf_counter() - t_start) * 1000,
                "focus": ok, "cursor": pos}
