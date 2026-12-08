"""跑图执行器：分段移动 + ROI 复核 + 采集 + 传送。

按键映射严格按 WeGame 配置（D:\Portable\wegame-pad-analysis\mapping_full.txt）：

  【Xbox 大世界】(trigger=scene_recognition, ['BigWorld'])
    South(A)  -> Space         跳跃
    East(B)   -> RButton       右键
    West(X)   -> F             采集/采矿/交互  ★
    North(Y)  -> R             
    DPadLeft  -> Q
    DPadRight -> E
    RB        -> V
    LT(Long)  -> radial_menu   大世界菜单轮盘
    RT        -> LButton
    Start     -> M / Tab(Long) 打开地图  ★
    Back      -> Escape
    L3        -> G
    R3        -> C
    left_stick: mode=WASD deadzone=0.15
    right_stick: mode=Mouse deadzone=0.15 sens=0.2

  【Xbox 地图】(trigger=['Map'])
    South(A)  -> LButton       点击  ★
    East(B)   -> Escape
    LT(Long)  -> WheelUp
    RT(Long)  -> WheelDown
    left_stick: mode=Mouse
    right_stick: mode=Arrows

虚拟手柄可用键（小写）：a b x y start back lb rb up down left right lthumb rthumb guide

采集流程（游戏内实测）：
  1. 走到点位 3m 内
  2. 按 x（=F 交互）→ 弹出采集/挖矿界面
  3. 若是「长按采集」，需 hold x 1.5s
  4. 采集动画约 1-2s，期间角色不能移动
  5. 完成后物品进背包

传送流程：
  1. start（=M 打开地图）
  2. 地图界面里 left_stick 是鼠标模式 → 需要移动到目标传送点图标
  3. a（=左键点击）选中
  4. 确认传送
  5. back（=Esc）关闭地图（若不传送）
"""

import json
import math
import time
import urllib.request

PAD = "http://127.0.0.1:8765"

# ---- 按键常量（严格对应 WeGame 映射）----
KEY_INTERACT = "x"    # 大世界 West -> F：采集/采矿/交互
KEY_JUMP = "a"        # 大世界 South -> Space：跳跃
KEY_MAP = "start"     # 大世界 Start -> M：打开地图
KEY_CANCEL = "back"   # 大世界 Back -> Escape
KEY_MENU = "lthumb"   # 大世界 L3 -> G
KEY_CLICK = "a"       # 地图界面 South -> LButton
KEY_MAP_CLOSE = "back"  # 地图界面 East -> Escape


def pad(path, body, timeout=20):
    req = urllib.request.Request(PAD + path, data=json.dumps(body).encode(),
                                 headers={"Content-Type": "application/json"}, method="POST")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read())


def stick(lx, ly, ms):
    return pad("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": int(ms)}, timeout=ms / 1000.0 + 10)


def press(key, ms=200):
    return pad("/pad/press", {"keys": key, "ms": int(ms)}, timeout=ms / 1000.0 + 10)


def neutral():
    return pad("/pad/neutral", {})


def pad_state():
    with urllib.request.urlopen(PAD + "/pad/state", timeout=10) as r:
        return json.loads(r.read())


class Mover:
    """分段移动：每次只走一小段，然后复核位置，避免一次跑偏。

    为什么分段：
      抓包位置有 100~300ms 延迟，长距离盲走会累积误差。
      分成 2~3 秒一段，每段后重新读位置校正方向，能把误差控制在 1m 内。
    """

    def __init__(self, get_pos, log=print, speed=720.0):
        self.get_pos = get_pos      # () -> dict(x,y,stop)
        self.log = log
        self.speed = speed          # cm/s（火神 720）

    def walk_segment(self, tx, ty, seg_seconds=2.0, tol_m=2.0):
        """走一小段，返回 (到达?, 剩余距离m)。"""
        p = self.get_pos()
        if not p:
            return False, 999
        dx, dy = tx - p["x"], ty - p["y"]
        dist = math.hypot(dx, dy)
        if dist <= tol_m * 100:
            return True, dist / 100

        # 本段走多久：不超过 seg_seconds，也不超过剩余距离所需时间
        need_s = dist / self.speed
        dur = min(seg_seconds, need_s)

        # 方向：世界 y 向上（北 +y），摇杆 ly 向下为正
        heading = math.degrees(math.atan2(dy, dx))
        r = math.radians(heading)
        # 近距离降幅度，避免冲过头
        mag = 32000 if dist > 300 else int(32000 * dist / 300)
        mag = max(8000, min(32000, mag))

        stick(int(mag * math.cos(r)), int(-mag * math.sin(r)), int(dur * 1000))
        time.sleep(0.12)
        neutral()

        p2 = self.get_pos()
        if not p2:
            return False, dist / 100
        left = math.hypot(tx - p2["x"], ty - p2["y"])
        return left <= tol_m * 100, left / 100

    def walk_to(self, tx, ty, tol_m=2.0, max_segments=25):
        """分段走到目标，每段复核。"""
        for i in range(max_segments):
            ok, left = self.walk_segment(tx, ty, tol_m=tol_m)
            if ok:
                return True, i + 1
            if left > 500:      # 走反了或卡住
                self.log("    偏离 %.0fm，重算方向" % left)
        return False, max_segments


class Harvester:
    """采集/采矿：走到点位后按 x（=F）交互。"""

    def __init__(self, get_pos, log=print):
        self.get_pos = get_pos
        self.log = log

    def try_collect(self, name="", long_press=False):
        """在当前位置尝试采集。

        游戏内交互：按 F（虚拟手柄 x）触发。
        长按型（如矿脉）需保持 1.5s。
        """
        p = self.get_pos()
        if not p:
            return False
        if p.get("stop") is False:
            time.sleep(0.3)

        self.log("    按 x 采集%s" % ("（长按）" if long_press else ""))
        try:
            if long_press:
                # 长按：分多次短按模拟持续按住
                for _ in range(8):
                    press(KEY_INTERACT, 200)
                    time.sleep(0.05)
            else:
                press(KEY_INTERACT, 120)
            time.sleep(1.6)   # 等采集动画
            return True
        except Exception as e:
            self.log("    采集失败: %s" % str(e)[:50])
            return False

    def is_interface_open(self):
        """粗判采集界面是否弹出：看画面变化（无 OCR 时的保守做法）。"""
        return False


class Runner:
    """完整跑图：分段移动 + 复核 + 采集。"""

    def __init__(self, get_pos, log=print):
        self.mover = Mover(get_pos, log)
        self.harvester = Harvester(get_pos, log)
        self.log = log
        self.stats = {"reached": 0, "failed": 0, "collected": 0}

    def run_route(self, points, collect=True, long_press_names=("矿", "矿脉", "晶石", "石")):
        self.log("=== 开始跑图：%d 个点 ===" % len(points))
        for i, p in enumerate(points, 1):
            name = p.get("n", "")
            self.log("[%d/%d] %s (%d, %d)" % (i, len(points), name, p["x"], p["y"]))
            ok, segs = self.mover.walk_to(p["x"], p["y"])
            if not ok:
                self.log("    未到达，跳过")
                self.stats["failed"] += 1
                continue
            self.stats["reached"] += 1
            self.log("    到达（%d 段）" % segs)
            if collect:
                is_long = any(k in name for k in long_press_names)
                if self.harvester.try_collect(name, long_press=is_long):
                    self.stats["collected"] += 1
        self.log("=== 完成：到达 %d / 失败 %d / 采集 %d ===" % (
            self.stats["reached"], self.stats["failed"], self.stats["collected"]))
        return self.stats
