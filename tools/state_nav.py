"""状态感知跑图：每一步都先判状态，再决定动作。

## 为什么必须这样（用户 2026-12-04 严厉指正）

原话：「移动角色的时候要实时判断角色状态，是否进战了、是步行、跑步、飞行、
游泳、还是站立不动，是乘骑还是没乘骑，体力还剩下多少，附近是否有威胁
（野生精灵）。你经常移动就直接一个脚本干到底，不管游戏内是什么状态，
之前写的那些工具类都干吗用了？」

之前的错误做法：`live_run.py` 拿到目标坐标就死循环推摇杆，
只在"位置不更新"时算卡住，完全不看 moveMode / 体力 / 战斗 / 野生精灵。

## 本模块的正确做法

每一拍（约 120ms）先采集全部状态，然后按优先级判定：

    1. 进战          -> 停止移动（战斗中推摇杆无效）
    2. 体力危急      -> 停下恢复 / 收坐骑
    3. 落水(moveMode 4/11/12/13) -> 骑游泳精灵 或 传送上岸
    4. 飞行中(moveMode 6/7/8)    -> 不推地面摇杆，改用滑翔控制
    5. 附近有威胁野生精灵 -> 绕行或先处理
    6. 正常行走      -> 按距离选走/跑档

## 状态字段来源

    /api/script/position   x,y,z,heading,stop,moveMode,speed,riding,online,ageMs
    /api/script/stamina    cur,max,ratio,low,critical,state
    /api/script/wildpets   id,name,level,x,y,z,dist,shiny

## moveMode（SceneMoveType）

    1 STATIC      站立
    2 MOVE        移动
    3 SPURT       冲刺
    6 FLY_UP      上升
    7 FLY_DOWN    下降
    8 FLY_GLIDING 滑翔
    9 FLY_STATIC  空中静止
    11/12/13      SWIM 游泳
    16-19         CLIMB 攀爬
    4             游泳（SceneRideAllType.SRAT_SWIM 对应）
"""

import json
import math
import ssl
import time
import urllib.request

BASE = "https://192.168.5.222:4939"
PAD = "http://127.0.0.1:8765"
CTX = ssl._create_unverified_context()

# ── moveMode 分组 ─────────────────────────────────────
MM_STATIC = 1
MM_MOVE = 2
MM_SPURT = 3
MM_FLY = (6, 7, 8, 9)
MM_SWIM = (4, 11, 12, 13)
MM_CLIMB = (16, 17, 18, 19)

STATE_NAME = {
    1: "站立", 2: "移动", 3: "冲刺",
    6: "上升", 7: "下降", 8: "滑翔", 9: "空中静止",
    4: "游泳", 11: "游泳", 12: "游泳", 13: "游泳",
    16: "攀爬", 17: "攀爬", 18: "攀爬", 19: "攀爬",
}

# ── 风险等级 ─────────────────────────────────────────
R_OK = 0
R_LOW = 1
R_HIGH = 2
R_CRIT = 3


def api(path, timeout=6):
    return json.loads(urllib.request.urlopen(BASE + path, context=CTX, timeout=timeout).read())


class Snapshot:
    """一拍完整状态。"""

    def __init__(self, acc):
        self.acc = acc
        self.ok = False
        self.pos = {}
        self.stamina = {}
        self.wilds = []
        self.err = None

    def read(self):
        try:
            self.pos = api("/api/script/position?account=" + self.acc)
            self.stamina = api("/api/script/stamina?account=" + self.acc)
            try:
                w = api("/api/script/wildpets?account=" + self.acc + "&limit=20")
                self.wilds = w if isinstance(w, list) else []
            except Exception:
                self.wilds = []
            # online 只表示最近15s内有过位置包；站桩不动时不会发包，
            # online 会是 False 但角色在线。所以用坐标有效 + ageMs 判据。
            age = self.pos.get("ageMs") or 0
            self.ok = bool(self.pos.get("x")) and age < 120000
        except Exception as e:
            self.err = str(e)[:60]
            self.ok = False
        return self

    # ── 便捷属性 ──
    @property
    def x(self): return self.pos.get("x") or 0
    @property
    def y(self): return self.pos.get("y") or 0
    @property
    def z(self): return self.pos.get("z") or 0
    @property
    def heading(self): return self.pos.get("heading") or 0.0
    @property
    def mm(self): return self.pos.get("moveMode") or 0
    @property
    def speed(self): return self.pos.get("speed") or 0.0
    @property
    def riding(self): return bool(self.pos.get("riding"))
    @property
    def stop(self): return bool(self.pos.get("stop"))

    def mm_name(self):
        return STATE_NAME.get(self.mm, "mm=%s" % self.mm)

    def in_battle(self):
        """战斗中判定。

        注意：stamina 的 state 字段不是战斗标志（实测 state=2 时并无战斗），
        早期用它判定会误报。这里改用「野生精灵贴脸 + 完全静止」作为近似判据。
        """
        for w in self.wilds:
            d = w.get("dist") or 99999
            if d < 250 and self.speed < 5:
                return True
        return False

    def stamina_ratio(self):
        return (self.stamina or {}).get("ratio") or 0.0

    def nearest_wild(self, max_cm=3000):
        best = None
        for w in self.wilds:
            d = w.get("dist")
            if d is None:
                d = math.hypot((w.get("x") or 0) - self.x, (w.get("y") or 0) - self.y)
            if d <= max_cm and (best is None or d < best[0]):
                best = (d, w)
        return best

    def assess(self):
        """返回 (风险等级, 原因, 建议动作)。

        这是「每拍必调」的核心判定。
        """
        if not self.ok:
            return R_HIGH, "无位置数据", "refocus"

        # 1) 战斗
        if self.in_battle():
            return R_CRIT, "进战中", "stop"

        # 2) 落水
        if self.mm in MM_SWIM:
            return R_CRIT, "落水(moveMode=%s)" % self.mm, "rescue_water"

        # 3) 体力
        st = self.stamina or {}
        if st.get("critical"):
            return R_CRIT, "体力危急 %.0f%%" % (self.stamina_ratio() * 100), "rest"
        if st.get("low"):
            return R_HIGH, "体力低 %.0f%%" % (self.stamina_ratio() * 100), "rest_or_walk"

        # 4) 飞行中
        if self.mm in MM_FLY:
            return R_LOW, "飞行中(%s)" % self.mm_name(), "fly_control"

        # 5) 威胁
        nw = self.nearest_wild(2000)
        if nw:
            return R_HIGH, "野生精灵 %s 在 %.1fm" % (nw[1].get("name") or "?", nw[0] / 100.0), "avoid"

        return R_OK, "正常(%s)" % self.mm_name(), "go"


