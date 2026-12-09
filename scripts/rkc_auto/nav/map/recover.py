"""清理现场环境 —— 所有游戏操作的前置。

2026-12-09。用户提出:

> 「你在某个功能运行前要保证现场环境能运行；例如传送，你要在大世界才能
>   打开地图进行传送…你有时候因为测试脚本中断或者是什么原因，会导致按键
>   打开一些不在计划内的菜单，这个时候你就要依次按返回退出到大世界为止。
>   这个应该叫清理现场环境？」

## 设计要点

1. **这是前置关口，不是事后补救。** 每个涉及输入的流程入口都调一次。
2. **未知场景也要处理。** /scene 只认 9 种，轮盘菜单/战报/背包等
   都会返回 None。对 None 不能「等」——要主动按返回键试。
3. **按到为止，但要有上限。** 最多 N 轮，防止无限循环。
4. **判据是场景真的变回大世界**，不是「按了就完事」。

## 场景清单（GET /scenes，9 种）

    大世界      目标状态
    地图        按 b 关（实测 back 关不掉）
    战斗        逃跑（flee_once）
    剧情对话    按 back
    纯鼠标      按 back（菜单/轮盘类，识别常报 None）
    拍照        按 back
    家园室内    算可用（比大世界窄，但能移动）
    家具装修    按 back
    互动轮盘    按 back

## 未知场景（None）

实测案例（2026-12-09）: 角色停在轮盘菜单，/scene 返回 None，
hit_ratio=0.25 confident=False。此时按 back 即可回大世界。
所以对未知场景的策略是**依次试退出键**，而不是干等。

## 短按常量

mapping_full.txt: Start -> M / Tab(LongPress)

之前 teleport_v4 用 240ms、teleport_flow 用 200ms、teleport_quick 用 320ms，
实测都会触发长按映射（战斗界面里 Tab = 战报）。统一改这里。
"""

import json
import time

PAD = "http://127.0.0.1:8765"

SCENE_WORLD = "大世界"
SCENE_MAP = "地图"

PRESS_START_SHORT = 120    # 短按（开地图）
PRESS_START_LONG = 700     # 长按（背包，一般不用）
PRESS_BACK = 150           # 返回

EXIT_KEY = {
    "地图":     ("b",    "地图 -> b 关（back 无效，实测）"),
    "剧情对话": ("back", "对话 -> back"),
    "纯鼠标":   ("back", "菜单/轮盘 -> back"),
    "互动轮盘": ("back", "轮盘 -> back"),
    "家具装修": ("back", "装修 -> back"),
    "拍照":     ("back", "拍照 -> back"),
}

FALLBACK_KEYS = ("back", "b", "back")

# ── 用户活动守卫 ──────────────────────────────────────
# 2026-12-09 修: 用户实测指出「我刚才在操作啊」。
# 本模块直接发 HTTP 到 pad 服务，绕过了 pad.py 的 _guard_user，
# 导致清理逻辑会在用户操作时抢输入（按 back 把界面搞乱）。
# 现在所有输入前都过一遍 pad 层守卫。
GUARD_WAIT_S = 60      # 最多等用户停手 60 秒


def _guard(log=None):
    """等用户停手。返回 True=可以输入。"""
    try:
        from ...common import pad as _pad
        if not _pad.user_active():
            return True
        if log:
            log("  [清理] 用户在操作（空闲 %dms），等待…" % _pad.user_idle_ms())
        return _pad.wait_user_idle(max_wait_s=GUARD_WAIT_S, log=log)
    except Exception as e:
        if log:
            log("  [清理] 守卫异常: %s" % str(e)[:50])
        return False


def _scene():
    """当前场景名。识别失败返回空串。"""
    import urllib.request
    try:
        d = json.loads(urllib.request.urlopen(PAD + "/scene", timeout=6).read())
        return (d.get("scene") or "").strip()
    except Exception:
        return ""


