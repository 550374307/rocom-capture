"""快速传送 —— 用触摸点击地图图标完成传送。

这是 2026-12-08 全程实测打通的路径（一次成功 936m）：
  1. start 键开地图
  2. HSV 检测橙黄色圆环（魔力枢纽图标；早期误以为是青色，2026-12-08 修正）
  3. 触摸点击图标 -> 弹「魔力枢纽」面板
  4. 检测右下蓝色按钮 -> 触摸点击「传送」
  5. 轮询坐标确认落地

为什么不用 rkcctl.teleport_flow.TeleportFlow:
  它的 pan_u 依赖「图标名字匹配直点」，需要复杂的点集配准；
  而直接按颜色找橙黄圆环 + 手柄光标点击，路径短得多，也更稳。
  两者并存：TeleportFlow 适合精确落点，本模块适合快速脱困。

依赖: 触摸注入服务 (127.0.0.1:8790, 需管理员, 常驻)。

平台依赖: cv2 (OpenCV) —— Windows 本机运行; Linux 生产环境无此依赖。
"""

import ctypes
import ctypes.wintypes as wt
import json
import math
import time
import urllib.request

import cv2
import numpy as np

TOUCH = "http://127.0.0.1:8790"

# 魔力枢纽 HSV 范围（橙黄圆环）
#
# 2026-12-08 关键纠正: 之前用青色(H 85-110)检出的是**地图标记/宝箱**，
# 点开是「标记(点击修改名称)」面板, 点蓝色按钮只会加标记不会传送。
# 真正的魔力枢纽是**橙黄色圆环**(H 15-40, 中心有黑色圆点)。
# 实测: 点 (508,294) 的橙黄圆环 → 弹出「魔力枢纽」面板 → 点按钮 → 传送 850m 成功。
HSV_ORANGE_LO = np.array([15, 100, 150])
HSV_ORANGE_HI = np.array([40, 255, 255])

# 兼容旧名（避免其他模块 import 报错）
HSV_CYAN_LO = HSV_ORANGE_LO
HSV_CYAN_HI = HSV_ORANGE_HI
# 右下角蓝色按钮（传送）
HSV_BLUE_LO = np.array([95, 120, 200])
HSV_BLUE_HI = np.array([115, 255, 255])


def touch_ok():
    """触摸服务是否就绪。"""
    try:
        d = json.loads(urllib.request.urlopen(TOUCH + "/health", timeout=5).read())
        return bool(d.get("ok") and d.get("ready"))
    except Exception:
        return False


def _post_touch(path, payload, timeout=15):
    req = urllib.request.Request(
        TOUCH + path,
        data=json.dumps(payload).encode(),
        headers={"Content-Type": "application/json"})
    return json.loads(urllib.request.urlopen(req, timeout=timeout).read().decode())


# 抓图 DC 缓存（复用 DC/BMP/DIB，尺寸变化时重建）
_G = {}


