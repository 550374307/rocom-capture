"""传送工具：开地图 → 选传送点 → 确认。

实测（2026-12-04）：
  start 键（WeGame 大世界 Start -> M）能打开地图，场景识别为「地图」，hit=0.47
  地图界面 left_stick 是 Mouse 模式（推杆 = 移动鼠标光标）
  South(a) -> LButton 是左键点击
  East(b) -> Escape 关闭地图

地图上的传送点图标：
  魔力之源 = 蓝色水滴形（见 map_open.png）
  已解锁的亮色，未解锁的灰色

坐标换算（已实测）：
  u = (x - 306000) / 408000
  v = (y - 408000) / 408000
  地图底图 4096x4096，屏幕显示区域需按窗口尺寸缩放
"""
import json
import math
import sys
import time

sys.path.insert(0, r"D:\Portable\rkc_ctl")
from runner3 import api, pos, ensure_focus  # noqa: E402
from rkcctl import client  # noqa: E402
from rkcctl.knowledge import KeyMap  # noqa: E402

ACC = "UID:3620757"
K = KeyMap.BIGWORLD
KM = KeyMap.MAP


def scene():
    """当前场景（0.5s 级）。"""
    try:
        import urllib.request
        with urllib.request.urlopen("http://127.0.0.1:8765/scene", timeout=20) as r:
            return json.loads(r.read()).get("scene")
    except Exception:
        return None


def open_map(timeout_s=5):
    """打开地图。返回是否成功。"""
    ensure_focus()
    client.press(K["map"][0], 300)
    t0 = time.time()
    while time.time() - t0 < timeout_s:
        if scene() == "地图":
            return True
        time.sleep(0.4)
    return False


def close_map():
    """关闭地图。"""
    ensure_focus()
    client.press(KM["close"][0], 300)
    time.sleep(0.8)
    return scene() != "地图"


def move_cursor(dx, dy, ms=400):
    """地图界面移动鼠标光标（left_stick 是 Mouse 模式）。"""
    ensure_focus()
    client.stick(int(dx), int(dy), ms)
    time.sleep(0.15)
    client.neutral()
    time.sleep(0.3)


def click():
    """地图界面左键点击。"""
    ensure_focus()
    client.press(KM["click"][0], 200)
    time.sleep(0.5)


def teleports():
    """已解锁传送点列表。"""
    t = api("/api/script/teleports?account=" + ACC, timeout=10)
    return t if isinstance(t, list) else []


def nearest_teleport(x=None, y=None, npc_id=None):
    """找最近的传送点。

    npc_id: 60280=魔力之源（实测 44 个）
    """
    p = pos() if x is None else {"x": x, "y": y}
    if not p:
        return None
    ts = teleports()
    if npc_id is not None:
        ts = [t for t in ts if t.get("npcId") == npc_id]
    if not ts:
        return None
    ts.sort(key=lambda t: math.hypot(t["x"] - p["x"], t["y"] - p["y"]))
    return ts[0]


def goto_teleport_near(target_x, target_y, npc_id=60280):
    """传送到离目标最近的传送点（完整流程，未实测到点击坐标）。

    当前实现只做到「打开地图 + 算出目标在屏幕的位置」，
    实际点击需要把 u/v 映射到屏幕像素——这一步需要实测校准。
    """
    tp = nearest_teleport(target_x, target_y, npc_id)
    if not tp:
        return False, "无可用传送点"
    if not open_map():
        return False, "地图打不开"

    # 传送点的 u/v（相对底图归一化）
    u, v = tp.get("u"), tp.get("v")
    if u is None or v is None:
        close_map()
        return False, "传送点缺 u/v"

    return True, {
        "teleport": tp,
        "uv": (u, v),
        "note": "地图已打开；把 (u,v) 映射到屏幕坐标后移动鼠标点击即可，这一步待校准",
    }


def report():
    """打印传送能力现状。"""
    ts = teleports()
    print("传送点总数:", len(ts))
    if ts:
        from collections import Counter
        c = Counter(t.get("npcId") for t in ts)
        print("npc 分布 top5:", dict(c.most_common(5)))
        p = pos()
        if p:
            near = nearest_teleport(p["x"], p["y"])
            print("距玩家最近: cfg=%s npc=%s (%.0f,%.0f) %.0fm" % (
                near.get("cfgId"), near.get("npcId"), near["x"], near["y"],
                math.hypot(near["x"] - p["x"], near["y"] - p["y"]) / 100))
    print()
    print("实测能力:")
    print("  ✓ start 键能打开地图（场景识别确认）")
    print("  ✓ 地图界面 left_stick = Mouse 模式")
    print("  ✓ a = 左键点击，b = Esc 关闭")
    print("  ✗ u/v → 屏幕像素的映射未校准（需要截图定位图标实际位置）")