def _press(key, ms=120, log=None):
    if not _guard(log=log):
        if log:
            log("  [清理] 用户仍在操作，放弃按 %s" % key)
        return False
    import urllib.request
    try:
        body = json.dumps({"keys": [key], "ms": ms}).encode()
        req = urllib.request.Request(PAD + "/pad/press", data=body,
                                     headers={"Content-Type": "application/json"})
        urllib.request.urlopen(req, timeout=10).read()
        return True
    except Exception:
        return False


def _neutral():
    import urllib.request
    try:
        req = urllib.request.Request(PAD + "/pad/neutral", data=b"{}",
                                     headers={"Content-Type": "application/json"})
        urllib.request.urlopen(req, timeout=6).read()
    except Exception:
        pass


def _flee(log=None):
    """战斗逃跑。"""
    try:
        from ..common import flee as F, battle as B
        for _ in range(3):
            if not B.in_battle():
                return True
            if F.flee_once():
                break
            time.sleep(1.0)
        time.sleep(0.8)
        return not B.in_battle()
    except Exception as e:
        if log:
            log("  逃跑异常: %s" % str(e)[:60])
        return False


def recover_world(max_rounds=8, log=None, allow_home=True, settle_ms=600):
    """清理现场，回到可操作状态。返回 (成功, 说明)。"""
    if settle_ms > 0:
        time.sleep(settle_ms / 1000.0)
    ok_states = (SCENE_WORLD,) + (("家园室内",) if allow_home else ())

    for rd in range(max_rounds):
        sc = _scene()

        if sc in ok_states:
            return True, "已就绪(%s)，%d 轮" % (sc, rd)

        if sc and "战斗" in sc:
            if log:
                log("  [清理] 战斗中 -> 逃跑")
            _flee(log=log)
            time.sleep(0.8)
            continue

        key = None
        if sc:
            for k, (kk, ww) in EXIT_KEY.items():
                if k in sc:
                    key = kk
                    if log:
                        log("  [清理] %s -> %s" % (sc, ww))
                    break

        if key is None:
            # 未知场景先短等一次再动手：切场景的过渡期 /scene 也会返回 None。
            if rd == 0:
                if log:
                    log("  [清理] 未知场景(识别=%s)，先等 0.8s 再看" % (sc or "None"))
                time.sleep(0.8)
                sc = _scene()
                if sc in ok_states:
                    return True, "已就绪(%s)，过渡期后" % sc
                if sc:
                    for k, (kk, ww) in EXIT_KEY.items():
                        if k in sc:
                            key = kk
                            break
            if key is None:
                key = FALLBACK_KEYS[min(rd, len(FALLBACK_KEYS) - 1)]
                if log:
                    log("  [清理] 未知场景(识别=%s) -> 试 %s" % (sc or "None", key))

        _press(key, PRESS_BACK, log=log)
        _neutral()
        time.sleep(1.2)

    sc = _scene()
    return (sc in ok_states), "最后状态: %s（%d 轮未清干净）" % (sc or "None", max_rounds)


def open_map_safe(log=None, tries=4):
    """清理现场 -> 开地图。返回 (成功, 说明)。

    **短按 start**（120ms），避免映射成长按 Tab。
    2026-12-09: 之前用 200~320ms，实测会触发 Tab（战斗界面里是战报）。
    """
    ok, why = recover_world(max_rounds=8, log=log)
    if not ok:
        return False, "清理失败: " + why

    for i in range(tries):
        _press("start", PRESS_START_SHORT, log=log)
        _neutral()
        for _ in range(14):
            time.sleep(0.25)
            sc = _scene()
            if sc == SCENE_MAP:
                return True, "第%d次开成" % (i + 1)
        if log:
            log("  [开图] 第%d次未成，清理后重试" % (i + 1))
        recover_world(max_rounds=4, log=log)

    return False, "%d 次未开出地图" % tries


def close_map_safe(log=None):
    """关地图。**必须用 b，back 无效**（实测）。"""
    if _scene() == SCENE_MAP:
        _press("b", PRESS_BACK, log=log)
        for _ in range(10):
            time.sleep(0.25)
            if _scene() != SCENE_MAP:
                return True, "已关"
        return False, "b 未关掉"
    return True, "本就不在地图"