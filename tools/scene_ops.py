"""场景感知操作层：按当前场景自动匹配手柄映射，用语义名称操作。

## 为什么需要

同一个手柄键在不同场景语义完全不同（见 docs/WEGAME_PAD_MAPPING.md）：

| 物理键 | 大世界 | 地图 | 战斗 |
|---|---|---|---|
| South(a) | 跳跃 Space | 左键 LButton | 左键 LButton |
| East(b) | 右键 RButton | 关闭 Escape | 逃跑 Escape |
| West(x) | 采集 F | — | 空格 Space |
| 左摇杆 | WASD 走角色 | Mouse 移光标 | Mouse 移光标 |
| 右摇杆 | Mouse 移光标 | Arrows 平移地图 | Scroll 滚轮 |

**所以代码不应该写 `press("b")`，而应该写 `act("cancel")`**，
由本层按当前场景翻译成正确的物理键。

## 用法

```python
op = SceneOps()
op.open_map()          # 自动：大世界按 Start；已在地图则不重复按
op.cancel()            # 自动：大世界按 Back、地图按 East
op.click()             # 自动：地图按 South(LButton)
op.move_cursor(dx,dy)  # 自动：只在 left_stick=Mouse 的场景可用
op.pan_map(dx,dy)      # 自动：只在地图可用（right_stick=Arrows）
```

## 场景识别

用虚拟手柄服务的 `GET /scene`（UI 锚点模板匹配）。
识别失败时按「上一次成功的场景」保守处理，并记录警告。
"""

import json
import time
import urllib.request

PAD = "http://127.0.0.1:8765"

# ── 场景名（与 /scene 返回一致）──────────────────────────
S_BIGWORLD = "大世界"
S_MAP = "地图"
S_BATTLE = "战斗"
S_HOME = "家园室内"
S_PHOTO = "拍照"
S_PHOTO_BW = "拍照-大世界"
S_RPACTION = "互动轮盘"
S_DECOR = "家具装修"
S_DIALOGUE = "剧情对话"
S_PUREMOUSE = "纯鼠标"

# ── 摇杆模式 ─────────────────────────────────────────────
STICK_WASD = "WASD"
STICK_MOUSE = "Mouse"
STICK_ARROWS = "Arrows"
STICK_SCROLL = "Scroll"

# ── 场景配置表（从 mapping_full.txt 转录）────────────────
# keys: 语义动作 -> (物理键, 时长ms)
# stick: left/right 的模式
SCENES = {
    S_BIGWORLD: {
        "left": STICK_WASD, "right": STICK_MOUSE,
        "keys": {
            "jump": ("a", 120),
            "interact": ("x", 150),        # West -> F 采集/交互
            "ride": ("y", 150),            # North -> R 骑乘
            "menu": ("lthumb", 150),       # L3 -> G
            "map": ("start", 200),         # Start -> M
            "cancel": ("back", 600),       # Back -> Escape（长按更稳）
            "rightclick": ("b", 120),      # East -> RButton
            "leftclick": ("rt", 120),      # RT -> LButton
            "dpad_up": ("up", 120),
            "dpad_down": ("down", 120),
            "dpad_left": ("left", 120),
            "dpad_right": ("right", 120),
            "crouch": ("rthumb", 120),     # R3 -> C
            "v": ("rb", 120),              # RB -> V
        }
    },
    S_MAP: {
        "left": STICK_MOUSE, "right": STICK_ARROWS,
        "keys": {
            "click": ("a", 140),           # South -> LButton
            "cancel": ("b", 600),          # East -> Escape 关地图（实测 200ms 太短，需 600ms）
            "zoom_in": ("lt", 300),        # LT -> WheelUp (长按)
            "zoom_out": ("rt", 300),       # RT -> WheelDown (长按)
        }
    },
    S_BATTLE: {
        "left": STICK_MOUSE, "right": STICK_SCROLL,
        "keys": {
            "click": ("a", 120),
            "flee": ("b", 180),            # East -> Escape
            "skill_1": ("up", 120),        # DPadUp -> 1
            "skill_2": ("right", 120),     # DPadRight -> 2
            "skill_3": ("down", 120),      # DPadDown -> 3
            "skill_4": ("left", 120),      # DPadLeft -> 4
            "confirm": ("back", 120),      # Back -> Enter
            "tab": ("start", 120),         # Start -> Tab
        }
    },
    S_HOME: {
        "left": STICK_WASD, "right": STICK_MOUSE,
        "keys": {
            "jump": ("a", 120),
            "interact": ("x", 150),
            "ride": ("y", 150),
            "map": ("start", 200),
            "cancel": ("back", 600),
            "leftclick": ("rt", 120),
        }
    },
    S_PHOTO: {
        "left": STICK_WASD, "right": STICK_MOUSE,
        "keys": {
            "shoot": ("a", 120),           # South -> Space
            "cancel": ("b", 600),          # East -> Escape
            "confirm": ("x", 150),         # West -> Enter
            "up": ("up", 100), "down": ("down", 100),
            "left": ("left", 100), "right": ("right", 100),
            "zoom_in": ("lt", 300),
            "zoom_out": ("rt", 300),
        }
    },
    S_DIALOGUE: {
        "left": STICK_MOUSE, "right": STICK_SCROLL,
        "keys": {
            "click": ("a", 120),
            "cancel": ("b", 600),
            "tab": ("y", 120),             # North -> Tab
            "opt_1": ("up", 100), "opt_3": ("down", 100),
            "opt_4": ("left", 100), "opt_2": ("right", 100),
        }
    },
    S_DECOR: {
        "left": STICK_MOUSE, "right": STICK_SCROLL,
        "keys": {
            "click": ("a", 120),
            "cancel": ("b", 600),
            "tab": ("y", 120),
            "move_up": ("up", 100), "move_down": ("down", 100),
            "move_left": ("left", 100), "move_right": ("right", 100),
        }
    },
    S_PUREMOUSE: {
        "left": STICK_MOUSE, "right": STICK_SCROLL,
        "keys": {"click": ("a", 120), "cancel": ("b", 600)},
    },
}

