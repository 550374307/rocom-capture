"""传送流程：开地图 → 定位 → 拖动 → 点击 → 确认。

## 用户给的完整方案（2026-12-04）

原话：「1.按地图按键打开地图（图色、模板匹配、抓包都可以判断是否打开了大地图）
2.此时显示出来的是大地图，如何在地图上确定传送点在屏幕上的坐标，这里我想的是模板匹配，
这个大地图和我们的实时地图的底图是一致的，我们打开地图是先通过识图或者模板匹配一类的手段，
判断出当前地图的具体位置，滑动到我们目标传送点，然后点击传送点，然后点击传送控件
（正常情况下，打开的地图都会是玩家所在区块附近，如果地图放大的，可以通过模板匹配定位出当前位置，
然后对比我们的实时地图，找到我们目标传送点。然后通过对比我们的地图底图确认地图缩放倍率，
在同缩放倍率下通过我们的地图计算出要如何拖动才能拖动到目标传送点到屏幕附近。
如何就是想办法点击到传送点，然后屏幕就会出现传送字样，然后点击就能传送了）」

## 拆解成本实现的步骤

### 我们的优势：底图投影已知

服务端已经把世界坐标投影到底图归一化坐标 (u,v)：
    u = (x - ox) / side    v = (y - oy) / side
    卡洛西亚大陆(10003): ox=306000, oy=408000, side=408000

所以「目标传送点的底图坐标」是**已知的**，不需要图像识别去找它。
需要识别的是**当前视口在底图上的位置与缩放**。

### 步骤

1. **确认地图已打开**
   优先：`GET /scene` 返回 Map 类场景（UI 锚点模板匹配，已有实现）。
   退路：全屏找地图边框特征。

2. **定位当前视口**（关键一步）
   打开地图时，玩家所在位置居中。所以：
     - 读 `/api/script/position` 拿玩家 (x,y) → 换算 (u,v)
     - 假定玩家在屏幕中心（游戏默认行为）
     - 于是得到「底图 (u,v) → 屏幕 (cx,cy)」的锚点

3. **标定缩放倍率**
   需要知道「底图多少像素 = 屏幕多少像素」。
   方法 A（推荐）：用底图上两个已知地标的屏幕距离反算。
   方法 B：地图有缩放级别，先在固定级别下测一次。
   → **这一步必须实测**，代码里留了 `scale_px_per_uv` 参数。

4. **计算拖动量**
   目标屏幕位置 = 中心 + (target_uv - player_uv) * scale
   若目标超出屏幕安全区，则拖动地图（left_stick 在地图里是 Mouse 模式，
   或者按用户方案用拖拽），拖动后再重新定位。

5. **点击传送点**
   在目标屏幕坐标上：移动虚拟鼠标 → `a`（=LButton）点击。
   点击后屏幕出现「传送」控件，再点一次确认。

6. **验证**
   轮询 `/api/script/position`，场景或坐标变化 = 传送成功。

## 当前实现状态

本模块实现了 1/2/4/5/6 的**框架与计算**，
第 3 步的 `scale_px_per_uv` 与鼠标移动方式**需要实测填值**。
代码不会假装能跑 —— 缺参数时会明确返回「需标定」。
"""

import json
import math
import ssl
import time
import urllib.request

BASE = "https://192.168.5.222:4939"
PAD = "http://127.0.0.1:8765"
CTX = ssl._create_unverified_context()

# 底图投影参数（与 internal/gamedata/map.go 一致）
MAP_PROJ = {
    10003: {"ox": 306000, "oy": 408000, "side": 408000},
}

# 键位（WeGame 大世界/地图）
KEY_MAP = "start"      # 大世界 Start -> M
KEY_CLICK = "a"        # 地图 South -> LButton
KEY_CANCEL = "back"    # Back -> Escape
KEY_UP = "up"
KEY_DOWN = "down"
KEY_LEFT = "left"
KEY_RIGHT = "right"

# ── 需要实测标定的参数 ───────────────────────────────
# 底图 1.0 个 uv 单位对应屏幕多少像素（在默认缩放级别下）。
# 标定方法：开地图，读玩家 uv，找一个已知地标（如传送点图标）点击它，
# 记录点击成功的屏幕坐标，用两点距离 / uv 距离反算。
SCALE_PX_PER_UV = None     # TODO(标定) 例：4096.0（若底图 4096px 铺满屏幕）

# 屏幕中心（地图打开时玩家在此）
SCREEN_CENTER = None       # TODO(标定) 例：(1280, 720)

# 安全区：目标超出这个范围就先拖动
SAFE_MARGIN_PX = 200


def api(path, timeout=8):
    return json.loads(urllib.request.urlopen(BASE + path, context=CTX, timeout=timeout).read())


def pad(path, payload=None, timeout=8):
    data = json.dumps(payload or {}).encode()
    req = urllib.request.Request(PAD + path, data=data,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read())
    except Exception as e:
        return {"ok": False, "err": str(e)[:50]}


def press(key, ms=120):
    return pad("/pad/press", {"keys": key, "ms": ms})


def stick(lx, ly, ms):
    return pad("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": int(ms)})


def neutral():
    return pad("/pad/neutral", {})


def world_to_uv(x, y, scene_res=10003):
    """世界坐标 -> 底图归一化坐标 (u, v)。"""
    pr = MAP_PROJ.get(scene_res)
    if not pr:
        return None, None
    u = (x - pr["ox"]) / pr["side"]
    v = (y - pr["oy"]) / pr["side"]
    return u, v


