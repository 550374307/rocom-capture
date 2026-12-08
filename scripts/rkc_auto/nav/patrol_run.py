"""巡检执行器 —— 按最优路线跑站并扫描异色。

用户需求: 「全图巡检不需要捕捉，只需要发现就行」

流程:
  1. 规划路线（patrol.plan_patrol_with_teleport）
  2. 逐站: 寻路走过去 -> 停留等 AOI -> 扫异色
  3. 发现异色记录坐标+种类
  4. 全程记录日志（站序/里程/发现）

输出: patrol_log.jsonl（每站一行）
"""

import json
import math
import os
import time

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
LOG = os.path.join(ROOT, "patrol_log.jsonl")
STATE = os.path.join(ROOT, "patrol_state.json")

DWELL_S = 4.0          # 每站停留秒数（等 AOI 推送）
FOCUS_WAIT_S = 600     # 失焦时最多等 10 分钟（用户可能在看别的窗口）


def _wait_focus(log=None, max_s=FOCUS_WAIT_S):
    """等游戏回到前台。失焦不算失败，只是暂停。

    实测: 用户切到浏览器后, 游戏立即失焦, 所有输入无效。
    巡检不能因此中断 —— 用户可能只是看了眼别的窗口。
    """
    from .. import common
    import time as _t
    log = log or _log
    ok, why = common.window_ok()
    if ok:
        return True
    log("失焦(%s), 最多等 %d 秒..." % (why, max_s))
    t0 = _t.time()
    while _t.time() - t0 < max_s:
        _t.sleep(3)
        ok, why = common.window_ok()
        if ok:
            log("已恢复前台（等了 %.0f 秒）" % (_t.time() - t0))
            return True
    log("等待超时, 巡检停止")
    return False
MAX_STATIONS = 50      # 安全上限


# ── 巡检上报（Web 巡检 Tab 的数据来源）──────────────────────
# 巡检跑到哪、发现什么，都写进服务端 patrol_run / patrol_station / shiny_found，
# 这样 Web 的「巡检」页能实时看进度。写失败不影响巡检本身。
_API = {}


def _api(method, path, body=None):
    """调服务端巡检 API。失败只记一次日志，不抛。"""
    import ssl
    import urllib.request as _req
    from .. import common
    key = (method, path)
    if _API.get(key) is False:
        return None
    url = common.RO + path
    try:
        ctx = ssl._create_unverified_context()
        data = None
        hdrs = {}
        if body is not None:
            data = json.dumps(body, ensure_ascii=False).encode("utf-8")
            hdrs["Content-Type"] = "application/json"
        rq = _req.Request(url, data=data, headers=hdrs, method=method)
        resp = _req.urlopen(rq, timeout=12, context=ctx).read().decode()
        _API[key] = True
        return json.loads(resp) if resp else {}
    except Exception:
        if key not in _API:
            _API[key] = False
            print("  上报失败(%s %s)，后续跳过" % (method, path), flush=True)
        return None


def _api_ok():
    """探测服务端巡检 API 是否存在。"""
    d = _api("GET", "/api/script/patrol/stats")
    return bool(d is not None and d.get("ok", True))


def _log(msg):
    line = "[%s] %s" % (time.strftime("%H:%M:%S"), msg)
    print(line, flush=True)


