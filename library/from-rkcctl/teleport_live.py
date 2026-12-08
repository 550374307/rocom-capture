"""端到端传送：打开地图 -> 标定 -> 定位 POI -> 平移/点击。

依赖：
  rkcctl.map_calib  坐标换算
  rkcctl.scene_ops  场景感知操作（自带焦点管理）

实测常量（2026-12-05）：
  S(i) = 114.68 * (21.8 + 5i)
  图标 54x66 解包，游戏内 0.8 倍 = 43x53，全档位恒定
"""

import json
import os
import ssl
import time
import urllib.request

import numpy as np
from PIL import Image

from .map_calib import MapCalib, solve_anchor, s_of_step, pan_to_ms, VIS_BOX
from .scene_ops import SceneOps, find_game_window, ensure_game_focus

OUT = "D:/Portable/rkc_ctl/runtime"
BASE_API = "https://192.168.5.222:4939"
ACC = "UID:436266821"
CTX = ssl._create_unverified_context()


def api(path, timeout=25):
    return json.loads(urllib.request.urlopen(BASE_API + path, context=CTX, timeout=timeout).read())


def grab_client(hwnd):
    """截客户区。"""
    import ctypes
    import ctypes.wintypes as wt
    u = ctypes.windll.user32
    g = ctypes.windll.gdi32
    r = wt.RECT()
    u.GetClientRect(hwnd, ctypes.byref(r))
    w, h = r.right, r.bottom
    pt = wt.POINT(0, 0)
    u.ClientToScreen(hwnd, ctypes.byref(pt))
    hdc = u.GetDC(None)
    mdc = g.CreateCompatibleDC(hdc)
    bmp = g.CreateCompatibleBitmap(hdc, w, h)
    g.SelectObject(mdc, bmp)
    g.BitBlt(mdc, 0, 0, w, h, hdc, pt.x, pt.y, 0x00CC0020)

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
    g.GetDIBits(mdc, bmp, 0, h, buf, ctypes.byref(bi), 0)
    raw = buf.raw
    g.DeleteObject(bmp)
    g.DeleteDC(mdc)
    u.ReleaseDC(None, hdc)
    return Image.frombuffer("RGBA", (w, h), raw, "raw", "BGRA", 0, 1).convert("RGB")


def cursor_client(hwnd):
    """当前光标在客户区的坐标。"""
    import ctypes
    import ctypes.wintypes as wt
    u = ctypes.windll.user32
    p = wt.POINT()
    u.GetCursorPos(ctypes.byref(p))
    pt = wt.POINT(0, 0)
    u.ClientToScreen(hwnd, ctypes.byref(pt))
    return p.x - pt.x, p.y - pt.y


