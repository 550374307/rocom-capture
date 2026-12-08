"""永续跑图循环 —— 无人值守时的主循环。

用户要求(2026-12-08):
  「我希望明天睡醒能有个满意的进度, 而不是我睡觉没几分钟你就因为意外停止运行了」

设计原则:
  **任何异常都不退出主循环** —— 记录、恢复、继续。
  只有以下几种情况才真正停止:
    1. 用户按了暂停(Ctrl+Alt+P / PAUSED.flag)
    2. 连续 N 次(默认8)尝试都没能取得任何进展
  其余全部: 记录 + 恢复 + 下一轮。

每轮流程:
  1. 读 DANGER.json 判断能否行动
  2. 从当前位置随机选一个「同域 + 无水 + 300~600m」的目标
  3. A* 规划 + move_to 执行
  4. 记录轨迹 / 卡住点 / 战斗次数
  5. 不管成功失败, 都进下一轮
"""

import json
import math
import os
import random
import sys
import time
import traceback

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
if ROOT not in sys.path:
    sys.path.insert(0, ROOT)

LOG = os.path.join(ROOT, "loop.log")
TRAJ_DIR = os.path.join(ROOT, "traj")
STATS = os.path.join(ROOT, "loop_stats.json")

MAX_CONSECUTIVE_FAIL = 8     # 连续失败多少次才停
ROUND_SLEEP_S = 3


def _log(msg):
    line = "[%s] %s" % (time.strftime("%H:%M:%S"), msg)
    print(line, flush=True)
    try:
        with open(LOG, "a", encoding="utf-8") as f:
            f.write(line + chr(10))
    except Exception:
        pass


def _save_stats(st):
    try:
        with open(STATS, "w", encoding="utf-8") as f:
            json.dump(st, f, ensure_ascii=False, indent=1)
    except Exception:
        pass


def _plan_best_route(g, pl, cur_xy, target_xy, stamina_left, stamina_max,
                     handhold, log=None):
    """用成本模型选最优方案（直走 vs 传送）。返回 (best, options)。

    用户 2026-12-08: 「时间成本 就综合对比传送耗时和传送后移动到目标点的消耗,
    对比直接移动到目标点的消耗」。
    """
    from . import cost_model as CM
    from .. import common
    try:
        tps = common.get("/api/script/teleports?account=" + common.account())
        if not isinstance(tps, list):
            tps = []
    except Exception:
        tps = []
    return CM.compare_walk_vs_teleport(
        g, pl, cur_xy, target_xy, tps,
        stamina_left=stamina_left, handhold=handhold,
        stamina_max=stamina_max, log=log or _log)


def _escape_void(g, pl, cx, cy, log=None):
    """角色站在不可通行格(域=0)时, 找最近的可通行格走过去。

    2026-12-08 实测: 角色可以站在 label==0 的格子上(高度场精度不足导致
    某格被判为陡坡, 但实际能站)。这时 _pick_target 找不到同域目标,
    循环会反复传送浪费大量时间。
    返回 (ok, target_xy)。
    """
    from ..run_route import move as M
    import math as _m
    best = None
    for rad_m in range(4, 200, 4):
        rad = max(1, int(rad_m * 100 / g.spacing))
        for dc in range(-rad, rad + 1, 1):
            for dr in (-rad, rad):
                c, r = g.to_cell(cx, cy)
                c2, r2 = c + dc, r + dr
                if not g.in_bounds(c2, r2):
                    continue
                if int(pl._label[r2, c2]) <= 0:
                    continue
                if g.is_water(c2, r2):
                    continue
                d = _m.hypot(dc, dr) * g.spacing
                if best is None or d < best[0]:
                    best = (d, c2, r2)
        if best:
            break
    if not best:
        return False, None
    d, c2, r2 = best
    tx, ty = g.to_world(c2, r2)
    if log:
        log("  域0脱困: 最近可通行格 (%d,%d) 距 %.0fm" % (tx, ty, d / 100))
    try:
        M.move_to(tx, ty, stop_dist=150, log=lambda *a: None, max_ms=12000)
    except Exception:
        pass
    return True, (tx, ty)


