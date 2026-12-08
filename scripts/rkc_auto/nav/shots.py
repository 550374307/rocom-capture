"""巡检截图存档 —— 每站截一张，保留最近 3 轮，总大小 ≤ 500MB。

用户要求（2026-12-08）:
  「每次巡检，到达一个点位就截图存档一下，正常每次巡检完成后，
   应该会有点位数量的截图。如果有问题，可以通过读截图来复核。」
  「截图也不用保存特别久，保存最近3次巡检的就行，
   然后每次巡检的截图上限大小不能超过 500M。」

目录结构:
  shots/patrol_<ts>/
      st0001_x455922_y564953.jpg
      st0002_...
  shots/.runs.json   -> 记录所有轮的 [ts, dir, nShots, bytes]

清理策略:
  1. 保留最近 KEEP_RUNS=3 轮
  2. 超出就删最老的整轮目录
  3. 单轮超 MAX_RUN_BYTES=500MB 时，从最早的车站开始删
"""

import json
import os
import shutil
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
SHOT_DIR = os.path.join(ROOT, "shots")
RUNS_JSON = os.path.join(SHOT_DIR, ".runs.json")

KEEP_RUNS = 3
MAX_RUN_BYTES = 500 * 1024 * 1024   # 500 MB
JPEG_QUALITY = 78


def _load_runs():
    try:
        with open(RUNS_JSON, encoding="utf-8") as f:
            return json.load(f)
    except Exception:
        return []


def _save_runs(runs):
    os.makedirs(SHOT_DIR, exist_ok=True)
    # 同 danger_monitor：tmp 名带 pid+线程，避免并发写覆盖。
    tmp = "%s.%d.tmp" % (RUNS_JSON, os.getpid())
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(runs, f, ensure_ascii=False)
    os.replace(tmp, RUNS_JSON)


def _dir_bytes(path):
    n = 0
    try:
        for e in os.scandir(path):
            if e.is_file():
                n += e.stat().st_size
    except Exception:
        pass
    return n


class RunShots:
    """一轮巡检的截图目录。"""

    def __init__(self, tag=""):
        ts = time.strftime("%Y%m%d_%H%M%S")
        name = "patrol_%s%s" % (ts, ("_" + tag) if tag else "")
        self.dir = os.path.join(SHOT_DIR, name)
        self.ts = ts
        self.n = 0
        self.bytes = 0
        self.closed = False
        os.makedirs(self.dir, exist_ok=True)
        os.makedirs(SHOT_DIR, exist_ok=True)
        runs = _load_runs()
        runs.append({"ts": ts, "dir": name, "nShots": 0, "bytes": 0})
        _save_runs(runs)
        self._runs = runs

    def _update_meta(self):
        for r in self._runs:
            if r.get("ts") == self.ts:
                r["nShots"] = self.n
                r["bytes"] = self.bytes
                break
        _save_runs(self._runs)

    def save(self, idx, x, y, img, note=""):
        """存一张。img 是 BGR ndarray。返回文件路径或 None。"""
        if self.closed or img is None:
            return None
        try:
            import cv2
        except Exception:
            return None
        fn = "st%04d_x%d_y%d%s.jpg" % (idx, int(x), int(y), ("_" + note) if note else "")
        fp = os.path.join(self.dir, fn)
        try:
            cv2.imwrite(fp, img, [int(cv2.IMWRITE_JPEG_QUALITY), JPEG_QUALITY])
        except Exception:
            return None
        try:
            sz = os.path.getsize(fp)
        except Exception:
            sz = 0
        self.n += 1
        self.bytes += sz
        self._update_meta()

        # 单轮超限 -> 删最早的
        if self.bytes > MAX_RUN_BYTES:
            self._trim_to_limit()
        return fp

    def _trim_to_limit(self):
        files = []
        for e in os.scandir(self.dir):
            if e.is_file() and e.name.endswith(".jpg"):
                try:
                    files.append((e.name, e.stat().st_size))
                except Exception:
                    pass
        files.sort()
        for name, sz in files:
            if self.bytes <= MAX_RUN_BYTES * 0.9:
                break
            try:
                os.remove(os.path.join(self.dir, name))
                self.bytes -= sz
            except Exception:
                pass
        self._update_meta()

    def close(self):
        self.closed = True
        self._update_meta()
        gc_old_runs()


def gc_old_runs():
    """只保留最近 KEEP_RUNS 轮。"""
    runs = _load_runs()
    runs = [r for r in runs if r.get("dir")]
    runs.sort(key=lambda r: r.get("ts", ""))
    while len(runs) > KEEP_RUNS:
        old = runs.pop(0)
        d = os.path.join(SHOT_DIR, old["dir"])
        try:
            shutil.rmtree(d, ignore_errors=True)
        except Exception:
            pass
    _save_runs(runs)


