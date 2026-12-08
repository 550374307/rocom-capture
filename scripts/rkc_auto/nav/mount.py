"""坐骑控制 —— 快速跑图的关键能力（2026-12-08 新增）。

## 之前为什么做不了

游戏配置 IMC_PlayerAbilityNormal.json 里「上坐骑」绑的是键盘 R，但：
  · 键盘模拟被反作弊拦（用户明确要求：禁止键鼠模拟）
  · ViGEmClient.dll 只导出 x360/ds4 设备，没有键盘接口
  · 全库 0 个 Gamepad -> OnPet 的游戏内绑定

看似无解，直到找到 WeGame 的权威映射表：

    E:/Games/洛克王国：世界(2002304)/rail_files/rail_gamepad_config/<wegame_id>/Xbox/config.toml

    [[action_sets]]  name = "Xbox 大世界"  trigger_scene = ["BigWorld"]
    [[action_sets.buttons]]  source = "North"          # 手柄 Y 键
    [[action_sets.buttons.activators]]  action = "R"   # 翻译成键盘 R

WeGame 的 pad_map_tool64.dll 把手柄翻译成键盘，所以按手柄 Y = 上坐骑。

## 状态判定

后端 player_state 有 riding 字段（源自 MoveReq.RideMove==1，
internal/pipeline/ride_state.go 的 ridingActive 做了 2 秒窗口平滑），
所以能可靠确认有没有骑上。

## 注意

· Y 键是双功能：短按 = 上坐骑(R)，长按 = 收回临时宠物(X)。
  所以必须用短按，不能用长按。
· 场景不同映射不同：地图场景 East->Escape，战斗场景 A->LButton。
  所以上坐骑前必须确认 scene 是大世界。
"""

import time

from .. import common
from ..common import pad
from ..common import wegame_map as WM


def is_riding(acc=None):
    """当前是否处于乘骑状态。读后端 riding 字段。"""
    ps = common.player_state(acc)
    return bool(ps.get("riding"))


def can_mount(log=print):
    """当前是否具备上坐骑条件。返回 (bool, 原因)。"""
    ps = common.player_state()
    if ps.get("inBattle"):
        return False, "战斗中"
    sc = common.scene_state()
    if sc and sc[0] and sc[0] != "大世界":
        return False, "当前场景是 %s" % sc[0]
    if ps.get("flying") or ps.get("climbing"):
        return False, "飞行/攀爬中（场景映射不同，按 Y 无效）"
    return True, ""


def mount(log=print, timeout_s=3.0, press_ms=110):
    """上坐骑。返回 (ok, 说明)。

    流程：
      1 检查前置条件（不在战斗/不在地图/不在飞行攀爬）
      2 短按手柄 Y（WeGame 映射 North->R，长按会变成另一个动作）
      3 轮询 riding 字段确认真的骑上了

    press_ms 要短：长按 Y 在 WeGame 映射里是收回临时宠物。
    """
    ok, why = can_mount(log)
    if not ok:
        return False, why
    if is_riding():
        return True, "已经在坐骑上"

    log("      上坐骑: 按 %s (WeGame North->R)" % WM.KEY_MOUNT)
    try:
        pad.press(WM.KEY_MOUNT, press_ms)
    except Exception as e:
        return False, "按 %s 失败: %s" % (WM.KEY_MOUNT, str(e)[:60])

    t0 = time.time()
    while time.time() - t0 < timeout_s:
        time.sleep(0.25)
        if is_riding():
            return True, "已骑上坐骑"

    return False, "按了但 riding 未变（可能没有可用坐骑）"


def unmount(log=print):
    """下坐骑。返回 (ok, 说明)。"""
    if not is_riding():
        return True, "本来就没骑"
    # 下坐骑在游戏里没有独立的手柄绑定；长按 Y 是收回临时宠物，不是下坐骑。
    # 所以这里只能靠游戏内的下坐骑 UI。
    return False, "无手柄下坐骑绑定，需 UI 点击"


def ensure_mounted(log=print, timeout_s=3.0):
    """确保处于乘骑状态；不在就尝试上。返回 (ok, 说明)。"""
    if is_riding():
        return True, "已在坐骑上"
    return mount(log=log, timeout_s=timeout_s)