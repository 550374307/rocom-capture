"""独立危险监控进程 —— 一直跑，主流程读状态避让。

用户指出的核心问题(2026-12-08):
  「危险感知应该是独立进程在跑的, 要一直跑才行。
   你如果收到战斗包了, 那不就说明早就进入战斗了嘛,
   这样就不能提前避免威胁了」

设计:
  本进程**独立常驻**, 每 POLL_MS 检查:
    - 体力 / 是否在水中 / 还能游多久
    - 周围 3~8m 的威胁野怪(按攻击性分档)
    - 是否已进战斗
  结果写入 DANGER.json, 主流程每步读它做决策。

为什么比「主流程里查」好: 主流程推杆/等结果是阻塞的, 查不了。
独立进程不受阻塞影响, 能真正做到持续预警。

用法: python -m rkc_auto.nav.danger_monitor
"""

import json
import os
import threading
import sys
import time

POLL_MS = 200

# 体力历史 (ts, cur)，用于反推实测速率。
# 爬墙时不发移动包，moveMode 是残值，只能靠体力速率反推状态错误。
_sta_history = []
HIST_KEEP_S = 20.0
STATE_PATH = os.path.abspath(os.path.join(
    os.path.dirname(os.path.abspath(__file__)), "..", "..", "DANGER.json"))


def _write_state(d):
    # tmp 名必须唯一：多个进程可能同时写状态（危险监控 / 独立看护 / 调试脚本）。
    # 原来用固定 ".tmp"，并发写会互相覆盖 —— 实测环境只有一个写者所以没暴露，
    # 但一旦拆成多进程（战斗监视 / 焦点守卫 / AOI 缓存）立刻会踩。
    tmp = "%s.%d.%d.tmp" % (STATE_PATH, os.getpid(), threading.get_ident())
    try:
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(d, f, ensure_ascii=False)
        os.replace(tmp, STATE_PATH)
    except Exception:
        pass


def read_state():
    """主流程调用: 读当前危险状态。文件不存在返回 stale。"""
    try:
        with open(STATE_PATH, encoding="utf-8") as f:
            d = json.load(f)
        age = time.time() - d.get("ts", 0)
        d["stale"] = age > 2.0
        d["ageSec"] = round(age, 2)
        return d
    except FileNotFoundError:
        return {"stale": True, "reason": "监控进程未启动"}
    except Exception as e:
        return {"stale": True, "reason": str(e)[:60]}


def main():
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
    if root not in sys.path:
        sys.path.insert(0, root)
    from rkc_auto import common
    from rkc_auto.nav import guard
    from rkc_auto.safety import pause

    print("=" * 56)
    print("  rkc 危险监控 (独立进程)")
    print("=" * 56)
    print("  轮询 %dms   状态文件:" % POLL_MS)
    print("  " + STATE_PATH)
    print("  Ctrl+C 停止")
    print("=" * 56)
    sys.stdout.flush()

    last_log = 0
    while True:
        t0 = time.time()
        try:
            if pause.is_paused():
                _write_state({"ts": time.time(), "paused": True, "risks": [], "maxLevel": 0})
                time.sleep(POLL_MS / 1000.0)
                continue
            pos = common.player_state()
            if not pos.get("online"):
                _write_state({"ts": time.time(), "online": False, "risks": [], "maxLevel": 0})
                time.sleep(POLL_MS / 1000.0)
                continue
            # 体力预测: 用速率推算, 不信单次读数的瞬时值
            guard.TRACKER.update(pos)
            # 维护体力历史，用于实测速率反推
            _sc_now = pos.get("staminaCur")
            _sm_now = pos.get("staminaMax") or 0
            if _sc_now is not None and _sm_now > 0:
                _tnow = time.time()
                _sta_history.append((_tnow, float(_sc_now)))
                while _sta_history and _tnow - _sta_history[0][0] > HIST_KEEP_S:
                    _sta_history.pop(0)
            pred = guard.TRACKER.predict()
            pred_ratio = guard.TRACKER.ratio()
            secs_left = guard.TRACKER.seconds_left(floor=0.05 * (pos.get("staminaMax") or 1))
            # 状态判错检测: 实测体力变化与 moveMode 预测不符
            _mism, _pred, _act, _hint = guard.detect_state_mismatch(
                guard.TRACKER, _sta_history, status=pos.get("staminaStatus"))
            # 爬墙嫌疑（爬墙不发移动包，只能间接推）
            _cscore, _creasons = guard.suspect_climbing(
                pos, guard.TRACKER, _sta_history)

            risks = guard.assess(pos)
            if _cscore >= 3:
                risks.insert(0, guard.Danger(3, "climb_suspect",
                    "疑似爬墙(score=%d): %s" % (_cscore, "; ".join(_creasons)),
                    {"score": _cscore, "reasons": _creasons}))
            elif _cscore == 2:
                risks.append(guard.Danger(1, "climb_suspect",
                    "状态可疑(score=%d): %s" % (_cscore, "; ".join(_creasons)),
                    {"score": _cscore}))
            if _mism:
                # 提升为 L2: 让主循环知道"状态不可信, 别硬跑"
                risks.insert(0, guard.Danger(2, "state_mismatch", _hint,
                                             {"predicted": _pred, "actual": _act,
                                              "action": "teleport"}))
            esc, why, action = guard.need_escape_water(pos)
            bst = common.battle_state()
            state = {
                "ts": time.time(), "online": True, "paused": False,
                "x": pos.get("x"), "y": pos.get("y"), "z": pos.get("z"),
                "staminaRatio": pos.get("staminaRatio"),
                "staminaCur": pos.get("staminaCur"),
                "moveMode": pos.get("moveMode"),
                "swimming": bool(pos.get("swimming")),
                "swimSecLeft": guard.swim_time_left(pos),
                "staminaPredicted": pred,
                "staminaPredictedRatio": pred_ratio,
                "staminaSecsLeft": secs_left,
                "staminaReliable": guard.TRACKER.reliable(),
                "stateMismatch": _mism,
                "climbSuspect": _cscore,
                "climbReasons": _creasons,
                "staminaPredictedRate": _pred,
                "staminaActualRate": _act,
                "inBattle": bool(bst.get("inBattle")),
                "canFlee": bst.get("canFlee"),
                "escapeWater": esc, "escapeReason": why, "escapeAction": action,
                "risks": [{"level": r.level, "kind": r.kind, "msg": r.msg,
                           "data": (r.data if isinstance(r.data, dict) else {})} for r in risks],
                "maxLevel": max([r.level for r in risks], default=0),
            }
            _write_state(state)
            now = time.time()
            if risks and now - last_log > 1.5:
                last_log = now
                top = risks[0]
                print("[%s] L%d %s: %s" % (
                    time.strftime("%H:%M:%S"), top.level, top.kind, top.msg), flush=True)
        except Exception as e:
            _write_state({"ts": time.time(), "error": type(e).__name__ + ": " + str(e)[:80],
                          "risks": [], "maxLevel": 0})
        el = time.time() - t0
        time.sleep(max(0.02, POLL_MS / 1000.0 - el))


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        print("监控已停止")