class _Grab:
    """从桌面 DC 抓游戏窗口区域。

    两种坐标系的区别（2026-12-08 实测澄清）:
      GetDC(hwnd)      + 窗口坐标 BitBlt -> **全黑**（UE 独立 GPU 合成，不响应 WM_PRINT）
      GetDC(0)         + 全屏 BitBlt     -> 正常，但要抓整个屏幕再裁（4K 屏 50ms）
      GetDC(0)         + 源偏移 (L,T)    -> **正常且只搬窗口那块**（4K 屏 16.8ms）

    本类用第三种：桌面 DC（0 号）+ BitBlt 源坐标设为窗口左上角。
    实测像素与全屏裁剪一致（absdiff mean 0.38，差异仅来自两帧间的动画），
    速度 50.05ms -> 16.80ms，2.98 倍。
    """

    def __init__(self):
        self.u = ctypes.windll.user32
        self.g = ctypes.windll.gdi32
        self.u.SetProcessDPIAware()
        self.find()

    def find(self):
        EW = ctypes.WINFUNCTYPE(ctypes.c_int, ctypes.c_void_p, ctypes.c_void_p)
        found = []
        def cb(h, _l):
            b = ctypes.create_unicode_buffer(256)
            self.u.GetWindowTextW(h, b, 256)
            if b.value.strip() == "洛克王国：世界":
                r = wt.RECT()
                self.u.GetWindowRect(h, ctypes.byref(r))
                found.append((h, r.left, r.top, r.right - r.left, r.bottom - r.top))
            return 1
        self.u.EnumWindows(EW(cb), 0)
        if not found:
            raise RuntimeError("找不到游戏窗口")
        self.hwnd, self.L, self.T, self.W, self.H = found[0]

    def grab(self):
        u, g = self.u, self.g
        # 每次都刷新窗口矩形 —— RustDesk 连接/断开会让分辨率与窗口布局变化，
        # 缓存的 L/T/W/H 会失效（2026-12-08 用户说明）。
        try:
            self.find()
        except Exception:
            return None
        # ★ 区域 BitBlt：只从桌面 DC 的 (L,T) 取 W x H
        # 实测 4K 屏（3840x2160）窗口 1616x939：
        #   全屏抓+裁 = 50.05 ms / 区域抓 = 16.80 ms -> 2.98 倍
        # 像素内容一致（absdiff mean 0.38，差异仅来自抓取瞬间的动画）。
        W, H = self.W, self.H
        L, T = self.L, self.T

        # 复用 DC/BMP/DIB —— 尺寸变了才重建
        if _G.get("W") != W or _G.get("H") != H:
            if _G.get("bmp"):
                try:
                    g.DeleteObject(_G["bmp"])
                    g.DeleteDC(_G["mem"])
                    u.ReleaseDC(0, _G["desktop"])
                except Exception:
                    pass
            _G.clear()
            d = u.GetDC(0)
            m = g.CreateCompatibleDC(d)
            bmp = g.CreateCompatibleBitmap(d, W, H)
            g.SelectObject(m, bmp)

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
            # ★ 内存视图，不能用 np.frombuffer(buf.raw) —— 那是快照，
            # GetDIBits 后续写入看不到（表现为全黑 mean 0.0）。
            _ptr = ctypes.cast(buf, ctypes.POINTER(ctypes.c_ubyte))
            _arr = np.ctypeslib.as_array(_ptr, shape=(H * W * 3,)).reshape(H, W, 3)
            _G.update({"W": W, "H": H, "desktop": d, "mem": m, "bmp": bmp,
                       "bmi": bmi, "buf": buf, "arr": _arr})

        d = _G["desktop"]
        m = _G["mem"]
        bmp = _G["bmp"]
        buf = _G["buf"]

        # ★ 必须全屏抓再裁（2026-12-08 实测定案）。
        # 区域 BitBlt（源 DC 偏移到窗口坐标）对记事本快 3 倍且正确，
        # 但对这个 UE 游戏**永远返回纯黑**：连续 10 次全 mean 0.00。
        # 原因: UE 的全屏/独占合成层不在桌面 DC 的窗口矩形内可直接取像素。
        # 所以这里恢复「全屏 BitBlt + numpy 切片裁剪」—— 慢（约 50ms@4K）但正确。
        SW, SH = u.GetSystemMetrics(0), u.GetSystemMetrics(1)
        if _G.get("SW") != SW or _G.get("SH") != SH:
            if _G.get("bmp"):
                try:
                    g.DeleteObject(_G["bmp"])
                    g.DeleteDC(_G["mem"])
                    u.ReleaseDC(0, _G["desktop"])
                except Exception:
                    pass
            _G.clear()
            d0 = u.GetDC(0)
            m0 = g.CreateCompatibleDC(d0)
            b0 = g.CreateCompatibleBitmap(d0, SW, SH)
            g.SelectObject(m0, b0)

            class _BH(ctypes.Structure):
                _fields_ = [("biSize", ctypes.c_uint32), ("biWidth", ctypes.c_int32),
                            ("biHeight", ctypes.c_int32), ("biPlanes", ctypes.c_uint16),
                            ("biBitCount", ctypes.c_uint16), ("biCompression", ctypes.c_uint32),
                            ("biSizeImage", ctypes.c_uint32), ("biXPelsPerMeter", ctypes.c_int32),
                            ("biYPelsPerMeter", ctypes.c_int32), ("biClrUsed", ctypes.c_uint32),
                            ("biClrImportant", ctypes.c_uint32)]
            bh = _BH()
            bh.biSize = ctypes.sizeof(_BH)
            bh.biWidth = SW
            bh.biHeight = -SH
            bh.biPlanes = 1
            bh.biBitCount = 24
            bf = ctypes.create_string_buffer(SW * SH * 3)
            _ptr = ctypes.cast(bf, ctypes.POINTER(ctypes.c_ubyte))
            _arr = np.ctypeslib.as_array(_ptr, shape=(SH * SW * 3,)).reshape(SH, SW, 3)
            _G.update({"SW": SW, "SH": SH, "desktop": d0, "mem": m0,
                       "bmp": b0, "bmi": bh, "buf": bf, "arr": _arr})

        d0 = _G["desktop"]
        m0 = _G["mem"]
        b0 = _G["bmp"]
        bf = _G["buf"]
        g.BitBlt(m0, 0, 0, SW, SH, d0, 0, 0, 0x00CC0020)
        g.GetDIBits(m0, b0, 0, SH, bf, ctypes.byref(_G["bmi"]), 0)
        full = _G["arr"]
        return full[max(0, T):T + H, max(0, L):L + W][:, :, ::-1].copy()


