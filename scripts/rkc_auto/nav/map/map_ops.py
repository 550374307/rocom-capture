"""地图操作封装：摇杆/触摸/缩放/平移 的可复用方法类。

设计目标：
  调用方只说「我要把目标 uv 移到屏幕某处」，不用关心推杆时长。
  底层靠量化表（runtime/pan_full_calib.json）换算。

量化表结构（calib_full.py 产出）：
  [{rx, ry, T, S_before, S_after, dux, duy, px_x, px_y, px_dist, uv_dist, ...}]

已知常量（实测 2026-12-05）：
  最小档 S = 2500 px/uv
  对角推 8000ms 到极限 -> uc=0.381486 vc=0.787971（西南）
  单轴速率 ~0.242 px/ms（S=2500 时）
  方向：rx>0 视口向东(u+)，ry>0 视口向北(v-)
"""
import sys
import ctypes
import ctypes.wintypes as wt
import json
import math
import itertools
import os
import time
import urllib.request

import numpy as np
from PIL import Image

try:
    from .map_calib import ncc_fft
except Exception:
    import sys as _s
    _s.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    from .map_calib import ncc_fft

try:
    ctypes.windll.user32.SetProcessDpiAwarenessContext(ctypes.c_void_p(-4))
except Exception:
    pass

if sys.platform == "win32":
    U = ctypes.windll.user32
    G32 = ctypes.windll.gdi32
else:
    # 非 Windows 平台: 地图操作需要 GDI 截图, 没有等价实现。
    # 保留模块可导入(供坐标换算等纯算法使用), 但截图功能不可用。
    U = None
    G32 = None

PAD = "http://127.0.0.1:8765"
TOUCH = "http://127.0.0.1:8790"
HERE = os.path.dirname(os.path.abspath(__file__))
# runtime/ 在仓库根（rkc_ctl/runtime），本文件位于
# rkc_ctl/rkc_auto/nav/map/，所以向上 3 层才是 rkc_auto 的父目录。
# 【2026-12-09 修】原来只上一层的 dirname(HERE) 落在 rkc_auto/nav/，
# 导致 base_10003.png 找不到（指向 nav/map/runtime 或 nav/runtime）。
_root = HERE
for _ in range(3):
    _root = os.path.dirname(_root)
RUNTIME = os.path.join(_root, "runtime")
if not os.path.isdir(RUNTIME):
    RUNTIME = os.path.join(HERE, "runtime")

# ── 实测常量（2026-12-05 决定性实验确认）───────────
S_MIN = 2500.0                    # 最小档 px/uv
S_MAX = 13395.0                   # 最大档 px/uv
UC_SW = 0.381486                  # 推西南极限后的视口中心 u
VC_SW = 0.787971                  # 推西南极限后的视口中心 v
PAN_UV_PER_S = 0.0960             # 平移速率：uv/秒，与缩放档位无关（关键结论）
PAN_UV_PER_MS = PAN_UV_PER_S / 1000.0
PAN_PX_PER_MS = PAN_UV_PER_S * S_MIN / 1000.0   # = 0.2400（仅 S=2500 时成立）
FULL_PUSH_MS = 8000               # 最小档推满对角线所需（实测足够）
JOY_DEADZONE = 21000              # 摇杆死区（< 此值无位移，超过即全速）
JOY_FULL = 32767
CLIENT_W, CLIENT_H = 1920, 1080
CX, CY = 960.0, 540.0

# 视口在最小档下可移动的 uv 跨度（决定推满需要多久）
SPAN_U_MIN = 1.0 - CLIENT_W / S_MIN     # 0.232
SPAN_V_MIN = 1.0 - CLIENT_H / S_MIN     # 0.568