# 目标点与当前点的最大允许高差。
# 实测: 角色在高台上(z=7452), 周围 60~140m 外低 40~57 米,
# 每次跑向低处就进滑翔态(mode=6), 反复触发"状态不安全"。
# 限制高差避免频繁滑翔。
MAX_HEIGHT_DIFF_CM = 1500.0

# 目标点的绝对高度上限。
# 实测 2026-12-08: 循环跑到 z=13691(137米高) 的高山区域,
# 体力耗尽后贴在崖壁上, 所有按键无效(X/B/Y/Space 全试过),
# 只能靠传送脱困。高山区域对体力要求太高, 应主动避开。
MAX_ABS_HEIGHT_CM = 9000.0


def _pick_target(g, pl, cx, cy, my_comp, avoid_water=True, log=None):
    """选一个同域、无水、距离合适的随机目标。

    2026-12-08 修正: 原来固定要求 300~600m, 但角色可能被传送到
    一个只有 148m×184m 的小连通域(域2638), 那里根本不存在 300m 外的同域点,
    导致连续 8 轮"找不到合适目标"后停止。
    改为**自适应距离**: 从远到近依次尝试, 都不行就返回 None 由上层处理。
    """
    from rkc_auto.nav.astar import find_path_world
    import random as _rnd

    # 当前格（用于高差比较）
    c, r = g.to_cell(cx, cy)
    h_here = g.height(c, r) if g.in_bounds(c, r) else None

    # 该连通域有多大(用于决定距离档)
    try:
        import numpy as _np
        n_cells = int((pl._label == my_comp).sum())
    except Exception:
        n_cells = 0
    # 2996 格 ≈ 148m×184m, 半径约 90m
    side_m = (n_cells ** 0.5) * g.spacing / 100.0 if n_cells else 1000.0
    max_d = max(30.0, min(600.0, side_m * 0.40))
    if log and n_cells < 20000:
        log("  连通域%d 只有 %d 格(~%.0fm宽), 目标距离上限 %.0fm" % (
            my_comp, n_cells, side_m, max_d))

    tiers = []
    for f in (1.0, 0.7, 0.45, 0.25, 0.12):
        d = max_d * f
        if d >= 25:
            tiers.append(d)
    if not tiers:
        tiers = [max(25.0, max_d)]

    for dmax in tiers:
        cands = []
        for _ in range(40):
            a = _rnd.uniform(0, 360)
            d = _rnd.uniform(dmax * 0.5, dmax) * 100.0
            tx = cx + math.cos(math.radians(a)) * d
            ty = cy + math.sin(math.radians(a)) * d
            tc, tr = g.to_cell(tx, ty)
            if not g.in_bounds(tc, tr):
                continue
            if int(pl._label[tr, tc]) != my_comp:
                continue
            if g.is_water(tc, tr):
                continue
            # 高差约束: 避免目标点比当前低/高太多(会触发滑翔或爬不上去)
            h_there = g.height(tc, tr)
            if h_here is not None and h_there is not None:
                if abs(h_there - h_here) > MAX_HEIGHT_DIFF_CM:
                    continue
                # 高山约束: **只禁止往上爬**, 允许往下走。
                # 2026-12-08 修正: 之前用绝对高度 <9000, 但角色被传送到 z=22410 后
                # 所有目标都被过滤 -> "本域无目标" -> 反复传送死循环。
                # 改成相对: 比当前高超过 MAX_HEIGHT_DIFF_CM 的才跳过(已由上面的高差约束覆盖)。
                # 额外: 如果当前已在高山, 优先选**明显更低**的点, 便于脱离。
                if h_here is not None and h_here > MAX_ABS_HEIGHT_CM:
                    if h_there >= h_here - 500:      # 至少降 5m 才要
                        continue
            cands.append((int(tx), int(ty), d))
        _rnd.shuffle(cands)
        for tx, ty, d in cands[:4]:
            path = find_path_world(g, (cx, cy), (tx, ty), avoid_water=avoid_water)
            if not path:
                continue
            if any(g.is_water(cc, rr) for cc, rr in path.cells):
                continue
            return tx, ty, d, path

    return None

