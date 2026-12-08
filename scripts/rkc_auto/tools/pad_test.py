"""手柄测试台 —— 在游戏里逐个试按键，看哪个功能能用。

2026-12-09 新建。用户明确要求：
  「我认为你需要给我一个通过手柄控制游戏的能力，否则我一直都是键盘控制，
    无法尝试手柄按键下哪个功能能干啥」

## 为什么需要它

程序控制只能用虚拟手柄（键盘操作必须经 WeGame 转成手柄键）。
但「手柄的哪个键在游戏的哪个场景里能干什么」，文档只覆盖了一部分。
需要能快速试、快速看结果。

## 用法

    python -m rkc_auto.tools.pad_test list          # 列所有键
    python -m rkc_auto.tools.pad_test state         # 看手柄状态
    python -m rkc_auto.tools.pad_test scene         # 识别当前场景
    python -m rkc_auto.tools.pad_test press a       # 按 A 键
    python -m rkc_auto.tools.pad_test press a 300   # 按 A 键 300ms
    python -m rkc_auto.tools.pad_test combo a b     # 同时按 A+B
    python -m rkc_auto.tools.pad_test seq a,a,500   # 序列：A A 间隔500ms
    python -m rkc_auto.tools.pad_test stick 0 32767 800   # 推杆
    python -m rkc_auto.tools.pad_test watch         # 轮询场景变化

## 与 common/pad.py 的关系

pad.py 是**功能层**（被跑图脚本调用，只暴露需要的几个键）。
本工具是**测试层**（暴露全部 15 个键 + 组合 + 序列），供人工验证。
"""

import json
import sys
import time
import urllib.request

PAD = "http://127.0.0.1:8765"

# 服务自报的完整键位（GET / 的 keys 字段）
ALL_KEYS = [
    "a", "b", "x", "y",              # 面键
    "up", "down", "left", "right",   # 方向键
    "lb", "rb",                       # 肩键
    "lthumb", "rthumb",               # 摇杆按下
    "start", "back", "guide",         # 系统键
]

# 键的中文说明（来自 WeGame 映射 + GAME_KEYMAPPING.md）
KEY_DESC = {
    "a":     "South -> Space    跳跃 / 交互 / 起飞",
    "b":     "East  -> RButton  右键 / 坐骑技能(万能键)",
    "x":     "West  -> F        交互 / 采集 / 拾取",
    "y":     "North -> R        乘骑（长按 -> X 取消）",
    "up":    "DPadUp   -> cycle_prev  切换精灵(上一只)",
    "down":  "DPadDown -> cycle_next  切换精灵(下一只)",
    "left":  "DPadLeft -> Q           Q 键",
    "right": "DPadRight-> E           E 键",
    "lb":    "LB       (大世界无绑定)",
    "rb":    "RB  -> V                 V 键",
    "start": "Start -> M (短) / Tab (长)   地图 / 背包",
    "back":  "Back  -> Escape          取消 / 返回",
    "lthumb":"L3    -> G                 G 键",
    "rthumb":"R3    -> C                 蹲下 / 种子",
    "guide": "Guide (系统键)",
}


def _get(path, timeout=5):
    try:
        with urllib.request.urlopen(PAD + path, timeout=timeout) as r:
            return json.loads(r.read().decode())
    except Exception as e:
        return {"err": str(e)[:80]}


def _post(path, payload, timeout=10):
    try:
        data = json.dumps(payload).encode()
        req = urllib.request.Request(PAD + path, data=data,
                                     headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=timeout) as r:
            body = r.read().decode()
            return json.loads(body) if body.strip() else {"ok": True}
    except Exception as e:
        return {"err": str(e)[:80]}


def health():
    return _get("/health")


def state():
    return _get("/pad/state")


def scene():
    return _get("/scene")


def scenes():
    return _get("/scenes")


def toast():
    """读一次切换通知（场景变化时会有）。"""
    return _get("/toast")


def press(keys, ms=120):
    """按键。keys 可以是字符串或列表。"""
    if isinstance(keys, str):
        keys = [k.strip() for k in keys.split(",") if k.strip()]
    return _post("/pad/press", {"keys": keys, "ms": int(ms)})


def stick(lx=0, ly=0, ms=300):
    return _post("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": int(ms)})


