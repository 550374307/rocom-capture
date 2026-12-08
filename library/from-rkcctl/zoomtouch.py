"""用触摸拖动滑块精确控制缩放档位（实测最可靠）。

实测（2026-12-05）：
  手柄扳机 时好时坏（可能被 UI 层拦截）
  鼠标滚轮 无效
  触摸拖动 有效（画面变化 0.92+，可精确控制）

滑块 y 与 t 的关系（两点标定）：
  t=0 (最大档)  y = SLIDER_MAX_Y = 481
  t=1 (最小档)  y = SLIDER_MIN_Y = 617

触摸拖动比例（之前实测）：
  实际位移 = (拖 px - 305) * 0.95
"""
import sys, time
sys.path.insert(0, "D:/Portable/rkc_ctl")
import numpy as np, cv2
from rkcctl.map_ops import Touch
from rkcctl.slider import find_slider, SLIDER_MAX_Y, SLIDER_MIN_Y

SLIDER_X = 146
DRAG_DEAD = 305      # 前 305px 被吃掉
DRAG_EFF = 0.95      # 传递效率


def _frame(flow):
    a = np.asarray(flow.grab().convert("RGB"))
    return cv2.cvtColor(a, cv2.COLOR_RGB2BGR)


def y_of_t(t):
    t = max(0.0, min(1.0, t))
    return SLIDER_MAX_Y + (SLIDER_MIN_Y - SLIDER_MAX_Y) * t


def t_of_y(y):
    return max(0.0, min(1.0, (y - SLIDER_MAX_Y) / float(SLIDER_MIN_Y - SLIDER_MAX_Y)))


def zoom_set_t(flow, target_t, max_iter=5, tol=0.06, verbose=False):
    """触摸拖滑块到目标 t。返回 (ok, t_reached, iter)。

    target_t: 0=最大档, 1=最小档
    """
    for it in range(max_iter):
        a = _frame(flow)
        r = find_slider(a)
        if not r:
            if verbose:
                print("      滑块未检出，重试", flush=True)
            time.sleep(0.3)
            continue
        cur_y = r["slider_y"]
        cur_t = r["t"]
        err = target_t - cur_t
        if abs(err) <= tol:
            return True, cur_t, it
        target_y = y_of_t(target_t)
        dist = abs(target_y - cur_y)
        # 触摸拖动：y 增大就是 t 增大（向下拖）
        drag_px = dist / DRAG_EFF + DRAG_DEAD
        drag_px = int(min(max(drag_px, 430), 1150))
        y2 = cur_y + drag_px if err > 0 else cur_y - drag_px
        y2 = int(min(max(y2, 430), 690))
        flow.win.focus()
        Touch.drag(*flow.win.to_screen(SLIDER_X, cur_y),
                   *flow.win.to_screen(SLIDER_X, y2),
                   hold_ms=250, steps=24, step_ms=18)
        time.sleep(0.8)
        if verbose:
            r2 = find_slider(_frame(flow))
            if r2:
                print("      轮%d: t=%.3f -> %.3f (拖%+dpx)" % (
                    it + 1, cur_t, r2["t"], y2 - cur_y), flush=True)
    a = _frame(flow)
    r = find_slider(a)
    if r:
        return abs(r["t"] - target_t) <= tol * 1.5, r["t"], max_iter
    return False, None, max_iter


def zoom_to_min_touch(flow, verbose=False):
    """触摸拖到最小档（t=1）。"""
    return zoom_set_t(flow, 1.0, verbose=verbose)


if __name__ == "__main__":
    from rkcctl.teleport_flow import TeleportFlow
    from rkcctl.zoomctl import s_from_t
    f = TeleportFlow(verbose=False)
    print("in_map:", f.in_map(), flush=True)
    a = _frame(f)
    r = find_slider(a, verbose=True)
    print()
    if r:
        print("起始 t=%.3f S=%.0f" % (r["t"], s_from_t(r["t"])), flush=True)
    print()
    print("=== 触摸拖到最小档 t=1.0 ===", flush=True)
    ok, t, it = zoom_to_min_touch(f, verbose=True)
    print("  ok=%s t=%s 迭代%d S=%s" % (
        ok, "%.3f" % t if t else None, it,
        "%.0f" % s_from_t(t) if t else None), flush=True)
    print()
    print("=== 触摸拖到中间档 t=0.5 ===", flush=True)
    ok2, t2, it2 = zoom_set_t(f, 0.5, verbose=True)
    print("  ok=%s t=%s S=%s" % (
        ok2, "%.3f" % t2 if t2 else None,
        "%.0f" % s_from_t(t2) if t2 else None), flush=True)
