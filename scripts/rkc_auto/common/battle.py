"""战斗检测 —— 抓包 + 图像 双源交叉验证。

为什么需要双源(实测 2026-12-07):
  抓包源 /api/script/battle:
    - 0x1316 进战斗挂 inBattle, 0x132c 结束摘掉
    - **漏包/断线/重连会漏掉结束包 -> 状态卡在 True**(实测 ageMs 已 90s 仍报战斗)
    - 部分战斗(剧情/PVP/特殊玩法)可能不发 0x1316 -> 漏报 False
  图像源 pad /scene 场景识别:
    - 直接看画面, 识别「战斗」场景, 不受丢包影响
    - 但识别本身可能失败(confident=false), 需要抓包兜底

交叉规则:
  - **任一为 True 即判定在战斗** —— 宁可多停一步, 不可漏停
    (漏停会继续推杆, 战斗场景切换导致鼠标漂移)
  - 抓包报 True 但图像连续多次报非战斗 且 ageMs 超阈值 -> 视为陈旧状态
  - 两者不一致时记录到 last_conflict, 供诊断
"""

import time

from . import get, account, scene_state

# 抓包报战斗但图像持续报非战斗时, 超过这个时长视为陈旧状态(秒)
STALE_BATTLE_SEC = 180

# 战斗场景名族: /scenes 只列 "战斗", 实际返回的是子场景名
# (实测: 战斗界面-技能 / 战斗界面-更换 / 战斗界面-捕捉...)
# 所以必须按**前缀**判断, 不能用精确相等。
BATTLE_SCENE_PREFIXES = ("战斗",)


def is_battle_scene(scene):
    """场景名是否属于战斗族。"""
    if not scene:
        return False
    return any(scene.startswith(p_) for p_ in BATTLE_SCENE_PREFIXES)
# 图像判定的连续确认次数(避免单帧误判)
SCREEN_CONFIRM = 3

# 最近一次双源冲突记录, 供诊断
last_conflict = {"packet": None, "screen": None, "at": 0.0, "resolved": ""}


def packet_state(acc=None):
    """抓包源的战斗状态。"""
    a = acc or account()
    if not a:
        return {"inBattle": False, "err": "无账号"}
    return get("/api/script/battle?account=" + a)


def screen_state(samples=SCREEN_CONFIRM):
    """图像源的战斗状态。返回 (is_battle, confident, scene)。

    场景识别有抖动(实测同一时刻连续两次调用: 家园室内 -> 大世界),
    所以默认多采几帧, 只要有一帧确认是战斗就算战斗(保守)。
    """
    seen = []
    for i in range(max(1, samples)):
        sc, ok = scene_state()
        if ok and sc is not None:
            seen.append(sc)
            if is_battle_scene(sc):
                return True, True, sc
        if i + 1 < samples:
            time.sleep(0.06)
    if not seen:
        return None, False, None     # 全都识别不可靠 -> 无意见
    # 多数票
    from collections import Counter
    sc = Counter(seen).most_common(1)[0][0]
    return is_battle_scene(sc), True, sc


def detail(acc=None):
    """完整判定, 返回诊断用字典。

    判定规则(2026-12-07 修正):
      **任一源为 True 即判战斗** —— 战斗时长不可预测(BOSS/挂机可几百秒),
      所以**绝不能用 ageMs 推断战斗结束**。
      漏判战斗的代价远大于多判: 战斗场景下推杆会让鼠标漂移、视角乱转。

    两源不一致只做记录, 不改变判定。
    """
    pk = packet_state(acc)
    pk_battle = bool(pk.get("inBattle"))
    age_s = (pk.get("ageMs") or 0) / 1000.0
    scr_battle, scr_ok, scene = screen_state()

    # 任一为 True 即战斗。screen 为 None 表示图像识别不可靠(无意见)。
    verdict = pk_battle or (scr_battle is True)

    if pk_battle and scr_battle is not True:
        reason = "抓包" + ("" if scr_battle is None else " (图像未确认)")
    elif scr_battle is True and not pk_battle:
        reason = "图像 (抓包漏报)"
        last_conflict.update(packet=False, screen=True, at=time.time(),
                             resolved="判为战斗: 图像优先")
    elif pk_battle:
        reason = "抓包+图像一致"
    else:
        reason = "两源均判非战斗"

    return {
        "inBattle": verdict,
        "reason": reason,
        "packet": pk_battle,
        "screen": scr_battle,
        "screenConfident": scr_ok,
        "scene": scene,
        "ageSec": round(age_s, 1),
        "canFlee": pk.get("canFlee"),
        "mode": pk.get("battleMode"),
        "round": pk.get("round"),
    }

def in_battle(acc=None):
    """是否在战斗中(双源交叉)。"""
    return detail(acc)["inBattle"]

def in_battle_fast():
    """快速判定(只查抓包, 0.015s)。

    高频轮询(如逃跑后等战斗结束、移动中每 120ms 检测)用这个:
    图像识别每次要 2.3s(3 帧 x 0.78s), 放到轮询里会拖垮整个循环。
    图像只用于「packet 说不战斗但实际在战斗」的兜底场景。
    """
    return bool(packet_state().get("inBattle"))