class GameWindow:
    """游戏窗口：查找、补焦、截图。"""

    def __init__(self, keyword="洛克王国"):
        self.keyword = keyword
        self.hwnd = 0
        self.ox = 0
        self.oy = 0
        self.cw = CLIENT_W
        self.ch = CLIENT_H
        self.refresh()

    def _title(self, h):
        n = U.GetWindowTextLengthW(h)
        b = ctypes.create_unicode_buffer(n + 1)
        U.GetWindowTextW(h, b, n + 1)
        return b.value

    def refresh(self):
        found = []

        @ctypes.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
        def cb(h, lp):
            if U.IsWindowVisible(h):
                t = self._title(h)
                if self.keyword in t and "抓包" not in t and "助手" not in t:
                    found.append(h)
            return True

        U.EnumWindows(cb, 0)
        self.hwnd = found[0] if found else 0
        if self.hwnd:
            cr = wt.RECT()
            U.GetClientRect(self.hwnd, ctypes.byref(cr))
            pt = wt.POINT(0, 0)
            U.ClientToScreen(self.hwnd, ctypes.byref(pt))
            self.ox, self.oy = pt.x, pt.y
            self.cw, self.ch = cr.right, cr.bottom
        return self.hwnd

    def to_screen(self, cx, cy):
        """客户区坐标 -> 屏幕坐标。"""
        return self.ox + int(cx), self.oy + int(cy)

    SWP = 0x0003 | 0x0040

    def focus(self, tries=4, move_mouse=True):
        """把焦点与鼠标都切到游戏客户区。

        YG 指正（2026-12-05）：以前只 SetForegroundWindow 不验证、不挪鼠标，
        导致推杆/扳机/滚轮/点击全部作用到别的窗口上。
        现在：还原最小化 -> 抢前台 -> 回读确认 -> 鼠标移入客户区。
        """
        if not self.hwnd:
            return False
        # 最小化先恢复
        try:
            if U.IsIconic(self.hwnd):
                U.ShowWindow(self.hwnd, 9)   # SW_RESTORE
                time.sleep(0.35)
        except Exception:
            pass
        for _ in range(tries):
            if U.GetForegroundWindow() == self.hwnd:
                return True
            fg = U.GetForegroundWindow()
            ft = U.GetWindowThreadProcessId(fg, None)
            tt = U.GetWindowThreadProcessId(self.hwnd, None)
            cur = ctypes.windll.kernel32.GetCurrentThreadId()
            att = []
            for o in (ft, tt):
                if o and o != cur and U.AttachThreadInput(cur, o, True):
                    att.append(o)
            try:
                U.SetWindowPos(self.hwnd, -1, 0, 0, 0, 0, self.SWP)
                U.SetWindowPos(self.hwnd, -2, 0, 0, 0, 0, self.SWP)
                U.BringWindowToTop(self.hwnd)
                U.SetForegroundWindow(self.hwnd)
                U.SetActiveWindow(self.hwnd)
                U.SetFocus(self.hwnd)
            finally:
                for o in att:
                    U.AttachThreadInput(cur, o, False)
            time.sleep(0.1)
            if U.GetForegroundWindow() == self.hwnd:
                return True
            # 2026-12-08 移除: 原按 Alt(keybd_event 0x12) 抢焦点,
            # 会把游戏最小化。用户明确反馈"会一直导致洛克王国最小化"。
            # 改为仅重试 SetForegroundWindow, 不用修饰键。
        ok = (U.GetForegroundWindow() == self.hwnd)
        # 鼠标移入客户区中心（滚轮/点击/悬停都需要）
        if ok and move_mouse:
            try:
                cr = wt.RECT()
                U.GetClientRect(self.hwnd, ctypes.byref(cr))
                pt = wt.POINT(cr.right // 2, cr.bottom // 2)
                U.ClientToScreen(self.hwnd, ctypes.byref(pt))
                U.SetCursorPos(pt.x, pt.y)
                time.sleep(0.04)
                # 重取客户区原点（窗口可能被移动过）
                p0 = wt.POINT(0, 0)
                U.ClientToScreen(self.hwnd, ctypes.byref(p0))
                self.ox, self.oy = p0.x, p0.y
                self.cw, self.ch = cr.right, cr.bottom
            except Exception:
                pass
        return ok

    def grab(self, save=None):
        """截客户区，返回 PIL.Image。"""
        import numpy as np
        from PIL import Image
        w, h = self.cw, self.ch
        hdc = U.GetDC(None)
        mdc = G32.CreateCompatibleDC(hdc)
        bmp = G32.CreateCompatibleBitmap(hdc, w, h)
        G32.SelectObject(mdc, bmp)
        G32.BitBlt(mdc, 0, 0, w, h, hdc, self.ox, self.oy, 0x00CC0020)

        class BMI(ctypes.Structure):
            _fields_ = [("biSize", wt.DWORD), ("biWidth", ctypes.c_long),
                        ("biHeight", ctypes.c_long), ("biPlanes", wt.WORD),
                        ("biBitCount", wt.WORD), ("biCompression", wt.DWORD),
                        ("biSizeImage", wt.DWORD), ("biXPelsPerMeter", ctypes.c_long),
                        ("biYPelsPerMeter", ctypes.c_long), ("biClrUsed", wt.DWORD),
                        ("biClrImportant", wt.DWORD)]

        bi = BMI()
        bi.biSize = ctypes.sizeof(BMI)
        bi.biWidth = w
        bi.biHeight = -h
        bi.biPlanes = 1
        bi.biBitCount = 32
        bi.biCompression = 0
        buf = ctypes.create_string_buffer(w * h * 4)
        G32.GetDIBits(mdc, bmp, 0, h, buf, ctypes.byref(bi), 0)
        raw = buf.raw
        G32.DeleteObject(bmp)
        G32.DeleteDC(mdc)
        U.ReleaseDC(None, hdc)
        img = Image.frombuffer("RGBA", (w, h), raw, "raw", "BGRA", 0, 1).convert("RGB")
        if save:
            img.save(save)
        return img


def _post(base, path, payload, timeout=180):
    d = json.dumps(payload).encode()
    req = urllib.request.Request(base + path, data=d,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read())
    except Exception as e:
        return {"ok": False, "err": str(e)[:80]}


def _get(url, timeout=10):
    try:
        return json.loads(urllib.request.urlopen(url, timeout=timeout).read())
    except Exception:
        return {}


class Pad:
    """虚拟手柄。"""

    @staticmethod
    def press(keys, ms=180):
        return _post(PAD, "/pad/press", {"keys": keys, "ms": ms})

    @staticmethod
    def stick(lx=0, ly=0, ms=500):
        return _post(PAD, "/pad/stick", {"lx": lx, "ly": ly, "ms": ms})

    @staticmethod
    def rstick(rx=0, ry=0, ms=500):
        return _post(PAD, "/pad/rstick", {"rx": rx, "ry": ry, "ms": ms})

    @staticmethod
    def trigger(side="rt", value=255, ms=500):
        return _post(PAD, "/pad/trigger", {"side": side, "value": value, "ms": ms})

    @staticmethod
    def neutral():
        return _post(PAD, "/pad/neutral", {})

    @staticmethod
    def scene(tries=3, timeout=8):
        """场景识别（带重试：单次识别约 0.6s，偶发超时）。"""
        for _ in range(tries):
            d = _get(PAD + "/scene", timeout)
            s = d.get("scene")
            if s:
                return s
            time.sleep(0.25)
        return None


class Touch:
    """触摸注入（必须走管理员 worker）。"""

    def __init__(self):
        self.ready = bool(_get(TOUCH + "/health", 6).get("ok"))

    @staticmethod
    def tap(x, y, hold=60):
        return _post(TOUCH, "/tap", {"x": int(x), "y": int(y), "hold": hold})

    @staticmethod
    def drag(x1, y1, x2, y2, hold_ms=180, steps=20, step_ms=20):
        return _post(TOUCH, "/drag", {"x1": int(x1), "y1": int(y1),
                                      "x2": int(x2), "y2": int(y2),
                                      "hold_ms": hold_ms, "steps": steps,
                                      "step_ms": step_ms})

    @staticmethod
    def pinch(cx, cy, d1, d2, steps=16, step_ms=25):
        return _post(TOUCH, "/pinch", {"cx": int(cx), "cy": int(cy),
                                       "d1": d1, "d2": d2,
                                       "steps": steps, "step_ms": step_ms})


class PanTable:
    """推杆量化表：时长 <-> 位移。

    真实数据从 runtime/pan_full_calib.json 读；没有则用内置常量。
    """

    CACHE = os.path.join(RUNTIME, "pan_full_calib.json")

    def __init__(self):
        self.rows = []
        self.reload()

    def reload(self):
        if os.path.exists(self.CACHE):
            try:
                self.rows = json.load(open(self.CACHE, encoding="utf-8"))
            except Exception:
                self.rows = []
        return len(self.rows)

    def fit_rate(self, s=2500.0):
        """对同一 S 的数据做线性拟合，返回 px/ms。"""
        pts = [r for r in self.rows
               if abs(r.get("S_after", s) - s) < 60 and r.get("px_dist")]
        if len(pts) < 3:
            return PAN_PX_PER_MS
        # 过原点最小二乘: rate = sum(T*px) / sum(T*T)
        num = sum(r["T"] * r["px_dist"] for r in pts)
        den = sum(r["T"] * r["T"] for r in pts)
        return num / den if den else PAN_PX_PER_MS

    def ms_for_px(self, px, s=2500.0):
        """要把内容移动 px 像素，需要推多少毫秒。

        px/ms = PAN_UV_PER_S * s / 1000，随缩放档位线性变化（世界速度恒定）。
        若量化表有该 S 的实测数据，优先用拟合值。
        """
        rate = self.fit_rate(s)
        return int(round(abs(px) / rate)) if rate else 0

    def ms_for_uv(self, duv, s=2500.0):
        """要把视口移动 duv（uv 单位），需要推多少毫秒。

        不依赖档位：ms = duv / PAN_UV_PER_MS
        """
        return int(round(abs(duv) / PAN_UV_PER_MS))

    def px_per_ms(self, s):
        """给定档位的 px/ms（世界速度恒定模型）。"""
        return PAN_UV_PER_S * s / 1000.0

    def ms_for_span(self, s, axis="v"):
        """在给定档位下推满一个轴需要多久（用于归零）。"""
        span = (1.0 - CLIENT_H / s) if axis == "v" else (1.0 - CLIENT_W / s)
        return int(round(span / PAN_UV_PER_MS))


class MapOps:
    """地图操作高层封装。"""

    def __init__(self, win=None, table=None):
        self.win = win or GameWindow()
        self.table = table or PanTable()
        self.touch = Touch()

    # ── 基础 ───────────────────────────────
    def open_map(self, wait=1.0):
        if Pad.scene() == "地图":
            return True
        self.win.focus()
        Pad.press("start", 120)
        Pad.neutral()
        time.sleep(wait)
        if Pad.scene() == "地图":
            return True
        for _ in range(3):
            time.sleep(0.5)
            if Pad.scene() == "地图":
                return True
        return Pad.scene() == "地图"

    def close_map(self):
        Pad.press("b", 600)
        Pad.neutral()
        time.sleep(0.8)

    # ── 缩放 ───────────────────────────────
    def zoom_min(self, ms=5000):
        """缩到最小档。极限有自然保护，给猛料安全。"""
        self.win.focus()
        Pad.trigger("rt", 255, ms)
        Pad.neutral()
        time.sleep(0.6)

    def zoom_max(self, ms=5000):
        self.win.focus()
        Pad.trigger("lt", 255, ms)
        Pad.neutral()
        time.sleep(0.6)

    # ── 平移 ───────────────────────────────
    def pan_ms(self, rx, ry, ms):
        self.win.focus()
        Pad.rstick(rx, ry, ms)
        Pad.neutral()
        time.sleep(0.45)

    def home_sw(self, ms=FULL_PUSH_MS):
        """推到西南极限（视口 = UC_SW, VC_SW）。"""
        self.pan_ms(-32767, -32767, ms)
        time.sleep(0.4)

    def pan_content(self, dpx, dpy, s=2500.0):
        """让地图内容移动 (dpx, dpy) 像素。

        方向映射（实测）：
          rx>0 -> 内容左移，视口东移 -> dpx<0 时推 rx>0
          ry>0 -> 内容上移，视口北移 -> dpy<0 时推 ry>0
        所以 rx 与 dpx 反号，ry 与 dpy 反号。
        """
        rx = -32767 if dpx > 0 else (32767 if dpx < 0 else 0)
        ry = -32767 if dpy > 0 else (32767 if dpy < 0 else 0)
        ms = self.table.ms_for_px(max(abs(dpx), abs(dpy)), s)
        if ms <= 0:
            return
        self.pan_ms(rx, ry, ms)

    # ── 触摸 ───────────────────────────────
    def tap(self, cx, cy, hold=60):
        sx, sy = self.win.to_screen(cx, cy)
        return self.touch.tap(sx, sy, hold)


class MapCalib:
    """视口标定（最终版，实测 4.82s / 1.5px 精度）。

    策略（每条都有实测依据）：
      粗阶段：0.055 间距全图撒块，只跳过「整块都在迷雾」的无信息块
              - 密度不能低于 0.055：0.105 时共识簇只剩 3 块
              - 不能用「块中心在开放区」筛：开放区仅占 23.4% 且集中，
                筛选造成偏置，结果稳定地错 0.12 uv
              - 「整块在迷雾」可以筛：那里无地形纹理，NCC 必然虚假，
                跳过不引入偏置。实测跳过 71%（229/324）
      精阶段：局部窗口（预期位置 ±45px）加密到 0.03 间距
              - 全图精修要 21s，局部只要 0.17s

    FullMask 语义（实测交叉验证 186 万像素）：
      0  -> 开放区
      76 -> 迷雾区
    """

    MIN_STD = 5.0
    OPEN_VAL = 0

    def __init__(self, base_path=None, mask_path=None):
        self.base = Image.open(base_path or (RUNTIME + "/base_10003.png")).convert("L")
        self.bw, self.bh = self.base.size
        mp = mask_path or (RUNTIME + "/areamask/FullMask.png")
        if os.path.exists(mp):
            self.arr = np.asarray(Image.open(mp).convert("L"), dtype=np.uint8)
            self.mask_n = self.arr.shape[0]
        else:
            self.arr = None
            self.mask_n = 0
        self._cache = {}

    # ── FullMask 判据 ──────────────────────
    def is_open(self, u, v):
        if self.arr is None or not (0.0 <= u < 1.0 and 0.0 <= v < 1.0):
            return False
        return self.arr[int(v * self.mask_n), int(u * self.mask_n)] == self.OPEN_VAL

    def block_all_fog(self, u, v, ruv):
        """整块都在迷雾 -> 无信息，可跳过。不引入分布偏置。"""
        if self.arr is None:
            return False
        for (a, b) in ((u - ruv, v - ruv), (u + ruv, v - ruv),
                       (u - ruv, v + ruv), (u + ruv, v + ruv), (u, v)):
            if not (0.0 <= a < 1.0 and 0.0 <= b < 1.0):
                return False
            if self.arr[int(b * self.mask_n), int(a * self.mask_n)] == self.OPEN_VAL:
                return False
        return True

    def open_frac_of_view(self, uc, vc, s):
        if self.arr is None:
            return 1.0
        vu, vv = CLIENT_W / s, CLIENT_H / s
        u0, u1 = max(0.0, uc - vu / 2), min(1.0, uc + vu / 2)
        v0, v1 = max(0.0, vc - vv / 2), min(1.0, vc + vv / 2)
        if u1 <= u0 or v1 <= v0:
            return 0.0
        n = self.mask_n
        j0, j1 = int(u0 * n), min(max(int(u1 * n), int(u0 * n) + 1), n)
        i0, i1 = int(v0 * n), min(max(int(v1 * n), int(v0 * n) + 1), n)
        sub = self.arr[i0:i1, j0:j1]
        return float((sub == self.OPEN_VAL).mean()) if sub.size else 0.0

    # ── 模板 ───────────────────────────────
    def _tpl(self, s, pu, pv, ruv):
        key = (s, round(pu, 4), round(pv, 4), ruv)
        c = self._cache.get(key)
        if c is not None:
            return c
        x0 = int(max(0, (pu - ruv) * self.bw))
        x1 = int(min(self.bw, (pu + ruv) * self.bw))
        y0 = int(max(0, (pv - ruv) * self.bh))
        y1 = int(min(self.bh, (pv + ruv) * self.bh))
        if x1 - x0 < 10 or y1 - y0 < 10:
            self._cache[key] = False
            return False
        crop = self.base.crop((x0, y0, x1, y1))
        if np.asarray(crop, dtype=np.float64).std() < self.MIN_STD:
            self._cache[key] = False
            return False
        tw = int(round((x1 - x0) * s / float(self.bw)))
        th = int(round((y1 - y0) * s / float(self.bh)))
        if tw < 8 or th < 8:
            self._cache[key] = False
            return False
        tpl = np.asarray(crop.resize((tw, th), Image.BILINEAR), dtype=np.float64)
        self._cache[key] = (tpl, tw, th)
        return self._cache[key]

    def _m_full(self, sg, s, pu, pv, ruv):
        r = self._tpl(s, pu, pv, ruv)
        if not r:
            return None
        tpl, tw, th = r
        if tw >= sg.shape[1] or th >= sg.shape[0]:
            return None
        m = ncc_fft(sg, tpl)
        if m is None:
            return None
        i = int(np.argmax(m))
        py, px = divmod(i, m.shape[1])
        return {"ncc": float(m[py, px]),
                "A": (px + tw / 2.0) - s * pu, "B": (py + th / 2.0) - s * pv}

    def _m_local(self, sg, s, pu, pv, ruv, a0, b0, win=45):
        r = self._tpl(s, pu, pv, ruv)
        if not r:
            return None
        tpl, tw, th = r
        sh, sw = sg.shape
        ecx, ecy = a0 + s * pu, b0 + s * pv
        x0 = int(max(0, ecx - tw / 2.0 - win))
        y0 = int(max(0, ecy - th / 2.0 - win))
        x1 = int(min(sw, ecx + tw / 2.0 + win))
        y1 = int(min(sh, ecy + th / 2.0 + win))
        if x1 - x0 < tw + 4 or y1 - y0 < th + 4:
            return None
        m = ncc_fft(sg[y0:y1, x0:x1], tpl)
        if m is None:
            return None
        i = int(np.argmax(m))
        py, px = divmod(i, m.shape[1])
        return {"ncc": float(m[py, px]),
                "A": (x0 + px + tw / 2.0) - s * pu,
                "B": (y0 + py + th / 2.0) - s * pv}

    @staticmethod
    def _ransac(hits, tol=12, min_inl=4):
        n = len(hits)
        if n < min_inl:
            return None
        best = None
        for i, j in itertools.combinations(range(n), 2):
            a0 = (hits[i]["A"] + hits[j]["A"]) / 2.0
            b0 = (hits[i]["B"] + hits[j]["B"]) / 2.0
            inl = [k for k in range(n)
                   if abs(hits[k]["A"] - a0) < tol and abs(hits[k]["B"] - b0) < tol]
            if best is None or len(inl) > len(best):
                best = inl
        if not best or len(best) < min_inl:
            return None
        w = np.array([max(hits[k]["ncc"] - 0.4, 0.05) for k in best], dtype=np.float64)
        A = np.array([hits[k]["A"] for k in best], dtype=np.float64)
        B = np.array([hits[k]["B"] for k in best], dtype=np.float64)
        return {"A": float((w * A).sum() / w.sum()), "B": float((w * B).sum() / w.sum()),
                "inl": len(best), "res": float(np.std(A) + np.std(B)),
                "ncc": float(np.mean([hits[k]["ncc"] for k in best]))}

    def run(self, img, s=2500, box=(310, 140, 1180, 1010), verbose=False):
        t0 = time.time()
        sg = np.asarray(img.convert("L").crop(box), dtype=np.float64)

        hits = []
        n_p = n_skip = 0
        u = 0.0275
        while u < 1.0:
            v = 0.0275
            while v < 1.0:
                n_p += 1
                if self.block_all_fog(float(u), float(v), 0.020):
                    n_skip += 1
                    v += 0.055
                    continue
                h = self._m_full(sg, s, float(u), float(v), 0.020)
                if h and h["ncc"] > 0.50:
                    hits.append(h)
                v += 0.055
            u += 0.055
        coarse = self._ransac(hits)
        t1 = time.time()
        if verbose:
            print("    粗: 候选=%d 跳过=%d 命中=%d 内点=%s %.2fs" % (
                n_p, n_skip, len(hits), coarse["inl"] if coarse else "-", t1 - t0))
        if not coarse:
            return {"_fail": "粗定位失败", "n_p": n_p, "n_h": len(hits),
                    "t": round(t1 - t0, 2)}

        a0, b0 = coarse["A"], coarse["B"]
        hits2 = []
        u = 0.03
        while u < 0.99:
            v = 0.03
            while v < 0.99:
                h = self._m_local(sg, s, float(u), float(v), 0.013, a0, b0, win=45)
                if h and h["ncc"] > 0.55:
                    hits2.append(h)
                v += 0.03
            u += 0.03
        fine = self._ransac(hits2, tol=10)
        t2 = time.time()
        if verbose:
            print("    精: 命中=%d 内点=%s %.2fs" % (
                len(hits2), fine["inl"] if fine else "-", t2 - t1))

        r = fine or coarse
        uc = (CX - (r["A"] + box[0])) / s
        vc = (CY - (r["B"] + box[1])) / s
        return {"s": s, "S": s, "inl": r["inl"], "res": r["res"], "ncc": r["ncc"],
                "uc": uc, "vc": vc,
                "open_frac": round(self.open_frac_of_view(uc, vc, s), 3),
                "n_p": n_p, "n_skip": n_skip, "n_h": len(hits), "n_h2": len(hits2),
                "t": round(time.time() - t0, 2),
                "t_c": round(t1 - t0, 2), "t_f": round(t2 - t1, 2)}


class ZeroSW:
    """分段验证归零：推 -> 标定 -> 不到位按剩余量补推。

    为什么需要：
      单次推 8000ms 曾出现「没到极限」（uc=0.601 而非 0.381）。
      对角速率已验证不减半（0.0955 uv/s 每轴），8s 理论够，
      所以是输入丢失。分段验证能自动补偿。

    实测：2 轮收敛，偏差 < 0.002。
    """

    TOL = 0.02

    @staticmethod
    def run(win, cal, max_rounds=4, seg_ms=4000, verbose=True):
        hist = []
        cur = seg_ms
        for rnd in range(max_rounds):
            win.focus()
            Pad.rstick(-32767, -32767, cur)
            Pad.neutral()
            time.sleep(0.7)

            c = cal.run(win.grab(), 2500)
            if not c or c.get("_fail"):
                if verbose:
                    print("    轮%d 标定失败" % (rnd + 1))
                continue

            du = c["uc"] - UC_SW
            dv = VC_SW - c["vc"]
            hist.append({"round": rnd + 1, "uc": round(c["uc"], 5),
                         "vc": round(c["vc"], 5), "du": round(du, 5),
                         "dv": round(dv, 5), "inl": c["inl"]})
            if verbose:
                print("    轮%d uc=%.5f vc=%.5f 剩 du=%+.4f dv=%+.4f 内点%d" % (
                    rnd + 1, c["uc"], c["vc"], du, dv, c["inl"]))
            if abs(du) < ZeroSW.TOL and abs(dv) < ZeroSW.TOL:
                return True, c, hist
            cur = int(min(max(800, max(abs(du), abs(dv)) / PAN_UV_PER_MS * 1.3), 12000))

        c = cal.run(win.grab(), 2500)
        if c and not c.get("_fail"):
            ok = (abs(c["uc"] - UC_SW) < ZeroSW.TOL * 2
                  and abs(c["vc"] - VC_SW) < ZeroSW.TOL * 2)
            return ok, c, hist
        return False, None, hist