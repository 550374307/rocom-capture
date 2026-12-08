"""AutoPY 适配层 —— 复用 F:/AutoPY 的高性能实现，缺失时优雅降级。

背景（2026-12-08 实测）:
  F:/AutoPY/smartpy 是用户之前写的工具包，正好覆盖我们的三个热点:
    fastgrab.Stream  : 取帧 0.0006ms（我现在的 shots.grab_window 是 16-70ms）
    alphamatch       : 0.5x 降采样 11ms（裸 cv2 全分辨率 34ms）
    framebuf         : 异步落盘（我现在是同步 cv2.imwrite 2.76ms/张）

  但 AutoPY 不在 D:/Portable/rkc_ctl 里，不能硬依赖。
  所以这里做**软适配**: 导入成功就用，失败就退回原实现。

关键前提（踩过的坑）:
  dpi 必须在**任何 GDI/窗口调用之前**设置成 per-monitor-v2，
  否则 GetSystemMetrics 返回虚拟化坐标（3840x2160 报成 1920x1080），
  所有窗口坐标/触摸坐标都要手动 ×2 补偿。
"""

import os
import sys

_AUTOPY = "F:/AutoPY"
_ready = None          # None=未试, True=可用, False=不可用
_mods = {}


def _try_import():
    """尝试导入 AutoPY。只试一次，结果缓存。"""
    global _ready
    if _ready is not None:
        return _ready
    _ready = False
    if not os.path.isdir(_AUTOPY):
        return False
    if _AUTOPY not in sys.path:
        sys.path.insert(0, _AUTOPY)
    try:
        from smartpy import dpi, fastgrab, alphamatch, framebuf  # noqa: F401
        _mods["dpi"] = dpi
        _mods["fastgrab"] = fastgrab
        _mods["alphamatch"] = alphamatch
        _mods["framebuf"] = framebuf
        _ready = True
    except Exception:
        _ready = False
    return _ready


def available():
    """AutoPY 是否可用。"""
    return _try_import()


def mod(name):
    """取子模块，不可用返回 None。"""
    return _mods.get(name) if _try_import() else None


def ensure_dpi():
    """尽早设置 DPI 感知（per-monitor-v2）。必须在任何 GDI 调用之前。

    返回真实模式字符串，失败返回 ""。
    """
    if not _try_import():
        # 降级: 用 ctypes 直接试v2, 再退回 v1
        import ctypes
        try:
            ok = ctypes.windll.user32.SetProcessDpiAwarenessContext(
                ctypes.c_void_p(-4))
            if ok:
                return "per-monitor-v2"
        except Exception:
            pass
        try:
            ctypes.windll.user32.SetProcessDPIAware()
            return "system"
        except Exception:
            return ""
    try:
        return _mods["dpi"].ensure()
    except Exception:
        return ""


def real_screen_size():
    """真实屏幕尺寸（DPI 正确时）。"""
    d = mod("dpi")
    if d is not None:
        try:
            return d.screen_size()
        except Exception:
            pass
    import ctypes
    u = ctypes.windll.user32
    return (u.GetSystemMetrics(0), u.GetSystemMetrics(1))


def find_game_window(title="洛克王国：世界", class_name=None):
    """找游戏窗口。优先用 dpi.find_window（DPI 正确时坐标就是真实值）。"""
    d = mod("dpi")
    if d is not None:
        try:
            if class_name:
                h = d.find_window(class_name=class_name)
                if h:
                    return h
            return d.find_window(title=title)
        except Exception:
            pass
    # 降级: 手工枚举
    import ctypes
    import ctypes.wintypes as wt
    u = ctypes.windll.user32
    EW = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)
    out = []

    def cb(h, _l):
        b = ctypes.create_unicode_buffer(256)
        u.GetWindowTextW(h, b, 256)
        if b.value.strip() == title:
            out.append(h)
        return 1
    u.EnumWindows(EW(cb), 0)
    return out[0] if out else 0


def open_stream(hwnd):
    """打开流式抓帧（AutoPY 可用时）。返回 Stream 或 None。

    用法:
        st = open_stream(hwnd)
        if st:
            with st:
                frame, geo, age = st.latest(max_age_ms=300)
        else:
            frame = rkc_auto.nav.shots.grab_window()   # 降级
    """
    fg = mod("fastgrab")
    if fg is None or not hwnd:
        return None
    try:
        return fg.Stream(hwnd)
    except Exception:
        return None


def grab_once(hwnd=0):
    """一次抓图（AutoPY 可用时走 fastgrab，否则降级）。"""
    fg = mod("fastgrab")
    if fg is not None and hwnd:
        try:
            return fg.grab_once(hwnd)
        except Exception:
            pass
    from .nav import shots
    return shots.grab_window()


def scale_for_match():
    """模板匹配推荐降采样倍率。0.5 = 快 3 倍且精度够（实测 0.922 分命中）。"""
    return 0.5 if available() else 1.0


def make_framebuf(max_frames=40, width=480, quality=70):
    """环形帧缓冲（异步落盘）。不可用返回 None。"""
    fb = mod("framebuf")
    if fb is None:
        return None
    try:
        return fb.FrameBuffer(max_frames=max_frames, width=width,
                              height=0, quality=quality)
    except Exception:
        return None


def status():
    """适配层状态，便于诊断。"""
    ok = available()
    return {
        "available": ok,
        "path": _AUTOPY if os.path.isdir(_AUTOPY) else None,
        "modules": sorted(_mods.keys()),
        "dpiMode": (mod("dpi").mode() if mod("dpi") else None),
        "screen": real_screen_size(),
    }