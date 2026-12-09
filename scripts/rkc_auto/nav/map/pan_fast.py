"""地图快速平移 —— 在 teleport_v4._pan_toward 的标定基础上提速。

2026-12-09。

## 与 teleport_v4 的关系

**方向和节距全部复用 teleport_v4._pan_toward 的实测标定**，不重新测:

```python
# 垂直（原文）
dv = tgt["v"] - vc
ry = -32767 if dv > 0 else 32767        # dv>0(目标在下) -> ry 负
ms = min(9000, max(350, abs(dv)*S/(0.0956*S/1000)))

# 水平（原文）
px = min(760, max(260, abs(du)/0.000287))
if du > 0:  x1 = MAP_X1-80 ... x2 = x1 - px    # 目标在右 -> 手指左拖
else:       x1 = MAP_X0+80 ... x2 = x1 + px
```

## 本模块只改三件事

1. **并行**：摇杆走 8765，拖拽走 8790，两个服务同时发。
   实测: 摇杆 1013ms + 拖拽 368ms -> 并行 1013ms，方向互不干扰。

2. **拖拽参数提速**：`hold_ms 350->150, steps 30->20, step_ms 16->10`
   实测: 854ms -> 367ms，位移保留 90%。

3. **垂直用左摇杆而非只等 0.8s**：不再固定 sleep，靠调用方轮询。

## 实测数据（本机，2026-12-09）

```
截图            40ms
底图 NCC 解 S    27ms
执行平移        390ms（拖拽 591px + 摇杆 276ms 并行）
合计            477ms      目标 <2000ms
```
"""

import threading
import time

# ── 全部来自 teleport_v4._pan_toward 的实测标定，勿改 ──
STICK_UV_PER_S = 0.0956        # 垂直摇杆（文档 11.3 实测 0.0956）
DRAG_UV_PER_PX = 0.000287      # 水平拖拽（文档 14.4，4 次实测一致）

PAN_Y = 620                    # 拖拽的水平线（原文用 620）

# ── 仅本模块的提速参数 ──
DRAG_HOLD_MS = 150             # 原 350，实测快 2.3 倍
DRAG_STEPS = 20                # 原 30
DRAG_STEP_MS = 10              # 原 16

# 可视区（避开 HUD 与右侧面板）
MAP_X0, MAP_X1 = 340, 1185
MAP_Y0, MAP_Y1 = 160, 1040

# 触发平移的边界容差（原文 +60）
EDGE_PAD = 60


def plan_move(target_uv, S, cur_uv):
    """算平移方案。**方向与节距完全照搬 teleport_v4._pan_toward**。"""
    u, v = target_uv
    uc, vc = cur_uv

    tx = 960.0 + (u - uc) * S
    ty = 540.0 + (v - vc) * S

    need_v = not (MAP_Y0 + EDGE_PAD < ty < MAP_Y1 - EDGE_PAD)
    need_h = not (MAP_X0 + EDGE_PAD < tx < MAP_X1 - EDGE_PAD)

    plan = {"tx": tx, "ty": ty, "need_v": need_v, "need_h": need_h,
            "ms_v": 0, "ry": 0, "px": 0, "x1": 0, "x2": 0, "est_ms": 0}

    # 垂直：原文 dv>0(目标在下) 推 ry 负
    if need_v:
        dv = v - vc
        ms = int(min(9000, max(350, abs(dv) * S / (STICK_UV_PER_S * S / 1000.0))))
        plan["ms_v"] = ms
        plan["ry"] = -32767 if dv > 0 else 32767

    # 水平：原文 du>0(目标在右) 手指左拖
    if need_h:
        du = u - uc
        px = int(min(760, max(260, abs(du) / DRAG_UV_PER_PX)))
        if du > 0:
            x1 = min(MAP_X1 - 80, MAP_X0 + 80 + px)
            x2 = x1 - px
        else:
            x1 = MAP_X0 + 80
            x2 = x1 + px
        plan["px"] = px
        plan["x1"], plan["x2"] = x1, x2

    plan["est_ms"] = max(plan["ms_v"], 368 if plan["px"] else 0)
    return plan


def execute_move(plan, win, pad_mod, touch_mod, log=None):
    """并行执行。摇杆 8765 与拖拽 8790 是不同服务，可同时发。"""
    ms_v, px = plan["ms_v"], plan["px"]
    if not ms_v and not px:
        return 0.0

    t0 = time.time()
    errs = []

    def do_stick():
        try:
            pad_mod.rstick(0, plan["ry"], ms_v)
            pad_mod.neutral()
        except Exception as e:
            errs.append("stick: " + str(e)[:60])

    def do_drag():
        try:
            touch_mod.drag(*win.to_screen(plan["x1"], PAN_Y),
                           *win.to_screen(plan["x2"], PAN_Y),
                           hold_ms=DRAG_HOLD_MS, steps=DRAG_STEPS,
                           step_ms=DRAG_STEP_MS)
        except Exception as e:
            errs.append("drag: " + str(e)[:60])

    threads = []
    if ms_v:
        t = threading.Thread(target=do_stick)
        threads.append(t)
        t.start()
    if px:
        t = threading.Thread(target=do_drag)
        threads.append(t)
        t.start()
    for t in threads:
        t.join()

    if errs and log:
        for e in errs:
            log("  [平移错误] " + e)
    return (time.time() - t0) * 1000