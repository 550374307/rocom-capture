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
ASSET_ROOT = "F:/Portable/ui_assets_work"

# 规格坐标 -> 本机截图的固定偏移（2026-12-09 实测）
#
# ui_assets_work 的源截图顶部比本机游戏窗口多约 39px（窗口标题栏），
# 横向多约 3px。用 16 个元素全图匹配反推得出：
#
#   左侧竖排 9 个元素: dx 中位 +3, dy 恒定 -38~-40
#   顶部资源条/关闭  : dy -38~-41
#   右侧轮盘图标     : 偏移不规律（有呼吸动画，坐标本身在动）
#
# 所以只对静态元素用固定偏移；动态元素靠 pad_px 放宽搜索区。
SPEC_DX = 3
SPEC_DY = -39

# 缓存
_TPL = {}
_SPEC = {}


def _paths():
    return (os.path.join(ASSET_ROOT, "final"),
            os.path.join(ASSET_ROOT, "ui_specs"))


def load_spec(ui_name):
    """读某界面的元素规格。返回 [(name, box), ...]。"""
    if ui_name in _SPEC:
        return _SPEC[ui_name]
    _fin, spec_dir = _paths()
    p = os.path.join(spec_dir, ui_name + ".json")
    if not os.path.exists(p):
        return []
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
        _TPL[key] = None
        return None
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


def match_spec(shot_bgr, ui_name="主页", min_score=0.70):
    """匹配某界面的全部元素。返回按分数降序的列表。"""
    out = []
    for e in load_spec(ui_name):
        r = best_match(shot_bgr, e["name"], ui_name)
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