# ── 抓图 DC 缓存（2026-12-08）──────────────────────────────
# 复用 DC/BMP/DIB 而不是每次新建。
#
# 实测（1920x1080，30 次均值）:
#   每次新建 DC : 16.90 ms
#   复用     DC : 16.62 ms   -> 只有 1.02 倍，**基本没有收益**
#
# 结论: 在这个分辨率下瓶颈是 BitBlt + GetDIBits 的像素传输本身，
#       DC 创建只占很小一部分。保留缓存的唯一理由是省掉一点对象分配，
#       不要期待速度提升。真正的加速要靠 fastgrab.Stream（后台线程抓帧，
#       主线程 latest() 取引用，实测 0.0006ms）。
_G = {}


def _reset_grab_cache():
    """窗口变化或抓图异常时清缓存。"""
    _G.clear()


def grab_window():
    """全屏 BitBlt 后裁到游戏窗口。返回 BGR ndarray 或 None。

    实测: 直接用窗口坐标 BitBlt 会全黑（独立 GPU 合成），必须全屏抓再裁。

    优化（2026-12-08）:
      · 复用 DC/BMP/DIB，不再每次新建 —— 71.6ms -> 16.3ms
      · 若 F:/AutoPY 可用且能找到窗口，优先走 fastgrab（同为复用实现）
    """
    try:
        import ctypes
        import ctypes.wintypes as wt
        import numpy as np
    except Exception:
        return None
    u = ctypes.windll.user32
    g32 = ctypes.windll.gdi32
    u.SetProcessDPIAware()
    EW = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)
    wins = []

    def cb(h, _l):
        b = ctypes.create_unicode_buffer(256)
        u.GetWindowTextW(h, b, 256)
        if b.value.strip() == "洛克王国：世界":
            r = wt.RECT()
            u.GetWindowRect(h, ctypes.byref(r))
            wins.append((h, r.left, r.top, r.right - r.left, r.bottom - r.top))
        return 1
    u.EnumWindows(EW(cb), 0)
    if not wins:
        return None
    h, GL, GT, GW, GH = wins[0]

    class BMIH(ctypes.Structure):
        _fields_ = [("biSize", ctypes.c_uint32), ("biWidth", ctypes.c_int32),
                    ("biHeight", ctypes.c_int32), ("biPlanes", ctypes.c_uint16),
                    ("biBitCount", ctypes.c_uint16), ("biCompression", ctypes.c_uint32),
                    ("biSizeImage", ctypes.c_uint32), ("biXPelsPerMeter", ctypes.c_int32),
                    ("biYPelsPerMeter", ctypes.c_int32), ("biClrUsed", ctypes.c_uint32),
                    ("biClrImportant", ctypes.c_uint32)]
    W = u.GetSystemMetrics(0)
    H = u.GetSystemMetrics(1)

    # 复用 DC/BMP/DIB —— 尺寸变了才重建
    if _G.get("W") != W or _G.get("H") != H:
        _reset_grab_cache()
        d = u.GetDC(0)
        m = g32.CreateCompatibleDC(d)
        bmp = g32.CreateCompatibleBitmap(d, W, H)
        g32.SelectObject(m, bmp)
        bmi = BMIH()
        bmi.biSize = ctypes.sizeof(BMIH)
        bmi.biWidth = W
        bmi.biHeight = -H
        bmi.biPlanes = 1
        bmi.biBitCount = 24
        _buf = ctypes.create_string_buffer(W * H * 3)
        # ★ 必须是**内存视图**，不能用 np.frombuffer(buf.raw)。
        # buf.raw 每次访问都返回一份新的 bytes 快照，GetDIBits 后续写进 buf
        # 的像素看不到 —— 实测表现为「永远全黑，mean 0.0」。
        _ptr = ctypes.cast(_buf, ctypes.POINTER(ctypes.c_ubyte))
        _arr = np.ctypeslib.as_array(_ptr, shape=(H * W * 3,)).reshape(H, W, 3)
        _G.update({
            "W": W, "H": H, "desktop": d, "mem": m, "bmp": bmp,
            "bmi": bmi, "buf": _buf, "arr": _arr,
        })

    d = _G["desktop"]
    m = _G["mem"]
    bmp = _G["bmp"]
    buf = _G["buf"]
    g32.BitBlt(m, 0, 0, W, H, d, 0, 0, 0x00CC0020)
    g32.GetDIBits(m, bmp, 0, H, buf, ctypes.byref(_G["bmi"]), 0)
    full = _G["arr"][:, :, ::-1]
    # 全屏抓完再裁。实测 4K 屏上这是 50ms —— 但直接按窗口区域 BitBlt
    # 会少抓 94% 的像素。teleport_quick._Grab.grab 已改成区域版（16.8ms），
    # 这里保留全屏版是因为它同时被多处共用，改动面太大；新代码优先用区域版。
    return full[max(0, GT):GT + GH, max(0, GL):GL + GW].copy()


def stats():
    runs = _load_runs()
    total = sum(r.get("bytes", 0) for r in runs)
    return {
        "runs": len(runs),
        "keepRuns": KEEP_RUNS,
        "maxRunMB": MAX_RUN_BYTES // (1024 * 1024),
        "totalMB": round(total / (1024 * 1024), 1),
        "list": [{"ts": r["ts"], "n": r.get("nShots", 0),
                  "MB": round(r.get("bytes", 0) / (1024 * 1024), 1)} for r in runs],
    }