class MapTeleport:
    """地图传送：标定 + 定位 + 点击。"""

    def __init__(self, op=None, base_img=None, log=print, verbose=False):
        self.op = op or SceneOps(log=log, verbose=verbose)
        self.log = log
        self.verbose = verbose
        self.base_path = base_img or (OUT + "/base_10003.png")
        self.cal = None
        self.hwnd = None

    # -- 基础 ----------------------------------------

    def _ensure(self):
        if self.hwnd is None:
            self.hwnd = find_game_window()
        ensure_game_focus(self.hwnd)
        return self.hwnd

    def shot(self, save=None):
        self._ensure()
        img = grab_client(self.hwnd)
        if save:
            img.save(save)
        return img

    def open_map(self):
        return self.op.open_map()

    def close_map(self):
        return self.op.close_map()

    # -- 标定 ----------------------------------------

    def calibrate(self, step=None, save_shot=None):
        """截当前地图并反解锚点。step=None 则自动识别档位。"""
        if not self.op.map_is_open():
            if not self.open_map():
                self.log("    [!] 地图未打开")
                return None
            time.sleep(0.4)
        img = self.shot(save_shot)
        base = Image.open(self.base_path)
        self.cal = solve_anchor(img, base, step=step, verbose=self.verbose)
        if self.cal:
            self.log("    [标] step=%d S=%.0f uc=%.4f vc=%.4f (内点 %d/%d 残差 %.1f)" % (
                self.cal.step, self.cal.s, self.cal.uc, self.cal.vc,
                self.cal.meta.get("inl", 0), self.cal.meta.get("tot", 0),
                self.cal.meta.get("res", -1)))
        else:
            self.log("    [!] 标定失败（底图与画面不匹配）")
        return self.cal

    # -- 定位 ----------------------------------------

    def find_poi(self, keyword, kind="mana"):
        """按名字关键词找 POI。"""
        d = api("/api/pois?res=10003&account=" + ACC)
        keys = [q for q in d["pois"] if q.get("k") == kind and keyword in (q.get("n") or "")]
        if not keys:
            keys = [q for q in d["pois"] if keyword in (q.get("n") or "")]
        if not keys:
            self.log("    [!] 找不到 POI: %s" % keyword)
            return None
        q = keys[0]
        if self.verbose:
            self.log("    [找] %s  uv=(%.5f,%.5f)" % (q["n"], q["u"], q["v"]))
        return q

    def all_pois(self, kind="mana"):
        d = api("/api/pois?res=10003&account=" + ACC)
        return [q for q in d["pois"] if q.get("k") == kind]

    # -- 平移 ----------------------------------------

    def pan_content(self, dx_px, dy_px):
        """按内容位移量平移地图（右摇杆）。"""
        steps = pan_to_ms(dx_px, dy_px)
        if not steps:
            return False
        for (rx, ry, ms, desc) in steps:
            self.log("    [移] %s -> rx=%d ry=%d %dms" % (desc, rx, ry, ms))
            self.op.rstick(rx, ry, ms)
            time.sleep(0.5)
        return True

    def bring_to_center(self, u, v, target=(0.5, 0.5), max_iter=3):
        """把 (u,v) 平移到可视区 target 位置。"""
        if not self.cal:
            return False
        for it in range(max_iter):
            dx, dy = self.cal.pan_to_show(u, v, target)
            if abs(dx) < 30 and abs(dy) < 30:
                if self.verbose:
                    self.log("    [移] 已到目标位 (%d 轮)" % it)
                return True
            self.log("    [移] 第%d轮 需移动 (%.0f,%.0f)" % (it + 1, dx, dy))
            self.pan_content(dx, dy)
            self.cal.uc += dx / self.cal.s
            self.cal.vc += dy / self.cal.s
            time.sleep(0.4)
        return False

    # -- 光标 ----------------------------------------

    def move_cursor_to(self, tx, ty, max_iter=18, tol=12):
        """用左摇杆把光标移到客户区 (tx,ty)。"""
        PX_PER_MS = 1.33
        for it in range(max_iter):
            self._ensure()
            cx, cy = cursor_client(self.hwnd)
            ex, ey = tx - cx, ty - cy
            if self.verbose:
                self.log("      [光] (%d,%d) -> (%d,%d) 差(%d,%d)" % (
                    cx, cy, tx, ty, ex, ey))
            if abs(ex) <= tol and abs(ey) <= tol:
                return True
            lx = 32767 if ex > 0 else -32767
            ly = -32767 if ey > 0 else 32767
            ms = max(90, min(600, int(max(abs(ex), abs(ey)) / PX_PER_MS)))
            self.op.stick(lx, ly, ms)
            time.sleep(0.28)
        cx, cy = cursor_client(self.hwnd)
        return abs(tx - cx) <= tol * 2 and abs(ty - cy) <= tol * 2

    def click_at(self, x, y):
        """把光标移到 (x,y) 并点击。"""
        if not self.move_cursor_to(x, y):
            if self.verbose:
                cx, cy = cursor_client(self.hwnd)
                self.log("    [!] 光标未到位 (%d,%d) vs (%d,%d)" % (cx, cy, x, y))
            return False
        return self.op.click()

    # -- 主流程 --------------------------------------

    def teleport(self, keyword, kind="mana", do_click=True):
        """完整传送流程。返回 (ok, 说明)。"""
        self.log("=== 传送到 %s ===" % keyword)
        q = self.find_poi(keyword, kind)
        if not q:
            return False, "找不到 POI"

        if not self.op.map_is_open():
            if not self.open_map():
                return False, "地图未打开"
            time.sleep(0.5)

        if not self.cal:
            if not self.calibrate():
                return False, "标定失败"

        x, y = self.cal.poi_to_screen(q["u"], q["v"])
        self.log("  目标屏幕位置 (%.0f, %.0f)  S=%.0f step=%d" % (
            x, y, self.cal.s, self.cal.step))

        if not self.cal.visible(q["u"], q["v"], margin=30):
            self.log("  目标在可视区外，先平移")
            self.bring_to_center(q["u"], q["v"], target=(0.5, 0.5))
            x, y = self.cal.poi_to_screen(q["u"], q["v"])
            self.log("  平移后位置 (%.0f, %.0f)" % (x, y))
            if not self.cal.visible(q["u"], q["v"], margin=10):
                return False, "平移后仍不可见"

        if not do_click:
            return True, "已定位到 (%.0f,%.0f)，未点击" % (x, y)

        self.log("  点击 (%.0f, %.0f)" % (x, y))
        if not self.click_at(x, y):
            return False, "点击失败"

        time.sleep(1.2)
        sc = self.op.scene()
        self.log("  点击后场景: %s" % sc)
        return True, "已点击，场景=%s" % sc


if __name__ == "__main__":
    import sys
    kw = sys.argv[1] if len(sys.argv) > 1 else "甜水农庄"
    t = MapTeleport(verbose=True)
    ok, msg = t.teleport(kw)
    print()
    print("结果:", ok, msg)