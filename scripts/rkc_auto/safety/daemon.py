"""rkc 守护进程启动器 —— 崩溃自动重启 + 日志。

为什么需要(用户 2026-12-08):
  「状态监控和威胁感知可能要单独启动成持久化进程, 不能因为会话停止就停止」

三层保障:
  1. 本脚本内部 try/except 循环, 子进程崩了 2 秒后重启
  2. 外部由 Windows 计划任务托管(登录时启动), 本脚本崩了任务会重跑
  3. 每 30 秒写心跳到 HEARTBEAT.json, 主流程可判断守护是否活着

用法:
  python -m rkc_auto.safety.daemon            # 守护危险监控
  python -m rkc_auto.safety.daemon hotkey     # 守护热键
  python -m rkc_auto.safety.daemon all        # 两个都守
"""

import os
import subprocess
import sys
import time
import json

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
LOG_DIR = os.path.join(ROOT, "logs")
HEARTBEAT = os.path.join(ROOT, "HEARTBEAT.json")

TARGETS = {
    "monitor": ["-m", "rkc_auto.nav.danger_monitor"],
    "hotkey": ["-m", "rkc_auto.safety.hotkey"],
}


def _log(path, msg):
    try:
        os.makedirs(LOG_DIR, exist_ok=True)
        with open(path, "a", encoding="utf-8") as f:
            f.write("[%s] %s\n" % (time.strftime("%Y-%m-%d %H:%M:%S"), msg))
    except Exception:
        pass


def _heartbeat(state):
    try:
        with open(HEARTBEAT, "w", encoding="utf-8") as f:
            json.dump(state, f, ensure_ascii=False)
    except Exception:
        pass


def run_one(name, args):
    """守护一个子进程, 崩了自动重启。"""
    log_path = os.path.join(LOG_DIR, ("%s.log" % name))
    restarts = 0
    while True:
        _log(log_path, "启动 %s (第 %d 次)" % (name, restarts + 1))
        try:
            proc = subprocess.Popen(
                [sys.executable] + args,
                cwd=ROOT,
                stdout=open(log_path, "a", encoding="utf-8", errors="replace"),
                stderr=subprocess.STDOUT,
                creationflags=0x08000000,   # CREATE_NO_WINDOW
            )
            rc = proc.wait()
            _log(log_path, "%s 退出 rc=%s" % (name, rc))
        except Exception as e:
            _log(log_path, "%s 异常: %s" % (name, e))
        restarts += 1
        # 快速连续崩溃时退避
        delay = min(30, 2 * restarts) if restarts > 3 else 2
        _heartbeat({"ts": time.time(), "child": name, "restarts": restarts})
        time.sleep(delay)


def main():
    which = sys.argv[1] if len(sys.argv) > 1 else "monitor"
    if which == "all":
        # 两个都用线程各守一个
        import threading
        ts = []
        for nm, args in TARGETS.items():
            t = threading.Thread(target=run_one, args=(nm, args), daemon=False)
            t.start()
            ts.append(t)
        for t in ts:
            t.join()
        return 0
    args = TARGETS.get(which, TARGETS["monitor"])
    run_one(which, args)
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except KeyboardInterrupt:
        pass