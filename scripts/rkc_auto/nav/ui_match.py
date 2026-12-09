"""权威 UI 元素识别 —— 用 ui_assets_work 的抠图素材做模板匹配。

2026-12-09。用户指出:

> 「我们能导出素材的话，为啥要自己去处理呢？用权威素材不好吗？」

## 素材来源

F:/Portable/ui_assets_work/
  final/       149 个 RGBA 抠图素材（透明背景，与账号无关）
  ui_specs/    12 个 JSON，每份含该界面的全部元素边界框

规格格式::
    {"source": "主页", "elements": [
        {"name": "关闭", "mode": "light", "box": [1762,73,1818,129]},
        ...
    ]}

box 是 [x0,y0,x1,y1]，坐标系 1920x1080。

## 实测匹配分（1920x1080 实机截图）

左侧竖排菜单（静态，最可靠）::

    好友     0.9985      邮箱     0.9983
    S5赛季   0.9863      皮卡时装 0.9859
    商城     0.9849      音乐     0.9839
    教学     0.9832      名片     0.9796

右侧轮盘图标（有呼吸动画，略低但可用）::

    任务     0.8122      地图     0.8255
    魔法师手册 0.8756     精灵     0.7555

关闭按钮 0.9927 —— 适合作「界面是否打开」的判据。

## 为什么左菜单分更高

右侧 6 个图标有动态光效（呼吸/浮动），模板是静态帧；
左侧竖排按钮是纯静态图标。用户说明:

> 「图标在游戏里部分图标拥有动态效果。但是基础控件的静态且一致的。」

## 用法

    from rkc_auto.nav import ui_match as UM
    r = UM.best_match(shot_bgr, "关闭")
    if r and r["score"] > 0.9:
        print("轮盘菜单已打开")

    # 列出某界面的全部命中
    hits = UM.match_spec(shot_bgr, "主页", min_score=0.7)
"""

import json
import os

import cv2
import numpy as np

# 素材根目录（Windows 本机）
# 素材根目录（Windows 本机），两个来源互补：
#
#   ui_assets_work        11 类界面 149 元素，处理后成品（实测 0.98~0.99）
#                         final/<界面>-<元素>.png + ui_specs/<界面>.json
#
#   child-session-client  27 类界面，覆盖更广（含任务/图鉴/精灵盒子/活动）
#                         templates/s_XXXX/_root/<元素>.png + ui_specs/<界面>.json
#                         实测任务界面 1.0000 / 0.9952 / 0.9921 完美命中
#
# 优先 ui_assets_work（已处理），没有再退回 child-session-client。
ASSET_ROOT = "F:/Portable/ui_assets_work"
ASSET_ROOT2 = "F:/child-session-client/assets"

# child-session-client 的场景 ID（scenes.json）
SCENE_ID_MAP = {
    "s_0001": "任务", "s_0002": "剧情对话", "s_0003": "图鉴",
    "s_0004": "地图", "s_0005": "大世界", "s_0006": "大世界-乘骑精灵",
    "s_0007": "大世界-飞行", "s_0008": "家园室内", "s_0009": "战斗界面-技能",
    "s_0010": "战斗界面-捕捉", "s_0011": "战斗界面-更换",
    "s_0012": "战斗界面-背包", "s_0013": "拍照", "s_0014": "活动-探索",
    "s_0015": "活动-推荐", "s_0016": "精灵盒子", "s_0017": "精灵编队页面",
    "s_0018": "背包", "s_0019": "赛季手册-S5",
}


# 缓存
_TPL = {}
_SPEC = {}


def _paths():
    return (os.path.join(ASSET_ROOT, "final"),
            os.path.join(ASSET_ROOT, "ui_specs"))