def main():
    from rkc_auto import common
    from rkc_auto.common import battle as B
    from rkc_auto.common import pad
    from rkc_auto.common import flee as F
    from rkc_auto.safety import pause
    from rkc_auto.nav import runner, guard, danger_monitor as mon
    from rkc_auto.nav import safeguard as SG
    from rkc_auto.nav.grid import Grid
    from rkc_auto.nav.planner import Planner
    from rkc_auto.run_route import move as M

    os.makedirs(TRAJ_DIR, exist_ok=True)
    _log("=" * 60)
    _log("永续跑图循环启动")
    _log("=" * 60)

    g = Grid(); pl = Planner(g)
    _log("地图加载完成: %d 连通域" % pl._nlabel)

    _tp_state = {"last_ts": 0.0, "count": 0, "pos": None}

    st = {"rounds": 0, "ok": 0, "fail": 0, "moved_m": 0.0, "battles": 0,
          "blocked": 0, "water_stops": 0, "consecutive_fail": 0, "start": time.time()}
    traj_path = os.path.join(TRAJ_DIR, "traj_%s.jsonl" % time.strftime("%Y%m%d_%H%M%S"))
    traj = open(traj_path, "a", encoding="utf-8")

    while True:
        # ── 用户暂停 → 唯一合法的停止 ──
        if pause.is_paused():
            _log("用户暂停, 停止循环")
            _save_stats(st)
            break

        st["rounds"] += 1
        rd = st["rounds"]
        try:
            # ── 0z 界面检查(最先, 用图像不用 player_state) ──
            # 2026-12-08 血的教训: 地图界面里游戏会**冻结角色状态机**,
            # moveMode 停在进入前的最后一帧(比如 6=FLY_GLIDING) 永不更新,
            # 而后端 player_state.uiState 仍是 "world"(它靠心跳判断)。
            # 结果: 循环以为"持续滑翔", 反复传送, 但地图一直是开着的。
            # 必须用**图像场景识别**判断真实界面。
            try:
                _sc = common.scene_state()
            except Exception:
                _sc = None
            if _sc and _sc[0] and _sc[0] != "大世界":
                # 区分战斗与普通界面: 战斗要走 flee, 不能用 close_map
                if str(_sc[0]).startswith("战斗"):
                    st["battles"] += 1
                    _log("轮%d 在战斗(%s), 逃跑(第%d次)" % (
                        rd, _sc[0], st["battles"]))
                    _fled = False
                    try:
                        _bd = B.detail()
                        if _bd.get("canFlee"):
                            _fled = bool(F.flee())
                        else:
                            # canFlee=False: 通常是结算/对话界面, 不是真战斗。
                            # 实测: packet=False(战斗已结束) 但 screen=True(界面还在),
                            # 此时 flee 完全无用, 需要按确认键关掉界面。
                            _log("  canFlee=False, 按 A 确认/关闭界面")
                            try:
                                pad.press("a", 300)
                            except Exception:
                                pass
                            time.sleep(1.5)
                            _sc2 = common.scene_state()
                            _fled = bool(_sc2 and _sc2[0] == "大世界")
                            if not _fled:
                                # 还不行就试 back 键
                                try:
                                    pad.press("back", 300)
                                except Exception:
                                    pass
                                time.sleep(1.2)
                                _sc3 = common.scene_state()
                                _fled = bool(_sc3 and _sc3[0] == "大世界")
                    except Exception as e:
                        _log("  逃跑异常: %s" % str(e)[:80])
                    if not _fled:
                        # 逃跑失败: 可能是 canFlee=False 的特殊战斗
                        st["battle_fail"] = st.get("battle_fail", 0) + 1
                        _log("  逃跑失败(%d/5), 检查是否能打" % st["battle_fail"])
                        if st["battle_fail"] >= 5:
                            _log("  连续逃跑失败 5 次, 该战斗无法逃跑, 停止(需要人工)")
                            st["battle_stuck"] = True
                            break
                        time.sleep(3)
                    else:
                        st["battle_fail"] = 0
                        time.sleep(1.5)
                    continue
                _log("轮%d 当前在「%s」界面, 先退出" % (rd, _sc[0]))
                try:
                    from . import teleport_quick as TQ3
                    TQ3.close_map(_log)
                except Exception as e:
                    _log("  关界面失败: %s" % str(e)[:80])
                    try:
                        from rkc_auto.common import pad as _pd
                        _pd.press("back", 300)
                    except Exception:
                        pass
                    time.sleep(1.5)
                continue

            # ── 0a 硬约束: 只在「真危险」时才中断 ──
            # 2026-12-08 修正: 原来 mode==6 一瞬间就报"状态不安全",
            # 但实测 z 15秒不变、mode 是瞬时的, 频繁误触发浪费大量轮次。
            # 正确判据: ① 体力低才管 ② 滑翔要看是否持续
            _ps0 = common.player_state()
            _mm0 = _ps0.get("moveMode")
            _cur0 = _ps0.get("staminaCur") or 0
            _max0 = _ps0.get("staminaMax") or 0
            _ratio0 = (_cur0 / _max0) if _max0 else 1.0
            # moveMode 只在移动时可信（静止时是历史残值）
            _mode_ok = guard.mode_trustworthy(_ps0)
            if not _mode_ok:
                _mm0 = None      # 不可信就不用它的值做判断

            # ① 体力低 —— 这是真危险（游泳/滑翔时体力不恢复）
            if _ratio0 < 0.30:
                _log("轮%d 体力 %.1f%% 过低, 先脱离/休息" % (rd, _ratio0 * 100))
                # 游泳是 8/9/10; 飞行是 4-7
                if _mm0 in (8, 9, 10):
                    _handle_water(g, "swim_to_shore", _log)
                elif _mm0 in (4, 5, 6, 7):
                    _handle_water(g, "teleport", _log)
                else:
                    _log("  陆地静止, 等体力恢复")
                    time.sleep(10)
                continue

            # ② 游泳(mode=4) —— 真在水里, 体力会掉
            if _mm0 in (8, 9, 10):
                _log("轮%d 在水中(mode=%s), 上岸" % (rd, _mm0))
                _handle_water(g, "swim_to_shore", _log)
                continue

            # ③ 滑翔(mode=5/6/7) —— 只在**持续**时才处理
            # 跑图经过高差地形时短暂 mode=6 是正常的, 不该中断
            if _mm0 in (4, 5, 6, 7):
                _glide = 0
                for _k in range(3):
                    time.sleep(0.8)
                    if common.player_state().get("moveMode") in (4, 5, 6, 7):
                        _glide += 1
                if _glide >= 3:
                    _log("轮%d 持续滑翔(mode=%s), 传送脱离" % (rd, _mm0))
                    _handle_water(g, "teleport", _log)
                    continue
            # ── 0 卡死检测(先于一切) ──
            # 实测: 体力0卡滑翔态时所有输入无效, 循环会空转到天荒地老
            if rd % 3 == 1:
                dz = SG.diagnose()
                if dz.get("reallyFrozen"):
                    _log("!! 角色卡死: pos=%s mode=%s 体力=%s 探针位移=%.0fcm" % (
                        dz["pos"], dz["moveMode"], dz["stamina"], dz.get("probeMoved", -1)))
                    _log("   所有输入无效, 停止循环并记录(需要人工介入)")
                    st["frozen"] = True
                    st["frozenInfo"] = dz
                    break
            # ── 1 危险检查 ──
            lvl, kind, msg, action = runner.check_danger()
            if lvl >= 3:
                _log("轮%d L3 %s: %s -> %s" % (rd, kind, msg, action))
                if kind in ("climb_suspect", "state_mismatch"):
                    # 爬墙/状态判错只能传送脱困（按键全部无效）
                    # 爬墙只能传送脱困（按键全部无效，实测 X/B/Y/Space 都不行）
                    _log("  疑似爬墙 -> 传送脱困")
                    try:
                        from . import teleport_quick as TQ4
                        if TQ4.touch_ok():
                            okC, whyC = TQ4.teleport_nearest(log=_log)
                            _log("  传送: ok=%s %s" % (okC, whyC))
                    except Exception as e:
                        _log("  传送异常: %s" % str(e)[:100])
                    time.sleep(2)
                    continue
                if action in ("teleport", "swim_to_shore"):
                    st["water_stops"] += 1
                    _handle_water(g, action, _log)
                continue
            if lvl == 2 and kind == "in_battle":
                st["battles"] += 1
                _log("轮%d 战斗%d, 逃跑" % (rd, st["battles"]))
                F.flee()
                time.sleep(0.8)
                continue
            if lvl == 2 and kind.startswith("swim"):
                st["water_stops"] += 1
                _log("轮%d 游泳体力低, 上岸" % rd)
                _handle_water(g, "swim_to_shore", _log)
                continue

            # ── 2 定位 ──
            p = common.position()
            if not p.get("x"):
                _log("轮%d 无位置数据, 等待" % rd)
                time.sleep(3)
                continue
            cx, cy = p.get("x"), p.get("y")
            c, r = g.to_cell(cx, cy)
            my_comp = int(pl._label[r, c])
            if my_comp <= 0:
                # 站在不可通行格里 —— 先走到最近的可通行格
                okE, tgtE = _escape_void(g, pl, cx, cy, _log)
                if okE:
                    st["consecutive_fail"] = 0
                    time.sleep(1)
                    continue
                _log("轮%d 域0 且周围无可通行格, 尝试传送" % rd)
                try:
                    from . import teleport_quick as TQ2
                    if TQ2.touch_ok():
                        TQ2.teleport_nearest(log=_log)
                except Exception:
                    pass
                time.sleep(2)
                continue

            # ── 3 选目标 ──
            tgt = _pick_target(g, pl, cx, cy, my_comp, log=_log)
            if not tgt:
                # 当前连通域里找不到目标 —— 说明被困在小岛/高地了, 传送换区域
                # 传送冷却: 25 秒内最多 2 次, 防止死循环反复传送
                _now_tp = time.time()
                if _now_tp - _tp_state["last_ts"] < 25 and _tp_state["count"] >= 2:
                    _log("轮%d 本域无目标, 但传送冷却中, 等一会" % rd)
                    time.sleep(8)
                    st["consecutive_fail"] += 1
                    if st["consecutive_fail"] >= MAX_CONSECUTIVE_FAIL:
                        _log("连续失败太多, 停止")
                        break
                    continue
                if _now_tp - _tp_state["last_ts"] > 60:
                    _tp_state["count"] = 0
                _tp_state["last_ts"] = _now_tp
                _tp_state["count"] += 1
                _log("轮%d 本域无目标(域%d), 尝试传送换区域" % (rd, my_comp))
                try:
                    from . import teleport_quick as TQ
                    if TQ.touch_ok():
                        okT, whyT = TQ.teleport_nearest(log=_log)
                        _log("  传送: ok=%s %s" % (okT, whyT))
                        if okT:
                            st["consecutive_fail"] = 0
                            time.sleep(2)
                            continue
                except Exception as e:
                    _log("  传送异常: %s" % str(e)[:100])
                st["consecutive_fail"] += 1
                _log("  传送也未成功, 失败计数 %d/%d" % (
                    st["consecutive_fail"], MAX_CONSECUTIVE_FAIL))
                time.sleep(5)
                if st["consecutive_fail"] >= MAX_CONSECUTIVE_FAIL:
                    _log("连续失败太多, 停止")
                    break
                continue
            tx, ty, dist_m, _path = tgt
            _log("轮%d 目标(%d,%d) %.0fm 从(%d,%d)" % (rd, tx, ty, dist_m/100, cx, cy))

            # 成本对比: 直走 vs 传送（体力<50% 时才比较, 避免每轮都算）
            if _ratio0 < 0.50:
                try:
                    _best, _opts = _plan_best_route(
                        g, pl, (cx, cy), (tx, ty),
                        _cur0, _max0, False, _log)
                    if _best and _best.get("name", "").startswith("传送"):
                        _log("  成本模型建议: %s 更优, 改为传送" % _best["name"])
                        from . import teleport_quick as TQ5
                        if TQ5.touch_ok():
                            okT5, whyT5 = TQ5.teleport_nearest(log=_log)
                            _log("  传送: ok=%s %s" % (okT5, whyT5))
                            time.sleep(2)
                            continue
                except Exception as e:
                    _log("  成本对比异常: %s" % str(e)[:80])

            # ── 4 执行 ──
            def on_round(ridx, cur, dist, moved, lv):
                st["moved_m"] += moved / 100.0
                if moved < 60:
                    st["blocked"] += 1
                try:
                    traj.write(json.dumps({"t": round(time.time(), 1),
                                           "x": cur[0], "y": cur[1],
                                           "d": round(dist), "m": round(moved),
                                           "lvl": lv}) + chr(10))
                    traj.flush()
                except Exception:
                    pass

            # A* 重试: 角色移动后可能短暂越界(格域=0), 重读位置后再规划
            ok, why = False, ""
            for _retry in range(3):
                p_now = common.position()
                cx2, cy2 = p_now.get("x"), p_now.get("y")
                if not cx2:
                    time.sleep(1.5)
                    continue
                c2, r2 = g.to_cell(cx2, cy2)
                if not g.in_bounds(c2, r2):
                    _log("  当前位置越界格(%d,%d), 等 1.5s 重试" % (c2, r2))
                    time.sleep(1.5)
                    continue
                ok, why = runner.plan_and_run(
                    (cx2, cy2), (tx, ty), grid=g, planner=pl,
                    log=lambda m: _log("  " + m), max_rounds=50, on_round=on_round)
                if ok or ("A*" not in str(why)):
                    break
                _log("  第%d次 A* 失败(%s)" % (_retry + 1, why))
                # 跨域失败重试同一点没意义 —— 直接放弃本轮, 下轮换目标
                break
            if ok:
                st["ok"] += 1
                st["consecutive_fail"] = 0
                _log("轮%d 完成: %s" % (rd, why))
            else:
                st["fail"] += 1
                st["consecutive_fail"] += 1
                _log("轮%d 未到达: %s" % (rd, why))

        except runner.StopRun as e:
            _log("轮%d StopRun: %s (action=%s)" % (rd, e.why, e.action))
            try:
                if e.action == "teleport":
                    _handle_water(g, "teleport", _log)
                elif e.action in ("swim_to_shore", "prefer_shore"):
                    _handle_water(g, "swim_to_shore", _log)
            except Exception:
                _log("  恢复失败: %s" % traceback.format_exc()[-200:])
            time.sleep(2)
        except Exception as e:
            # NotForeground 不是失败, 是"用户在用电脑" —— 等待而不是计数
            if type(e).__name__ == "NotForeground" or "不是前台窗口" in str(e):
                if not _wait_for_focus(1800, _log):
                    break
                st["consecutive_fail"] = 0
                continue
            _log("轮%d 异常 %s: %s" % (rd, type(e).__name__, str(e)[:150]))
            _log("  %s" % traceback.format_exc()[-300:])
            try:
                M.stop_now()
            except Exception:
                pass
            st["consecutive_fail"] += 1
            if st["consecutive_fail"] >= MAX_CONSECUTIVE_FAIL:
                _log("连续异常 %d 次, 停止" % st["consecutive_fail"])
                break
            time.sleep(3)

        _save_stats(st)
        time.sleep(ROUND_SLEEP_S)

    traj.close()
    st["end"] = time.time()
    _save_stats(st)
    _log("=" * 60)
    _log("循环结束: %d轮 成功%d 失败%d 位移%.1fkm 战斗%d 卡住%d" % (
        st["rounds"], st["ok"], st["fail"], st["moved_m"]/1000,
        st["battles"], st["blocked"]))
    _log("=" * 60)