def is_map_open():
    """地图是否已打开。优先用场景识别（模板匹配）。"""
    try:
        d = json.loads(urllib.request.urlopen(PAD + "/scene", timeout=6).read())
        sc = (d.get("scene") or "").lower()
        if "map" in sc or "地图" in sc:
            return True, sc
        return False, sc or "unknown"
    except Exception as e:
        return None, "识别失败:" + str(e)[:30]


def open_map(wait_s=2.0):
    """按地图键并确认打开。"""
    press(KEY_MAP, 200)
    t0 = time.time()
    while time.time() - t0 < wait_s + 2.0:
        ok, sc = is_map_open()
        if ok:
            return True, sc
        time.sleep(0.4)
    return False, "地图未打开"


def close_map():
    press(KEY_CANCEL, 200)
    time.sleep(0.5)


def locate_viewport(acc):
    """定位视口：返回 (player_uv, center_px, scale)。

    地图打开时玩家居中，所以 player_uv <-> center_px 是一对锚点。
    scale 未知时返回 None（需标定）。
    """
    pos = api("/api/script/position?account=" + acc)
    if not pos or not pos.get("x"):
        return None, None, None
    u, v = world_to_uv(pos["x"], pos["y"], pos.get("sceneResId") or 10003)
    return (u, v), SCREEN_CENTER, SCALE_PX_PER_UV


def uv_to_screen(target_uv, player_uv, center_px, scale):
    """底图 (u,v) -> 屏幕像素坐标。"""
    if not all([target_uv, player_uv, center_px, scale]):
        return None
    du = target_uv[0] - player_uv[0]
    dv = target_uv[1] - player_uv[1]
    sx = center_px[0] + du * scale
    sy = center_px[1] + dv * scale
    return int(sx), int(sy)


def nearest_teleport_uv(acc, target_xy):
    """找离目标世界坐标最近的传送点，返回 (teleport_dict, uv)。"""
    try:
        ts = api("/api/script/teleports?account=" + acc, timeout=12)
    except Exception:
        return None, None
    if not ts:
        return None, None
    best = None
    for t in ts:
        d = math.hypot(t["x"] - target_xy[0], t["y"] - target_xy[1])
        if best is None or d < best[0]:
            best = (d, t)
    if not best:
        return None, None
    t = best[1]
    u, v = t.get("u"), t.get("v")
    if u is None or v is None:
        u, v = world_to_uv(t["x"], t["y"], t.get("sceneResId") or 10003)
    return t, (u, v)


def teleport_to(acc, target_xy, log=print, ctl=None):
    """完整传送流程。返回 (成功, 说明)。

    缺标定参数时直接返回「需标定」，不假装能跑。
    """
    if SCALE_PX_PER_UV is None or SCREEN_CENTER is None:
        return False, ("需标定：SCALE_PX_PER_UV 与 SCREEN_CENTER 未设置。"
                       "标定方法见本文件头部注释（用已知地标反算）。")

    if ctl is not None and not ctl.check():
        return False, "用户停止"

    # 1) 找最近传送点
    tp, tuv = nearest_teleport_uv(acc, target_xy)
    if not tp:
        return False, "无可用传送点"
    log("    [传] 目标传送点 %s @uv(%.4f,%.4f)" % (tp.get("name") or tp.get("cfgId"), tuv[0], tuv[1]))

    # 2) 开地图
    ok, sc = open_map()
    if not ok:
        return False, "开地图失败: " + str(sc)
    log("    [传] 地图已打开（识别为 %s）" % sc)

    try:
        # 3) 定位视口
        puv, center, scale = locate_viewport(acc)
        if not puv:
            return False, "读不到玩家位置"
        log("    [传] 玩家 uv(%.4f,%.4f) 中心 %s 比例 %s" % (puv[0], puv[1], center, scale))

        # 4) 算目标屏幕坐标
        sp = uv_to_screen(tuv, puv, center, scale)
        if not sp:
            return False, "坐标换算失败"
        log("    [传] 目标屏幕坐标 %s" % (sp,))

        # 5) 点击（鼠标模式：地图里 left_stick 控制光标）
        # 注意：这一步的具体手法待实测（见文件头「待标定」）
        return False, ("已算到屏幕坐标 %s，但『移动鼠标到该像素并点击』的手法待标定。"
                       "地图里 left_stick 是 Mouse 模式，需要实测 sens 与位移的换算。" % (sp,))
    finally:
        pass


def report(acc):
    """打印传送能力现状。"""
    print("=== 传送能力现状 ===")
    print("  底图投影:", "已知" if MAP_PROJ else "缺")
    print("  缩放标定:", SCALE_PX_PER_UV if SCALE_PX_PER_UV else "未标定")
    print("  屏幕中心:", SCREEN_CENTER if SCREEN_CENTER else "未标定")
    tp, tuv = nearest_teleport_uv(acc, (433000, 709000))
    if tp:
        print("  最近传送点: %s (%d,%d) uv=(%.4f,%.4f)" % (
            tp.get("name") or tp.get("cfgId"), tp["x"], tp["y"], tuv[0], tuv[1]))
    ok, sc = is_map_open()
    print("  地图当前:", sc if ok is not None else "识别不可用")


if __name__ == "__main__":
    report("UID:436266821")