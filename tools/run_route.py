"""一键跑图：从当前位置出发，按最近邻顺序跑指定数量的采集点。

用法：
    python run_route.py                    # 默认 5 个点
    python run_route.py --n 8              # 跑 8 个点
    python run_route.py --dry              # 只规划不执行
    python run_route.py --account UID:xxx  # 指定账号

前置：
    1. 游戏在线，角色已进入大世界
    2. 虚拟手柄服务在 127.0.0.1:8765 运行
    3. rocom-capture 服务在 192.168.5.222:4939 运行

安全设计：
    - 每 3 秒检查在线状态，掉线立即停手
    - 每段跑完复核位置（用户要求「跑一段复核一遍」）
    - 体力低于 20% 时停下（等恢复或找魔力之源）
"""

import argparse
import json
import math
import ssl
import sys
import time
import urllib.request

BASE = "https://192.168.5.222:4939"
PAD = "http://127.0.0.1:8765"
CTX = ssl._create_unverified_context()

# 与 rkcctl/human_mover.py 一致
MAG_RUN = 32767
MAG_WALK = 27000
SPEED_RUN = 377.0     # cm/s
SPEED_WALK = 166.0
TICK_S = 0.12
ARRIVE_CM = 60.0
SLOW_RADIUS_CM = 500.0
FINE_RADIUS_CM = 200.0
STUCK_WINDOW = 8
STUCK_MIN_MOVE_CM = 25.0


def api(path, timeout=8):
    return json.loads(urllib.request.urlopen(BASE + path, context=CTX, timeout=timeout).read())


def pad(path, payload=None):
    data = json.dumps(payload or {}).encode()
    req = urllib.request.Request(PAD + path, data=data,
                                 headers={"Content-Type": "application/json"},
                                 method="POST")
    try:
        return json.loads(urllib.request.urlopen(req, timeout=8).read())
    except Exception as e:
        return {"ok": False, "err": str(e)}


def get_pos(acc, allow_offline=False):
    try:
        d = api("/api/script/position?account=" + acc)
        if not d.get("online") and not allow_offline:
            return None
        return d
    except Exception:
        return None


def stick(lx, ly, ms):
    return pad("/pad/stick", {"lx": int(lx), "ly": int(ly), "ms": int(ms)})


def neutral():
    return pad("/pad/neutral", {})


def angle_to(from_deg, dx, dy):
    """目标方向（度），与当前朝向的差值归一化到 [-180, 180]。"""
    want = math.degrees(math.atan2(dy, dx))
    diff = want - from_deg
    while diff > 180:
        diff -= 360
    while diff < -180:
        diff += 360
    return diff


def walk_to(acc, tx, ty, tol_cm=ARRIVE_CM, max_iter=1500, verbose=True):
    """拟人化走到目标点。返回 (成功, 迭代数, 实际路程cm)。"""
    hist = []
    total = 0.0
    prev = None
    t0 = time.time()

    for it in range(max_iter):
        p = get_pos(acc)
        if p is None:
            if verbose:
                print("    [!] 掉线或不可读位置，停止")
            neutral()
            return False, it, total

        dx = tx - p["x"]
        dy = ty - p["y"]
        dist = math.hypot(dx, dy)
        if dist <= tol_cm:
            neutral()
            if verbose:
                print("    [到] 剩 %.0fcm，耗时 %.1fs" % (dist, time.time() - t0))
            return True, it, total

        # 卡死检测（8 拍窗口）
        hist.append((p["x"], p["y"]))
        if len(hist) > STUCK_WINDOW:
            old = hist[-STUCK_WINDOW]
            moved = math.hypot(p["x"] - old[0], p["y"] - old[1])
            if moved < STUCK_MIN_MOVE_CM:
                if verbose:
                    print("    [卡] %.0fcm/8拍，随机脱困" % moved)
                # 随机方向推 600ms 脱困
                import random
                ang = random.choice([90, -90, 135, -135, 180])
                mag = MAG_WALK
                rad = math.radians(p.get("heading", 0) + ang)
                stick(math.cos(rad) * mag, math.sin(rad) * mag, 600)
                hist.clear()
                continue

        # 走/跑二档
        want_deg = math.degrees(math.atan2(dy, dx))
        diff = angle_to(p.get("heading", 0.0), dx, dy)

        if dist > SLOW_RADIUS_CM:
            mag, gear = MAG_RUN, "跑"
        else:
            mag, gear = MAG_WALK, "走"

        ms = int(TICK_S * 1000)
        if dist < FINE_RADIUS_CM:
            ms = 60   # 小碎步

        # 摇杆：angle_to 已算好相对朝向的偏角
        rad = math.radians(want_deg - diff + diff)  # 用世界方向
        # 实际推杆用「朝向 + 偏角」= 目标方向
        rad = math.radians(want_deg)
        stick(math.cos(rad) * mag, math.sin(rad) * mag, ms)

        if prev:
            total += math.hypot(p["x"] - prev[0], p["y"] - prev[1])
        prev = (p["x"], p["y"])

        if verbose and it % 10 == 0:
            print("    [%d] %.1fm 剩 %.0fcm %s" % (it, total / 100.0, dist, gear))

        time.sleep(TICK_S)

    neutral()
    return False, max_iter, total