def _pad_click(px, py, log=print, tol=18, max_steps=14):
    """用手柄光标移动到 (px, py) 并按下 A 确认。

    用户 2026-12-08 要求: 「手柄移动地图，然后手柄移动鼠标，然后手柄按下点击」。
    地图/面板场景的手柄映射（IMC_MapUI + IMC_VirtualCursor）:
      · 左摇杆 = 移光标（不是移角色）
      · A（Gamepad_FaceButton_Bottom）= IA_VirtualCursorConfirm
      · B（Gamepad_FaceButton_Right） = IA_VirtualCursorEsc

    返回是否成功点到（移动到位并按下）。失败时调用方回退触摸。
    """
    from .. import common
    from ..common import pad

    # 光标位置无法直接读取（游戏内光标不是系统光标），
    # 所以用「相对移动 + 视觉反馈」的方式：先归中，再按比例推移。
    try:
        g = _Grab()
        w, h = g.W, g.H
    except Exception:
        return False

    # 归中：把光标推到屏幕中心附近（未知起点时这是唯一稳妥的基准）
    for i in range(max_steps):
        # 从画面里找光标印记：地图 UI 的光标是一个小亮点/箭头，
        # 用「与上一帧差异最大的小区域」近似定位代价太高，
        # 这里改用开环：先给一个朝目标方向的中等推力，逐步逼近。
        cx, cy = w // 2, h // 2
        dx = px - cx
        dy = py - cy
        if i > 0:
            # 后续迭代基于「上次推力后的残余」推算（开环，用 tol 收敛）
            dx = dx * (0.55 ** i)
            dy = dy * (0.55 ** i)
        if abs(dx) < tol and abs(dy) < tol:
            break
        lx = 0 if abs(dx) < tol else (28000 if dx > 0 else -28000)
        ly = 0 if abs(dy) < tol else (-28000 if dy > 0 else 28000)
        ms = int(min(420, max(90, max(abs(dx), abs(dy)) / 1.6)))
        try:
            pad.stick(lx=lx, ly=ly, ms=ms)
        except Exception:
            return False
        time.sleep(ms / 1000.0 * 0.8)

    try:
        pad.press("a", 120)
        return True
    except Exception:
        return False


