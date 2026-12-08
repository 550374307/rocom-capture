"""缩放控制：固定按次数 + 点集配准验证（不依赖滑块检测）。

核心洞察（2026-12-05）:
  官方 ChangeMapScaleSliderValue 有 clamp: value<0 -> 0
  => 从任何档位连按 RT 足够多次，必然停在最小档
  => 不需要检测滑块位置！

验证手段：点集配准给出真实 S（最小档实测 2500.0，19 内点）
"""
import sys, time
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from rkcctl.map_ops import Pad, Touch
from rkcctl.slider import find_slider

S_MIN_REAL = 2500.0
TEMPLATE = "D:/Portable/rkc_ctl/runtime/wm/Interestplace_Campinglan_png.webp"


def _frame(flow):
    return cv2.cvtColor(np.asarray(flow.grab().convert("RGB")), cv2.COLOR_RGB2BGR)


def _press(flow, side, ms=1200, settle=0.65):
    """按扳机（带场景保护：大世界里 RT=LButton 会丢精灵）。"""
    from rkcctl.pad_guard import assert_in_map, safe_trigger
    assert_in_map(flow, "zoom:%s" % side)          # 非地图直接抛错，不发送
    sent, reason = safe_trigger(flow, side, 255, ms, scene="map")
    if not sent:
        raise RuntimeError("trigger 被拦截: %s" % reason)
    time.sleep(settle)


def zoom_to_min(flow, presses=12, trap_presses=4, verbose=False):
    """连按 RT 固定次数到最小档，不依赖滑块检测。

    返回 (ok, info)  where info = dict(slider, S_real)
    """
    for i in range(presses):
        _press(flow, "rt")
        if verbose and (i + 1) % 4 == 0:
            r = find_slider(_frame(flow))
            print("      已按%d次 滑块=%s" % (
                i + 1, ("y=%d t=%.2f" % (r["slider_y"], r["t"])) if r else "None"), flush=True)
    info = {"slider": find_slider(_frame(flow)), "S_real": None}
    return True, info


def verify_min_zoom(v3, verbose=False):
    """用点集配准确认是否真的在最小档。v3 需有 register() 方法。"""
    reg = v3.register()
    if not reg:
        return None, None
    S, uc, vc, inl = reg
    ok = (S <= S_MIN_REAL * 1.25)
    if verbose:
        print("      配准 S=%.0f uc=%.4f vc=%.4f 内点%d -> %s" % (
            S, uc, vc, inl, "最小档" if ok else "未到最小档"), flush=True)
    return ok, (S, uc, vc, inl)


def ensure_min_zoom(v3, verbose=False, rounds=5):
    """确保到最小档：先固定按 12 次，再用配准验证；不足则补按。

    返回 (ok, S, uc, vc, inl)
    """
    f = v3.f
    # 先用滑块快判：已在最小档就别白按 12 次（每次 1.85s）
    r0 = find_slider(_frame(f))
    if r0 and r0["slider_y"] >= 596:
        ok, reg = verify_min_zoom(v3, verbose)
        if reg and ok:
            if verbose:
                print("      滑块快判已在最小档(y=%d)，跳过连按" % r0["slider_y"], flush=True)
            return True, reg[0], reg[1], reg[2], reg[3]
    # 递进式：每轮只按 4 次就配准验证一次，避免一刀切 12 次（22~37s）
    for rd in range(rounds):
        n = 4
        for _ in range(n):
            _press(f, "rt", ms=1200, settle=0.55)
        ok, reg = verify_min_zoom(v3, verbose)
        if reg and ok:
            if verbose:
                print("      第%d轮后到最小档(%d次)" % (rd + 1, n * (rd + 1)), flush=True)
            return True, reg[0], reg[1], reg[2], reg[3]
        if verbose:
            print("      第%d轮(+%d次)仍未到最小档" % (rd + 1, n), flush=True)
    reg = v3.register()
    if reg:
        return False, reg[0], reg[1], reg[2], reg[3]
    return False, None, None, None, 0