def rstick(rx=0, ry=0, ms=300):
    return _post("/pad/rstick", {"rx": int(rx), "ry": int(ry), "ms": int(ms)})


def trigger(side="rt", value=255, ms=300):
    return _post("/pad/trigger", {"side": side, "value": int(value), "ms": int(ms)})


def neutral():
    return _post("/pad/neutral", {})


def sequence(steps, log=print):
    """执行按键序列。steps = [(keys, ms, gap_ms), ...]。"""
    for i, step in enumerate(steps):
        keys, ms = step[0], step[1]
        gap = step[2] if len(step) > 2 else 0
        log("  [%d/%d] press %s %dms" % (i + 1, len(steps), keys, ms))
        r = press(keys, ms)
        if r.get("err"):
            log("        失败: %s" % r["err"])
            return False
        if gap:
            time.sleep(gap / 1000.0)
    return True


def double_press(key="a", gap_ms=500, hold_ms=100, log=print):
    """双击。用于岚鸟起飞这类「双击空格」的操作。

    用户说明（2026-12-09）:
      「0.5S 也行，就是目的是使得角色处于滞空环境，
        在空中按下空格就可以乘骑飞行精灵了。
        间隔时间就是第一次按空格起跳到落地前的时间」
    """
    log("  双击 %s（间隔 %dms）" % (key, gap_ms))
    r1 = press(key, hold_ms)
    if r1.get("err"):
        log("    第一次失败: %s" % r1["err"])
        return False
    time.sleep(gap_ms / 1000.0)
    r2 = press(key, hold_ms)
    if r2.get("err"):
        log("    第二次失败: %s" % r2["err"])
        return False
    log("  双击完成")
    return True


def watch(interval_ms=500, max_s=60, log=print):
    """轮询场景与手柄状态，看按键有没有生效。"""
    t_end = time.time() + max_s
    prev = None
    while time.time() < t_end:
        s = state()
        sc = scene()
        cur = (s.get("buttons_down"), sc.get("scene") or sc.get("name"))
        if cur != prev:
            log("  %s  buttons=%s  scene=%s" % (
                time.strftime("%H:%M:%S"),
                s.get("buttons_down"),
                sc.get("scene") or sc.get("name") or "?"))
            prev = cur
        time.sleep(interval_ms / 1000.0)


def cmd_list():
    print("=== 可用按键（%d 个）===" % len(ALL_KEYS))
    for k in ALL_KEYS:
        print("  %-8s %s" % (k, KEY_DESC.get(k, "")))


def cmd_state():
    s = state()
    print(json.dumps(s, ensure_ascii=False, indent=2))


def cmd_scene():
    print(json.dumps(scene(), ensure_ascii=False, indent=2))


def main(argv=None):
    argv = argv or sys.argv[1:]
    if not argv:
        print(__doc__)
        return 0

    cmd = argv[0]
    try:
        if cmd == "list":
            cmd_list()
        elif cmd == "state":
            cmd_state()
        elif cmd == "scene":
            cmd_scene()
        elif cmd == "health":
            print(json.dumps(health(), ensure_ascii=False, indent=2))
        elif cmd == "press":
            key = argv[1] if len(argv) > 1 else "a"
            ms = int(argv[2]) if len(argv) > 2 else 120
            print(press(key, ms))
        elif cmd == "combo":
            keys = argv[1].split(",") if len(argv) > 1 else ["a", "b"]
            ms = int(argv[2]) if len(argv) > 2 else 200
            print(press(keys, ms))
        elif cmd == "double":
            key = argv[1] if len(argv) > 1 else "a"
            gap = int(argv[2]) if len(argv) > 2 else 500
            double_press(key, gap)
        elif cmd == "stick":
            lx = int(argv[1]) if len(argv) > 1 else 0
            ly = int(argv[2]) if len(argv) > 2 else 32767
            ms = int(argv[3]) if len(argv) > 3 else 500
            print(stick(lx, ly, ms))
        elif cmd == "neutral":
            print(neutral())
        elif cmd == "watch":
            watch()
        else:
            print("未知命令: %s" % cmd)
            print(__doc__)
            return 1
    finally:
        # 无论成败都回中，避免摇杆卡住
        neutral()
    return 0


if __name__ == "__main__":
    sys.exit(main())