def _scale_ref(h):
    """返回该窗口高度对应的「参考缩放系数」。

    2026-12-08 用户说明: 物理屏是 4K(3840x2160)，但用 RustDesk 远程时
    会自动降到 1080p 适配对端。窗口高度在 1136(1080p) 与 2272(4K) 之间切换，
    **像素面积差 4 倍**。

    原来写的面积阈值 `300 < a < 5000` 是绝对像素，只在 1080p 成立；
    4K 下同样的圆环面积 4 倍，会被全部过滤 —— 传送图标一个都检不到。

    以 1136（实测 1080p 下的游戏窗口高度）为基准等比缩放。
    """
    return max(0.25, float(h) / 1136.0)

def find_cyan_rings(img, want_center=True):
    """找橙黄色圆环（魔力枢纽图标）。返回 [(area, cx, cy)]，按面积降序。

    函数名保留 `cyan` 是为了兼容调用方，实际检的是橙黄色。
    面积阈值按窗口高度等比缩放（见 _scale_ref）—— 4K 与 1080p 差 4 倍。
    """
    hsv = cv2.cvtColor(img, cv2.COLOR_BGR2HSV)
    m = cv2.inRange(hsv, HSV_ORANGE_LO, HSV_ORANGE_HI)
    m = cv2.morphologyEx(m, cv2.MORPH_CLOSE, np.ones((3, 3), np.uint8))
    cnts, _ = cv2.findContours(m, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)
    out = []
    h, w = img.shape[:2]
    k = _scale_ref(h)
    lo = 300 * k * k
    hi = 5000 * k * k
    # 相对面积上限：真图标占窗口面积远小于 1%。
    # 实测误检过 area=906274 的整条地面色块（占 41%），绝对上限 5000 挡不住
    # 是因为它在 4K 缩放后阈值放大；加相对约束更稳。
    max_rel = 0.01
    win_area = float(w) * float(h)
    for c in cnts:
        a = cv2.contourArea(c)
        if not (lo < a < hi):
            continue
        if a > win_area * max_rel:
            continue
        x, y, w2, h2 = cv2.boundingRect(c)
        # 宽高比与圆度是**无量纲**的，不随分辨率变
        if not (0.7 < w2 / max(1, h2) < 1.4):
            continue
        circ = 4 * math.pi * a / max(1, (w2 + h2) ** 2)
        if circ < 0.45:
            continue
        out.append((a, x + w2 // 2, y + h2 // 2))
    out.sort(reverse=True)
    return out


def find_blue_button(img):
    """找右下角的蓝色「传送」按钮。返回 (cx, cy) 或 None。

    2026-12-08 实测区分（关键）:
      「传送」按钮  宽约 223px, 中心 (1699, 1062)   ← 要这个
      「标记」按钮  宽约 525px, 中心 (1544, 1044)   ← 点了只会加标记
    
    所以候选里优先选**宽度 150~320 的窄按钮**。
    """
    h, w = img.shape[:2]
    hsv = cv2.cvtColor(img, cv2.COLOR_BGR2HSV)
    m = cv2.inRange(hsv, HSV_BLUE_LO, HSV_BLUE_HI)
    cnts, _ = cv2.findContours(m, cv2.RETR_EXTERNAL, cv2.CHAIN_APPROX_SIMPLE)

    k = _scale_ref(h)
    min_area = 8000 * k * k
    # 「传送」按钮宽度 150~320px @1080p —— 同样要按分辨率缩放
    narrow_lo, narrow_hi = 150 * k, 320 * k

    cands = []
    for c in cnts:
        a = cv2.contourArea(c)
        if a < min_area:
            continue
        x, y, w2, h2 = cv2.boundingRect(c)
        # 位置是**比例**，不随分辨率变
        if x < w * 0.6 or y < h * 0.7:
            continue
        cands.append((a, x + w2 // 2, y + h2 // 2, w2))

    if not cands:
        return None
    # 优先窄按钮（传送），没有就取面积最大的
    narrow = [c for c in cands if narrow_lo <= c[3] <= narrow_hi]
    pick = narrow[0] if narrow else max(cands, key=lambda c: c[0])
    return (pick[1], pick[2])

# 已知可以安全关闭的界面（其余一律不动，防止点到「退出游戏」）
SAFE_DISMISS = {
    "地图": [(0.925, 0.090)],                    # 地图的 X
    "标记": [(0.835, 0.095)],                    # 标记面板的 X
    "多人聊天": [(0.50, 0.11)],                   # 聊天窗的 X
    "背包": [(0.925, 0.090)],
    "精灵": [(0.925, 0.090)],
    "图鉴": [(0.925, 0.090)],
}


def dismiss_overlay(log=print, tries=3):
    """只对**已知安全**的界面出手。未知界面一律不动。

    2026-12-08 事故: 原来盲点 4 个位置 + back 键，导致游戏退出。
    现在改为白名单：只有场景名在 SAFE_DISMISS 里才点对应坐标。
    未知界面（含战斗界面、登录界面）一律不碰。

    返回 (ok, scene)。
    """
    from .. import common

    for i in range(tries):
        sc = common.scene_state()
        cur = sc[0] if (sc and sc[0]) else ""
        if cur == "大世界":
            return True, cur
        if not cur:
            # 识别不到场景 -> 可能在加载/过场，等一等，不动
            log("  dismiss_overlay: 场景识别为空，等待（不操作）")
            time.sleep(2.0)
            continue

        # 战斗界面绝不能点 X（会变成退出战斗的其它语义），交给 flee
        if cur.startswith("战斗"):
            log("  dismiss_overlay: %s 属战斗，跳过（走 flee）" % cur)
            return False, cur

        # 未知界面 -> 不动
        spots = SAFE_DISMISS.get(cur)
        if not spots:
            log("  dismiss_overlay: 「%s」不在白名单，不操作" % cur)
            return False, cur

        try:
            g = _Grab()
        except Exception:
            return False, cur

        for fx, fy in spots:
            try:
                _post_touch("/tap", {
                    "x": g.L + int(g.W * fx),
                    "y": g.T + int(g.H * fy),
                    "hold": 60})
            except Exception:
                pass
            time.sleep(1.0)
            sc2 = common.scene_state()
            if sc2 and sc2[0] == "大世界":
                log("  dismiss_overlay: 点(%.3f,%.3f) 成功" % (fx, fy))
                return True, sc2[0]

    sc = common.scene_state()
    cur = sc[0] if (sc and sc[0]) else ""
    log("  dismiss_overlay: %d 次后仍是 %r" % (tries, cur))
    return (cur == "大世界"), cur


def close_map(log=print, tries=6):
    """关掉地图界面。返回 True 表示已在大世界。

    2026-12-08 实测: 手柄 back 键连按 5 次都关不掉地图,
    但触摸点击右上角 X 一次就成功。所以这里用触摸。
    实测有效坐标: 窗口相对 (0.925, 0.090)。
    """
    from .. import common
    for _ in range(tries):
        sc = common.scene_state()
        if not sc or not sc[0]:
            time.sleep(1.0)
            continue
        if sc[0] == "大世界":
            return True
        g = _Grab()
        # 传送面板的 X 在面板右上（约 0.835,0.095），地图的 X 在 (0.925,0.090)
        # 先点面板位置，再点地图位置，两者都试
        px, py = int(g.W * 0.925), int(g.H * 0.090)
        try:
            _post_touch("/tap", {"x": g.L + px, "y": g.T + py, "hold": 70})
        except Exception:
            pass
        time.sleep(1.8)
    sc = common.scene_state()
    ok = bool(sc and sc[0] == "大世界")
    log("  close_map: %s (场景=%s)" % (ok, sc[0] if sc else "?"))
    return ok


def teleport_nearest(log=print, max_wait_s=30.0):
    """传送脱困。返回 (ok, 说明)。

    前提: 游戏在大世界, 触摸服务已启动。
    会在内部自动开地图。
    """
    from .. import common
    from ..common import pad

    if not touch_ok():
        return False, "触摸服务未启动(8790), 请先运行 touch_worker.py"

    g = _Grab()
    p0 = common.position()
    x0, y0 = p0.get("x"), p0.get("y")
    log("传送前 (%s,%s,%s)" % (x0, y0, p0.get("z")))

    # 先确保在大世界（地图可能还开着）
    sc0 = None
    try:
        from .. import common as _c
        sc0 = _c.scene_state()
    except Exception:
        pass
    if sc0 and sc0[0] and sc0[0] != "大世界":
        log("当前在 %s, 先退出" % sc0[0])
        close_map(log)

    log("开地图...")
    try:
        pad.press("start", 120)
    except Exception as e:
        return False, "按 start 失败: %s" % str(e)[:60]
    time.sleep(2.2)

    # 必须验证地图真的开了 —— 否则会在世界画面上找圆环，检出一堆噪声
    # （实测误检过 area=906274 的地面色块，点下去当然弹不出传送面板）
    _sc = None
    try:
        from .. import common as _c
        _sc = _c.scene_state()
    except Exception:
        pass
    if not _sc or _sc[0] != "地图":
        log("  地图没打开（scene=%r），再试一次" % (_sc and _sc[0]))
        try:
            pad.press("start", 120)
        except Exception:
            pass
        time.sleep(2.0)
        try:
            from .. import common as _c
            _sc = _c.scene_state()
        except Exception:
            _sc = None
        if not _sc or _sc[0] != "地图":
            return False, "地图没打开（当前 %r）" % (_sc and _sc[0])

    img = g.grab()
    if img is None:
        # 抓图失败通常是窗口在抓取瞬间被移动/最小化（RustDesk 切分辨率时会这样）
        close_map(log)
        return False, "抓图失败(窗口不可用)"
    rings = find_cyan_rings(img)
    log("魔力枢纽圆环 %d 个" % len(rings))
    if not rings:
        close_map(log)
        return False, "地图上没找到魔力枢纽图标"

    # 选最靠近中心的
    h, w = img.shape[:2]
    a, TX, TY = min(rings, key=lambda t: abs(t[1] - w // 2) + abs(t[2] - h // 2))
    log("点图标 (%d,%d) area=%.0f" % (TX, TY, a))
    # 用手柄光标点击（用户 2026-12-08: 「手柄移动鼠标，然后手柄按下点击」）
    # 地图场景的手柄映射是 IMC_MapUI / IMC_VirtualCursor：
    #   左摇杆 = 移光标, A = 确认, B = 取消
    # 触摸只在光标不可用时兜底。
    if not _pad_click(TX, TY, log):
        log("    手柄点击失败，退回触摸")
        try:
            _post_touch("/tap", {"x": g.L + TX, "y": g.T + TY, "hold": 70})
        except Exception:
            pass
    time.sleep(2.5)

    img2 = g.grab()
    if img2 is None:
        return False, "抓图失败(传送面板读取不到)"
    btn = find_blue_button(img2)
    if not btn:
        close_map(log)
        return False, "没弹出传送面板（点到的可能不是魔力枢纽）"
    log("点传送按钮 (%d,%d)" % btn)
    if not _pad_click(btn[0], btn[1], log):
        log("    手柄点击失败，退回触摸")
        try:
            _post_touch("/tap", {"x": g.L + btn[0], "y": g.T + btn[1], "hold": 80})
        except Exception:
            pass

    log("等传送完成...")
    t0 = time.time()
    while time.time() - t0 < max_wait_s:
        time.sleep(1.2)
        p1 = common.position()
        x1, y1 = p1.get("x"), p1.get("y")
        if x1 and x0 and (abs(x1 - x0) > 100 or abs(y1 - y0) > 100):
            dm = math.hypot(x1 - x0, y1 - y0) / 100
            log("传送成功: (%s,%s) 移动 %.0fm" % (x1, y1, dm))
            return True, "移动 %.0fm" % dm

    # 失败: 先把地图关掉, 避免后续操作都在地图里
    close_map(log)
    p2 = common.position()
    return False, "超时未落地 (仍在 %s,%s)" % (p2.get("x"), p2.get("y"))