def _wait_for_focus(max_wait_s=1800, log=None):
    """等游戏窗口回到前台。失焦不算失败, 只是暂停。

    实测(2026-12-08 02:32): 用户浏览器抢焦点后, Windows 不允许非前台进程
    抢回来(前台锁超时被设为 INFINITE)。所以只能等 —— 用户回来切回游戏就恢复。
    最多等 max_wait_s(默认30分钟), 超时才真正放弃。
    """
    lg = log or _log
    from rkc_auto import common
    t0 = time.time()
    lg("失焦, 等待游戏回到前台(最多 %d 分钟)..." % (max_wait_s // 60))
    while time.time() - t0 < max_wait_s:
        ok, why = common.window_ok()
        if ok:
            lg("已恢复前台, 继续 (等了 %.0f 秒)" % (time.time() - t0))
            return True
        time.sleep(5)
    lg("等待超时, 停止")
    return False


def _handle_water(g, action, log):
    """水中脱困: 游向最近岸 或 传送。"""
    from rkc_auto import common
    from rkc_auto.common import pad
    from rkc_auto.run_route import move as M
    from rkc_auto.nav import guard
    p = common.position()
    ps = common.player_state()
    if not p.get("x"):
        return
    cx, cy = p.get("x"), p.get("y")
    c0, r0 = g.to_cell(cx, cy)
    best = None
    for rad_m in range(20, 1200, 20):
        rad = int(rad_m * 100 / g.spacing)
        for dc in range(-rad, rad+1, 2):
            for dr in (-rad, rad):
                c, r = c0+dc, r0+dr
                if not g.in_bounds(c, r): continue
                if g.height(c, r) is None or g.is_water(c, r): continue
                d = math.hypot(dc, dr) * g.spacing
                if best is None or d < best[0]: best = (d, c, r)
        if best and best[0] < rad_m * 100 + 400: break
    if not best:
        log("  找不到陆地")
        return
    d, c, r = best
    tx, ty = g.to_world(c, r)
    log("  %s: 向岸(%.0f,%.0f) %.0fm" % (action, tx, ty, d/100))
    if action == "teleport" or d > 200000:
        # 优先用 teleport_quick（触摸点击，实测 936m 成功）
        try:
            from . import teleport_quick as TQ
            if TQ.touch_ok():
                ok, why = TQ.teleport_nearest(log=log)
                log("  teleport_quick: ok=%s %s" % (ok, why))
                if ok:
                    return
        except Exception as e:
            log("  teleport_quick 失败: %s" % str(e)[:100])
        # 兜底: 原 TeleportFlow
        try:
            from rkcctl.teleport_flow import TeleportFlow
            tps = common.get("/api/script/teleports?account=" + common.account())
            if isinstance(tps, list) and tps:
                tp = tps[0]
                tf = TeleportFlow(verbose=False)
                res = tf.run({"u": tp["u"], "v": tp["v"]})
                log("  传送: ok=%s %s" % (res.ok, res.msg[:60]))
        except Exception as e:
            log("  传送失败: %s" % str(e)[:100])
    else:
        for seg in range(5):
            ps = common.player_state()
            # 2026-12-08 修正: 原来只判 moveMode != 4, 但角色可能卡在 6(滑翔)/7(飞行静止),
            # 导致每次都说"已脱离游泳"却实际没动。改成判断是否真的在陆地(mode==1/2)。
            mm = ps.get("moveMode")
            # all.pb 枚举: 1-3 陆地, 4-7 飞行, 8-10 游泳, 11-14 攀爬
            if mm in (1, 2, 3, 100):
                log("  已在陆地 (mode=%s)" % mm)
                return
            if mm in (4, 5, 6, 7):
                log("  卡在滑翔态(mode=%s), 尝试落地" % mm)
                try:
                    pad.press("a", 250)   # A 键在游戏中常映射跳跃/确认
                except Exception:
                    pass
                time.sleep(1.0)
            p = common.position()
            M.move_to(tx, ty, stop_dist=200, log=lambda *a: None, max_ms=25000)
        log("  游了5段仍未脱离")


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        _log("手动中断")