# ══════════════════════════════════════════════════════════════
# 窗口焦点（关键：虚拟手柄摇杆只在游戏窗口有焦点时生效）
#
# 直接用 SetForegroundWindow 会失败 —— Windows 有前台锁定机制，
# 后台进程无法抢焦点。必须用 AttachThreadInput 把当前线程和
# 前台窗口的输入队列临时合并，才能成功。
# 实测：SetForegroundWindow 单独调用返回 False 且焦点不变；
#       AttachThreadInput + BringWindowToTop + SetForegroundWindow 成功。
# ══════════════════════════════════════════════════════════════

GAME_TITLE_KEYWORD = "洛克"


def find_game_window():
    """找游戏窗口句柄。优先精确标题，退路用关键词枚举。"""
    import ctypes
    import ctypes.wintypes as wt
    u = ctypes.windll.user32
    h = u.FindWindowW(None, "洛克王国：世界")
    if h:
        return h
    found = []

    @ctypes.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
    def cb(hwnd, lp):
        n = u.GetWindowTextLengthW(hwnd)
        if n:
            b = ctypes.create_unicode_buffer(n + 1)
            u.GetWindowTextW(hwnd, b, n + 1)
            if GAME_TITLE_KEYWORD in b.value:
                found.append(hwnd)
        return True

    u.EnumWindows(cb, 0)
    return found[0] if found else 0


def force_focus(hwnd=None):
    """强制把游戏窗口拉到前台。返回是否成功。"""
    import ctypes
    u = ctypes.windll.user32
    if hwnd is None:
        hwnd = find_game_window()
    if not hwnd:
        return False
    if u.IsIconic(hwnd):
        u.ShowWindow(hwnd, 9)   # SW_RESTORE
        time.sleep(0.2)
    fg = u.GetForegroundWindow()
    if fg == hwnd:
        return True
    ft = u.GetWindowThreadProcessId(fg, None)
    tt = u.GetWindowThreadProcessId(hwnd, None)
    attached = False
    if ft and tt and ft != tt:
        attached = bool(u.AttachThreadInput(ft, tt, True))
    u.BringWindowToTop(hwnd)
    ok = bool(u.SetForegroundWindow(hwnd))
    if attached:
        u.AttachThreadInput(ft, tt, False)
    time.sleep(0.35)
    return u.GetForegroundWindow() == hwnd


def foreground_title():
    """当前前台窗口标题（诊断用）。"""
    import ctypes
    u = ctypes.windll.user32
    h = u.GetForegroundWindow()
    n = u.GetWindowTextLengthW(h)
    b = ctypes.create_unicode_buffer(n + 1)
    u.GetWindowTextW(h, b, n + 1)
    return b.value


def stick(lx, ly, ms):
    d = json.dumps({"lx": int(lx), "ly": int(ly), "ms": int(ms)}).encode()
    req = urllib.request.Request(PAD + "/pad/stick", data=d,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=6).read())
    except Exception as e:
        return {"ok": False, "err": str(e)[:40]}


def press(key, ms=120):
    d = json.dumps({"keys": key, "ms": ms}).encode()
    req = urllib.request.Request(PAD + "/pad/press", data=d,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=6).read())
    except Exception as e:
        return {"ok": False, "err": str(e)[:40]}