# 拍照-大世界 / 互动轮盘 复用大世界的摇杆模式
SCENES[S_PHOTO_BW] = SCENES[S_BIGWORLD]
SCENES[S_RPACTION] = SCENES[S_BIGWORLD]


def pad_get(path, timeout=8):
    try:
        return json.loads(urllib.request.urlopen(PAD + path, timeout=timeout).read())
    except Exception:
        return {}


def pad_post(path, payload, timeout=15):
    data = json.dumps(payload).encode()
    req = urllib.request.Request(PAD + path, data=data,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read())
    except Exception as e:
        return {"ok": False, "err": str(e)[:50]}


# ══════════════════════════════════════════════════════════════
# 窗口焦点（必须！）
#
# 虚拟手柄的输入只在游戏窗口有焦点时生效。
# 实测：焦点丢失时所有按键/摇杆静默失效，画面变化为 0 —— 极容易误判为
#      「映射错误」或「游戏不支持」。
#
# 用 AttachThreadInput 合并输入队列 + 临时置顶，可绕过 Windows 前台锁。
# ══════════════════════════════════════════════════════════════

GAME_TITLE_KEY = "洛克王国"
GAME_TITLE_EXCLUDE = ("抓包", "助手")


def find_game_window():
    """找游戏窗口（包含匹配，因为标题可能有尾随空格）。"""
    try:
        import ctypes
        import ctypes.wintypes as wt
    except Exception:
        return 0
    u = ctypes.windll.user32
    found = []

    @ctypes.WINFUNCTYPE(wt.BOOL, wt.HWND, wt.LPARAM)
    def cb(h, lp):
        if u.IsWindowVisible(h):
            n = u.GetWindowTextLengthW(h)
            if n:
                b = ctypes.create_unicode_buffer(n + 1)
                u.GetWindowTextW(h, b, n + 1)
                t = b.value
                if GAME_TITLE_KEY in t and not any(e in t for e in GAME_TITLE_EXCLUDE):
                    found.append(h)
        return True

    u.EnumWindows(cb, 0)
    return found[0] if found else 0


def ensure_game_focus(hwnd=None, tries=8):
    """确保游戏窗口在前台。返回是否成功。"""
    try:
        import ctypes
        import ctypes.wintypes as wt
    except Exception:
        return False
    u = ctypes.windll.user32
    k32 = ctypes.windll.kernel32
    if hwnd is None:
        hwnd = find_game_window()
    if not hwnd:
        return False
    VK_MENU = 0x12
    SWP = 0x0003 | 0x0040
    import time as _t
    for _ in range(tries):
        if u.GetForegroundWindow() == hwnd:
            return True
        if u.IsIconic(hwnd):
            u.ShowWindow(hwnd, 9)
            _t.sleep(0.2)
        fg = u.GetForegroundWindow()
        ft = u.GetWindowThreadProcessId(fg, None)
        tt = u.GetWindowThreadProcessId(hwnd, None)
        cur = k32.GetCurrentThreadId()
        att = []
        for o in (ft, tt):
            if o and o != cur and u.AttachThreadInput(cur, o, True):
                att.append(o)
        try:
            u.SetWindowPos(hwnd, -1, 0, 0, 0, 0, SWP)
            u.SetWindowPos(hwnd, -2, 0, 0, 0, 0, SWP)
            u.BringWindowToTop(hwnd)
            u.SetForegroundWindow(hwnd)
            u.SetActiveWindow(hwnd)
            u.SetFocus(hwnd)
        finally:
            for o in att:
                u.AttachThreadInput(cur, o, False)
        _t.sleep(0.25)
        if u.GetForegroundWindow() == hwnd:
            return True
        u.keybd_event(VK_MENU, 0, 0, 0)
        u.keybd_event(VK_MENU, 0, 2, 0)
        _t.sleep(0.12)
        u.SetForegroundWindow(hwnd)
        _t.sleep(0.25)
    return u.GetForegroundWindow() == hwnd