def run_patrol(radius_m=150.0, max_stations=MAX_STATIONS, log=_log):
    """执行巡检。返回统计。"""
    from .. import common
    from . import patrol
    from . import shots as SH
    from . import runner
    from ..run_route import move as M
    from ..safety import pause

    p = common.position()
    cur = (p.get("x"), p.get("y"))
    if not cur[0]:
        return {"ok": False, "reason": "无位置数据"}

    log("=" * 56)
    log("全图巡检启动")
    log("=" * 56)
    log("起点 (%d,%d) 半径 %.0fm" % (cur[0], cur[1], radius_m))

    # ── 路线规划：覆盖优先（用户 2026-12-08 明确）
    #
    # 巡检目的是「看地图上有没有刷异色/炫彩」，所以主目标是**覆盖刷新区域**，
    # 不是几何扫掠。实测对比：
    #    扫掠版 130 站 / 150m -> 覆盖 1045/5042 = 21%
    #    覆盖版 200 站 / 150m -> 覆盖 1746/1795 = 97%
    # 因为刷新区域不均匀分布，几何扫掠大片穿过空地。
    #
    # 算法: 贪心集合覆盖选点 -> 补点压段长 -> 最近邻+2-opt 排序 -> 后处理
    from . import wildcfg as W
    from . import cover as CV
    st_cfg = W.stats()
    log("配置数据: %d 行 / %d area / %d 精灵" % (
        st_cfg["rows"], st_cfg["areas"], st_cfg["pets"]))

    log("加载地图...")
    from .grid import Grid
    from .planner import Planner
    _g = Grid()
    _pl = Planner(_g)
    run_patrol._g = _g
    run_patrol._pl = _pl

    log("覆盖优先规划（半径 %.0fm）..." % CV.COVER_R_M)
    areas = [a for a in W.load() if a["sceneResId"] == 10003]
    _plan = CV.plan_coverage(areas, cur,
                             max_stations=max_stations,
                             cover_r_m=CV.COVER_R_M,
                             log=log, grid=_g, planner=_pl)
    if not _plan.get("ok"):
        return {"ok": False, "reason": _plan.get("reason", "规划失败")}
    stations = _plan["stations"]
    log("  站点 %d 个 / 里程 %.1f km / 覆盖 %.0f%%" % (
        _plan["nStations"], _plan["totalKm"], _plan["coveragePct"]))

    # 向服务端登记本轮巡检（Web 巡检 Tab 靠这个显示进度）
    _run_id = None
    if _api_ok():
        _r = _api("POST", "/api/script/patrol/begin", {
            "radiusM": radius_m,
            "sceneResId": 10003,
            "stations": [
                {"x": st["cx"], "y": st["cy"],
                 "nArea": st.get("nArea", 0), "nPet": st.get("nPet", 0)}
                for st in stations
            ],
        })
        _run_id = (_r or {}).get("runId")
        log("上报: runId=%s" % _run_id)
    else:
        log("服务端无巡检 API, 仅写本地文件")

    _shots = SH.RunShots(tag="r%.0fm" % radius_m)
    log("截图存档: %s" % _shots.dir)

    f = open(LOG, "a", encoding="utf-8")
    found = []
    done = 0
    t0 = time.time()

    for i, st in enumerate(stations):
        if pause.is_paused():
            log("用户暂停, 停止巡检")
            break

        # 失焦时等待而非失败
        if not _wait_focus(log):
            break

        tx, ty = st["cx"], st["cy"]
        p = common.position()
        cx, cy = p.get("x"), p.get("y")
        if not cx:
            time.sleep(2)
            continue
        d = math.hypot(tx - cx, ty - cy) / 100.0
        log("站 %d/%d (%d,%d) 距 %.0fm  %d点/%d种" % (
            i + 1, len(stations), tx, ty, d, st["n"], st["nCfg"]))

        # 检查战斗并逃跑（runner 内部会中断移动, 但不负责逃跑）
        try:
            from ..common import battle as _B, flee as _F
            _bd = _B.detail()
            if _bd.get("inBattle"):
                log("  进入战斗, 逃跑...")
                for _k in range(3):
                    if _F.flee_once():
                        break
                    time.sleep(1.0)
                log("  逃跑结果: inBattle=%s" % _B.detail().get("inBattle"))
                time.sleep(0.6)
                p_now = common.position()
                if p_now.get("x"):
                    cx, cy = p_now["x"], p_now["y"]
        except Exception as e:
            log("  逃跑异常: %s" % str(e)[:80])

        # 走过去（用 runner 的完整链路: A* 规划 + 危险检查 + 战斗处理）
        moved = 0.0
        if d > 30:
            try:
                _g = run_patrol._g
                _pl = run_patrol._pl
                t_move = time.time()
                ok_m, why_m = runner.plan_and_run(
                    (cx, cy), (tx, ty), grid=_g, planner=_pl,
                    log=lambda m: log("    " + m), max_rounds=40)
                p_after = common.position()
                moved = math.hypot((p_after.get("x") or cx) - cx,
                                   (p_after.get("y") or cy) - cy)
                log("  移动 %.0fm 用时 %.0fs ok=%s %s" % (
                    moved / 100.0, time.time() - t_move, ok_m, why_m))
            except Exception as e:
                log("  移动异常: %s: %s" % (type(e).__name__, str(e)[:100]))

        # 到达后立刻截图存档（用户要求：每站一张，用于事后复核）
        _img = SH.grab_window()
        _fp = _shots.save(i + 1, tx, ty, _img)
        if _fp:
            log("  截图 %s (%.0fKB)" % (
                os.path.basename(_fp), os.path.getsize(_fp) / 1024.0))

        # 停留等 AOI
        time.sleep(DWELL_S)

        # 扫异色
        hits = []
        try:
            hits = patrol.scan_shiny_from_wilds()
        except Exception as e:
            log("  扫描异常: %s" % str(e)[:80])

        rec = {
            "t": round(time.time(), 1),
            "idx": i,
            "x": tx, "y": ty,
            "nPoints": st["n"],
            "nCfg": st["nCfg"],
            "movedM": round(moved / 100.0, 1),
            "hits": hits,
        }
        if _run_id:
            _api("POST", "/api/script/patrol/station", {
                "runId": _run_id,
                "idx": i,
                "status": "found" if hits else "done",
                "hitsJson": json.dumps(hits, ensure_ascii=False),
            })
        f.write(json.dumps(rec, ensure_ascii=False) + chr(10))
        f.flush()

        if hits:
            for h in hits:
                log("  *** 发现! %s Lv%s shiny=%s glass=%s" % (
                    h.get("species"), h.get("lv"), h.get("shiny"), h.get("glassType")))
            found.extend(hits)
        else:
            log("  无异色")

        done += 1

    f.close()
    _shots.close()
    _st = SH.stats()
    log("截图统计: 本轮 %d 张 %.1fMB, 共保留 %d 轮 %.1fMB" % (
        _shots.n, _shots.bytes / (1024*1024),
        _st["runs"], _st["totalMB"]))
    el = time.time() - t0
    out = {
        "ok": True,
        "stationsPlanned": len(stations),
        "stationsDone": done,
        "elapsedMin": round(el / 60.0, 1),
        "shinyFound": len(found),
        "hits": found,
    }
    with open(STATE, "w", encoding="utf-8") as s:
        json.dump(out, s, ensure_ascii=False, indent=1)

    if _run_id:
        _api("POST", "/api/script/patrol/end",
             {"runId": _run_id, "status": "done"})

    log("=" * 56)
    log("巡检结束: %d/%d 站, %.1f 分钟, 发现异色 %d" % (
        done, len(stations), el / 60.0, len(found)))
    log("=" * 56)
    return out


if __name__ == "__main__":
    import sys
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
    if root not in sys.path:
        sys.path.insert(0, root)
    r = run_patrol()
    print(json.dumps(r, ensure_ascii=False)[:500])