def _paths2(ui_name):
    """child-session-client 的路径。返回 (tpl_dir, spec_path) 或 (None, None)。"""
    import glob as _g
    sid = None
    for k, v in SCENE_ID_MAP.items():
        if v == ui_name:
            sid = k
            break
    if not sid:
        return None, None
    spec = os.path.join(ASSET_ROOT2, "ui_specs", ui_name + ".json")
    if not os.path.exists(spec):
        return None, None
    # 模板在 templates/<sid>/_root/ 或 templates/<sid>/UI/
    dirs = []
    for sub in ("_root", "UI"):
        d = os.path.join(ASSET_ROOT2, "templates", sid, sub)
        if os.path.isdir(d):
            dirs.append(d)
    if not dirs:
        return None, None
    return dirs, spec


def load_spec(ui_name):
    """读某界面的元素规格。返回 [(name, box), ...]。"""
    if ui_name in _SPEC:
        return _SPEC[ui_name]
    _fin, spec_dir = _paths()
    p = os.path.join(spec_dir, ui_name + ".json")
    if not os.path.exists(p):
        # 回退到 child-session-client
        _dirs, p2 = _paths2(ui_name)
        if not p2 or not os.path.exists(p2):
            return []
        p = p2
    d = json.load(open(p, encoding="utf-8"))
    out = []
    for e in d.get("elements") or []:
        b = e.get("box") or []
        if len(b) >= 4:
            out.append({
                "name": e.get("name", ""),
                "mode": e.get("mode", ""),
                "box": b,
                "cx": e.get("cx", (b[0] + b[2]) // 2),
                "cy": e.get("cy", (b[1] + b[3]) // 2),
            })
    _SPEC[ui_name] = out
    return out


def load_tpl(ui_name, elem_name):
    """读抠好的 RGBA 素材，返回 (bgr, mask)。"""
    key = (ui_name, elem_name)
    if key in _TPL:
        return _TPL[key]
    fin, _sd = _paths()
    p = os.path.join(fin, "%s-%s.png" % (ui_name, elem_name))
    if not os.path.exists(p):
        # 回退到 child-session-client
        dirs, _sp = _paths2(ui_name)
        found = None
        if dirs:
            for d in dirs:
                for cand in ("%s.png" % elem_name, "_root_%s.png" % elem_name):
                    fp = os.path.join(d, cand)
                    if os.path.exists(fp):
                        found = fp
                        break
                if found:
                    break
        if not found:
            _TPL[key] = None
            return None
        p = found
    t = cv2.imread(p, cv2.IMREAD_UNCHANGED)
    if t is None:
        _TPL[key] = None
        return None
    if t.ndim == 3 and t.shape[2] == 4:
        bgr = t[:, :, :3]
        m = ((t[:, :, 3] > 128).astype(np.uint8)) * 255
        if int(m.sum()) == 0:
            _TPL[key] = None
            return None
        _TPL[key] = (bgr, m)
    else:
        _TPL[key] = (t, None)
    return _TPL[key]


# 规格坐标 -> 本机截图的固定偏移（2026-12-09 实测）
#
# ui_assets_work 的源截图顶部比本机游戏窗口多约 39px（窗口标题栏）。
# 用 16 个元素全图匹配反推：左侧竖排 9 个 dy 恒定 -38~-40。
# 不应用这个偏移，限定区域搜索会失败（0.9966 -> 0.3457）。
SPEC_DX = 3
SPEC_DY = -39


def best_match(shot_bgr, elem_name, ui_name="主页", use_spec_box=True,
               pad_px=45):
    """在截图里找某个元素。返回 {score, x, y, w, h} 或 None。

    use_spec_box: 用 ui_specs 里的 box 限定搜索区域。
      · 全图匹配单次 270ms（1920x1080 上滑动窗口）
      · 限定到 box+pad 后通常 <20ms，快 15 倍以上
      · 这是「已知界面 + 已知元素位置」的场景，限定区域完全够用
    """
    tpl = load_tpl(ui_name, elem_name)
    if tpl is None:
        return None
    bgr, m = tpl
    h, w = bgr.shape[:2]

    # 限定搜索区域
    ox = oy = 0
    region = shot_bgr
    if use_spec_box:
        spec = {e["name"]: e for e in load_spec(ui_name)}
        e = spec.get(elem_name)
        if e:
            b = e["box"]
            x0 = max(0, int(b[0]) + SPEC_DX - pad_px)
            y0 = max(0, int(b[1]) + SPEC_DY - pad_px)
            x1 = min(shot_bgr.shape[1], int(b[2]) + SPEC_DX + pad_px)
            y1 = min(shot_bgr.shape[0], int(b[3]) + SPEC_DY + pad_px)
            if x1 - x0 >= w and y1 - y0 >= h:
                region = shot_bgr[y0:y1, x0:x1]
                ox, oy = x0, y0

    try:
        if m is not None:
            res = cv2.matchTemplate(region, bgr, cv2.TM_CCOEFF_NORMED, mask=m)
        else:
            res = cv2.matchTemplate(region, bgr, cv2.TM_CCOEFF_NORMED)
    except Exception:
        return None
    res = np.nan_to_num(res, nan=-1.0, posinf=-1.0, neginf=-1.0)
    _, mx, _, mr = cv2.minMaxLoc(res)
    return {"score": float(mx), "x": int(mr[0]) + ox, "y": int(mr[1]) + oy,
            "w": int(w), "h": int(h)}


def match_spec(shot_bgr, ui_name="主页", min_score=0.70, use_spec_box=True, pad_px=45):
    """匹配某界面的全部元素。返回按分数降序的列表。"""
    out = []
    for e in load_spec(ui_name):
        r = best_match(shot_bgr, e["name"], ui_name, use_spec_box=use_spec_box, pad_px=pad_px)
        if r and r["score"] >= min_score:
            r["name"] = e["name"]
            r["spec_cx"] = e["cx"]
            r["spec_cy"] = e["cy"]
            out.append(r)
    out.sort(key=lambda x: -x["score"])
    return out


def is_lobby_menu(shot_bgr):
    """判断轮盘菜单是否打开。

    判据: 「关闭」按钮 + 左侧至少 3 个菜单项同时命中。
    关闭按钮在轮盘展开时出现在 (1767,35)，大世界时不在该位置。
    """
    close = best_match(shot_bgr, "关闭")
    if not close or close["score"] < 0.90:
        return False, close["score"] if close else 0.0
    hits = match_spec(shot_bgr, "主页", min_score=0.90)
    static_hits = [h for h in hits
                   if h["spec_cx"] < 600]     # 左侧竖排区
    return len(static_hits) >= 3, close["score"]

def classify_ui(shot_bgr, min_strong=2, min_score=0.93):
    """判断当前是哪个界面。返回 (界面名, 置信度, 命中明细)。

    **优先用 ui_match 而不是 /scene 接口** —— 实测 /scene 在同一画面上
    会报「剧情对话」/「战斗界面-技能」/None，三次全错；本判据三次全对。

    顺序: 轮盘菜单 -> 各界面强命中 -> 大世界 -> 未知
    """
    # 1. 轮盘菜单（关闭按钮最可靠，实测 0.9966）
    r = best_match(shot_bgr, "关闭", "主页")
    if r and r["score"] >= 0.90:
        return "轮盘菜单", r["score"], ["关闭"]

    # 2. 各界面（ui_assets_work 优先，child-session 补充）
    best = (None, 0.0, 0, [])
    UI_LIST = ("地图", "背包", "精灵", "任务", "拍照", "赛季手册", "图鉴",
               "互动轮盘", "家园室内", "家具装修", "剧情对话", "战斗")
    for spec in UI_LIST:
        try:
            hits = match_spec(shot_bgr, spec, min_score=min_score)
        except Exception:
            continue
        strong = [h for h in hits if h["score"] >= min_score]
        if len(strong) > best[2]:
            best = (spec, strong[0]["score"] if strong else 0.0, len(strong),
                    [h["name"] for h in strong[:3]])

    if best[2] >= min_strong:
        return best[0], best[1], best[3]

    # 3. 大世界（HUD 元素兜底）
    try:
        w = match_spec(shot_bgr, "大世界", min_score=0.85)
        if len(w) >= 2:
            return "大世界", w[0]["score"], [h["name"] for h in w[:3]]
    except Exception:
        pass

    # 4. 不硬猜
    return "未知全屏界面", 0.0, []