"""扳机保护：默认禁止大世界误按 RT，但**丢球是正当用途，可显式授权**。

## 背景（2026-12-05）

YG 反映：测试传送时角色一直丢精灵。
根因：WeGame 映射里大世界 RT -> LButton(鼠标左键)，只有地图场景才是
      WheelDown(LongPress)。若缩放步骤误在大世界执行，连按 12 次 RT
      = 按住鼠标左键 12 次 -> 连续投掷。

## 但 RT 在大世界的功能**就是投掷**，这是游戏正常功能

（见 docs/AUDIT_PLAYBACK.md 23.4：`RT | RegularPress | LButton`）
快速丢球（docs/FAST_THROW.md）必须用它，不能一刀切禁掉。

## 现在的策略

    默认            大世界 RT 仍然拒绝 —— 防止传送/地图流程误按
    allow_throw=True 大世界 RT 放行 —— 调用方明确声明「我在丢球」

丢球模块（rkcctl/pad_throw.py）走显式授权，其它流程保持保护。
"""
import sys, os
sys.path.insert(0, "D:/Portable/rkc_ctl")

# 场景权限：扳机只在下列场景可用
TRIGGER_ALLOWED_SCENES = {"map"}
# 大世界危险键：按下会触发投掷/攻击等不可逆动作
DANGEROUS_IN_WORLD = {"lt", "rt"}


class TriggerGuardError(RuntimeError):
    pass


def guard_trigger(flow, side, scene=None, allow_throw=False):
    """发扳机前调用。默认非地图场景抛错。

    allow_throw=True 时放行大世界的 RT（丢球），LT 仍然禁止（轮盘菜单）。

    注意：不能用 flow.in_map() 作判据 —— 它只看左上角黄像素，
    大世界秋天场景会假阳性（实测 in_map=True 但 ui_state=world）。
    必须用 has_zoom_bar（缩放条是地图独有特征）。
    """
    if side not in DANGEROUS_IN_WORLD:
        return True
    # 丢球授权：只放行 RT（LButton=投掷），LT 是轮盘菜单，任何场景都不许误按
    if allow_throw and side == "rt":
        return True
    if scene is None:
        from rkcctl.mapdetect import has_zoom_bar
        try:
            import numpy as np, cv2
            a = np.asarray(flow.grab().convert("RGB"))
            img = cv2.cvtColor(a, cv2.COLOR_RGB2BGR)
            scene = "map" if has_zoom_bar(img) else "world"
        except Exception:
            scene = "unknown"
    if scene not in TRIGGER_ALLOWED_SCENES:
        if side == "rt":
            raise TriggerGuardError(
                "拒绝在 %s 场景发送 rt：大世界 RT = LButton = 投掷，"
                "会连续丢球。丢球请传 allow_throw=True" % scene)
        raise TriggerGuardError(
            "拒绝在 %s 场景发送 %s：大世界 LT = 轮盘菜单，会误开菜单" % (scene, side))
    return True


def safe_trigger(flow, side, value=255, ms=1200, scene=None, allow_throw=False):
    """带保护地按扳机。返回 (sent, reason)。

    allow_throw=True 用于丢球（大世界 RT 合法）。
    """
    try:
        guard_trigger(flow, side, scene=scene, allow_throw=allow_throw)
    except TriggerGuardError as e:
        return False, str(e)
    from rkcctl.map_ops import Pad
    flow.win.focus()
    Pad.trigger(side, value, ms)
    Pad.neutral()
    return True, "ok"


def assert_in_map(flow, where="", evidence=None):
    """缩放/平移等地图专属动作前必须通过。

    判据优先级（实测 2026-12-05）：
      1. evidence 显式证据（如 "name_match:25" 图标配准成功）
      2. has_zoom_bar 检测到缩放条
      3. in_map() 左上角黄色判据（弱，可能假阳性，仅作兜底）

    说明：name_match 能从截图里认出魔力之源并配准出 S，这是「在地图」最强的证据，
    因为大世界根本不会出现地图图标网格。所以允许调用方传入该证据。
    """
    if evidence:
        return True
    from rkcctl.mapdetect import has_zoom_bar
    import numpy as np, cv2
    a = np.asarray(flow.grab().convert("RGB"))
    img = cv2.cvtColor(a, cv2.COLOR_RGB2BGR)
    if has_zoom_bar(img):
        return True
    if flow.in_map():
        return True
    raise TriggerGuardError(
        "%s: 无缩放条也无地图标题，拒绝执行地图专属操作" % (where or "unknown"))