class SceneOps:
    """按场景自动匹配映射的操作层。"""

    def __init__(self, log=print, verbose=False):
        self.log = log
        self.verbose = verbose
        self._scene = None
        self._last_ok_scene = S_BIGWORLD
        # auto_focus: 每个动作前确保游戏在前台（虚拟手柄只在有焦点时生效）
        self.auto_focus = True
        self._hwnd = None

    # ── 场景 ──────────────────────────────────────────

    def scene(self, refresh=True):
        if not refresh and self._scene:
            return self._scene
        d = pad_get("/scene")
        sc = d.get("scene")
        if sc and d.get("confident"):
            self._scene = sc
            self._last_ok_scene = sc
            return sc
        # 识别失败：沿用上一次成功的场景
        if self.verbose:
            self.log("    [场] 识别失败(%s)，沿用 %s" % (d.get("scene"), self._last_ok_scene))
        return self._last_ok_scene

    def cfg(self, scene=None):
        sc = scene or self.scene()
        return SCENES.get(sc) or SCENES[S_BIGWORLD]

    def stick_mode(self, side="left", scene=None):
        return self.cfg(scene).get(side, STICK_MOUSE)

    def _pre(self):
        """动作前准备：确保焦点（虚拟手柄只在游戏前台时生效）。"""
        if not self.auto_focus:
            return True
        if self._hwnd is None:
            self._hwnd = find_game_window()
        ok = ensure_game_focus(self._hwnd)
        if not ok and self._hwnd:
            # 窗口可能已重建（游戏重启），重新查找
            self._hwnd = find_game_window()
            ok = ensure_game_focus(self._hwnd)
        return ok

    # ── 语义动作 ──────────────────────────────────────

    def can(self, action, scene=None):
        return action in (self.cfg(scene).get("keys") or {})

    def act(self, action, scene=None, ms=None):
        """执行一个语义动作。返回 (ok, 说明)。"""
        sc = scene or self.scene()
        keys = self.cfg(sc).get("keys") or {}
        if action not in keys:
            return False, "场景[%s] 无动作[%s]，可用: %s" % (sc, action, list(keys))
        key, dms = keys[action]
        use = ms if ms is not None else dms
        self._pre()
        r = pad_post("/pad/press", {"keys": key, "ms": use})
        pad_post("/pad/neutral", {})
        if self.verbose:
            self.log("    [动] %s.%s -> %s %dms" % (sc, action, key, use))
        return r.get("ok", False), {"scene": sc, "action": action, "key": key, "ms": use}

    def press_raw(self, key, ms=120):
        """直接按物理键（调试用，绕过场景）。"""
        self._pre()
        r = pad_post("/pad/press", {"keys": key, "ms": ms})
        pad_post("/pad/neutral", {})
        return r.get("ok", False)

    # ── 摇杆 ──────────────────────────────────────────

    def stick(self, lx=0, ly=0, ms=300):
        self._pre()
        r = pad_post("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": ms})
        pad_post("/pad/neutral", {})
        return r.get("ok", False)

    def rstick(self, rx=0, ry=0, ms=300):
        self._pre()
        r = pad_post("/pad/rstick", {"rx": int(rx), "ry": int(ry), "ms": ms})
        pad_post("/pad/neutral", {})
        return r.get("ok", False)

    def trigger(self, side, value=255, ms=300):
        r = pad_post("/pad/trigger", {"side": side, "value": value, "ms": ms})
        pad_post("/pad/neutral", {})
        return r.get("ok", False)

    # ── 高层动作（自动判断场景）──────────────────────

    def map_is_open(self):
        return self.scene() == S_MAP

    def open_map(self, wait_s=2.6, retries=2):
        """打开地图。已在地图则直接返回 True。"""
        if self.map_is_open():
            return True
        for i in range(retries + 1):
            ok, _ = self.act("map")
            if not ok:
                return False
            t0 = time.time()
            while time.time() - t0 < wait_s:
                time.sleep(0.35)
                if self.map_is_open():
                    return True
        return False

    def close_map(self, retries=3, wait_s=1.8):
        """关闭地图。实测 East(b) 需按 600ms 才生效，故带重试。"""
        if not self.map_is_open():
            return True
        for i in range(retries):
            self.act("cancel")
            t0 = time.time()
            while time.time() - t0 < wait_s:
                time.sleep(0.35)
                if not self.map_is_open():
                    if self.verbose:
                        self.log("    [关] 第 %d 次生效" % (i + 1))
                    return True
        return not self.map_is_open()

    def click(self):
        """点击。地图/战斗/剧情用 click，大世界用 leftclick。"""
        sc = self.scene()
        if self.can("click", sc):
            return self.act("click", sc)[0]
        if self.can("leftclick", sc):
            return self.act("leftclick", sc)[0]
        return False

    def cancel(self):
        return self.act("cancel")[0]

    def move_cursor_steps(self, dx, dy, step_ms=300, max_iter=12, tol=15,
                          get_cursor=None, log=None):
        """用左摇杆把光标移动 (dx,dy) 像素（需外部提供 get_cursor 回调闭环）。

        get_cursor: fn() -> (x, y)，返回当前光标客户区坐标。
        无回调时按 1.33 px/ms 开环推算。
        """
        lg = log or self.log
        if self.stick_mode("left") != STICK_MOUSE:
            lg("    [光] 当前场景[%s] 左摇杆不是 Mouse 模式，无法移光标" % self.scene())
            return False
        PX_PER_MS = 1.33   # 实测：满幅 400ms ≈ 520px
        if get_cursor is None:
            ms = min(650, max(90, int(max(abs(dx), abs(dy)) / PX_PER_MS)))
            lx = 32767 if dx > 0 else (-32767 if dx < 0 else 0)
            ly = -32767 if dy > 0 else (32767 if dy < 0 else 0)
            return self.stick(lx, ly, ms)
        for it in range(max_iter):
            cx, cy = get_cursor()
            ex, ey = dx - cx, dy - cy
            if abs(ex) <= tol and abs(ey) <= tol:
                return True
            lx = 32767 if ex > 0 else -32767
            ly = -32767 if ey > 0 else 32767   # ly>0 光标向上
            ms = max(90, min(650, int(max(abs(ex), abs(ey)) / PX_PER_MS)))
            self.stick(lx, ly, ms)
            time.sleep(0.3)
        return False

    def pan_map(self, dx_px, dy_px, log=None):
        """右摇杆平移地图内容。仅地图场景可用。"""
        lg = log or self.log
        if self.stick_mode("right") != STICK_ARROWS:
            lg("    [移] 当前场景[%s] 右摇杆不是 Arrows 模式，无法平移地图" % self.scene())
            return False
        moved = False
        if abs(dx_px) >= 15:
            rx = 32767 if dx_px < 0 else -32767
            ms = min(1500, max(90, int(abs(dx_px) / 0.45)))
            self.rstick(rx, 0, ms)
            lg("    [移] 水平 %.0fpx -> rx=%d %dms" % (dx_px, rx, ms))
            moved = True
        if abs(dy_px) >= 15:
            ry = 32767 if dy_px > 0 else -32767
            ms = min(1500, max(90, int(abs(dy_px) / 0.375)))
            self.rstick(0, ry, ms)
            lg("    [移] 垂直 %.0fpx -> ry=%d %dms" % (dy_px, ry, ms))
            moved = True
        return moved

    # ── 诊断 ──────────────────────────────────────────

    def describe(self):
        sc = self.scene()
        c = self.cfg(sc)
        lines = ["场景: %s" % sc,
                 "  左摇杆: %s" % c.get("left"),
                 "  右摇杆: %s" % c.get("right"),
                 "  动作:"]
        for act in sorted((c.get("keys") or {})):
            k, ms = c["keys"][act]
            lines.append("    %-12s -> %s (%dms)" % (act, k, ms))
        return chr(10).join(lines)


def _demo():
    op = SceneOps(verbose=True)
    print("=== 当前场景能力 ===")
    print(op.describe())

    print()
    print("=== 可用性检查 ===")
    sc = op.scene()
    for a in ("jump", "interact", "map", "cancel", "click", "flee", "zoom_in"):
        print("  %-10s 可用=%s" % (a, op.can(a, sc)))


if __name__ == "__main__":
    _demo()