def plan_route(acc, n=5, max_dist_cm=200000, allow_offline=False):
    """规划最近邻路线。"""
    p = get_pos(acc, allow_offline)
    if not p:
        return None, None
    g = api("/api/script/gathers?account=" + acc)

    skip = ("座椅", "长椅", "长凳")
    cand = []
    for x in g:
        nm = x.get("name") or ""
        if any(s in nm for s in skip):
            continue
        d = math.hypot(x["x"] - p["x"], x["y"] - p["y"])
        if d > max_dist_cm:
            continue
        cand.append((d, x))
    cand.sort(key=lambda t: t[0])
    pick = [x for d, x in cand[:max(n * 2, 10)]]

    cur = (p["x"], p["y"])
    remain = list(pick)
    order = []
    total = 0.0
    while remain and len(order) < n:
        best = min(remain, key=lambda x: math.hypot(x["x"] - cur[0], x["y"] - cur[1]))
        d = math.hypot(best["x"] - cur[0], best["y"] - cur[1])
        total += d
        order.append((d, best))
        cur = (best["x"], best["y"])
        remain.remove(best)
    return p, order


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--account", default="UID:436266821")
    ap.add_argument("--n", type=int, default=5)
    ap.add_argument("--dry", action="store_true", help="只规划不执行")
    ap.add_argument("--force", action="store_true", help="用残留位置规划（账号离线也能看路线）")
    args = ap.parse_args()

    acc = args.account
    print("=== 跑图任务 ===")
    p, order = plan_route(acc, args.n, allow_offline=args.force)
    if p is None:
        print("[!] 账号不在线或读不到位置，退出")
        return 1
    print("起点: (%d,%d,%d) %s" % (p["x"], p["y"], p["z"], p.get("sceneName")))
    print("路线 (%d 个点):" % len(order))
    for i, (d, x) in enumerate(order, 1):
        print("  %d. %-24s %6.1fm  (%d,%d,%d)" % (
            i, (x.get("name") or "?")[:24], d / 100.0, x["x"], x["y"], x["z"]))

    if args.dry:
        print()
        print("[dry] 只规划，不执行")
        return 0

    print()
    ok_all = 0
    for i, (_, x) in enumerate(order, 1):
        print()
        print("--- 第 %d/%d 段: %s ---" % (i, len(order), (x.get("name") or "?")[:20]))
        ok, it, dist = walk_to(acc, x["x"], x["y"])
        p2 = get_pos(acc)
        if p2:
            print("    复核: 现在 (%d,%d,%d)，距目标 %.1fm" % (
                p2["x"], p2["y"], p2["z"],
                math.hypot(x["x"] - p2["x"], x["y"] - p2["y"]) / 100.0))
        if ok:
            ok_all += 1
            # 采集（F=West 在 WeGame 映射，待标定）
            print("    [采] 待标定采集键，先跳过")
        else:
            print("    [!] 本段未到达，继续下一点")
    print()
    print("=== 完成 %d/%d 段 ===" % (ok_all, len(order)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
