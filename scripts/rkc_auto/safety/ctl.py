"""守护进程管理 —— 手动启停，脱离调用方会话。

用户要求(2026-12-08):
  「自启动倒是没必要, 这个服务又不是时时刻刻都在用,
   你需要的时候启动成为后台脚本就行, 会话停止也不会停止的那种,
   需要的时候你手动退出」

所以不做计划任务, 改为按需启动:
  start   启动守护(危险监控 + 暂停热键), 脱离当前会话, 关闭终端也不停
  stop    停止守护及其子进程
  status  查看运行状态 + DANGER.json 新鲜度

用法:
  python -m rkc_auto.safety.ctl start
  python -m rkc_auto.safety.ctl stop
  python -m rkc_auto.safety.ctl status
"""

import json
import os
import subprocess
import sys
import time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.abspath(os.path.join(HERE, "..", ".."))
PIDFILE = os.path.join(ROOT, "DAEMON.pid")
DANGER = os.path.join(ROOT, "DANGER.json")
HEARTBEAT = os.path.join(ROOT, "HEARTBEAT.json")
LOG_DIR = os.path.join(ROOT, "logs")

DETACHED_PROCESS = 0x00000008
CREATE_NEW_PROCESS_GROUP = 0x00000200
CREATE_NO_WINDOW = 0x08000000


def _alive(pid):
    """进程是否还活着(不依赖 psutil)。"""
    try:
        out = subprocess.run(
            ["tasklist", "/FI", "PID eq %d" % int(pid), "/NH"],
            capture_output=True, text=True, timeout=8).stdout
        return str(pid) in out
    except Exception:
        return False


def _read_pid():
    try:
        with open(PIDFILE, encoding="utf-8") as f:
            return int(json.load(f)["pid"])
    except Exception:
        return None


def cmd_start():
    pid = _read_pid()
    if pid and _alive(pid):
        print("已在运行 (PID %d)" % pid)
        return 0
    os.makedirs(LOG_DIR, exist_ok=True)
    logf = open(os.path.join(LOG_DIR, "daemon.out"), "a", encoding="utf-8", errors="replace")
    # DETACHED_PROCESS: 完全脱离父进程的 console/会话, 关闭终端不会停
    p = subprocess.Popen(
        [sys.executable, "-m", "rkc_auto.safety.daemon", "all"],
        cwd=ROOT,
        stdout=logf, stderr=subprocess.STDOUT,
        creationflags=DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW,
        close_fds=True,
    )
    with open(PIDFILE, "w", encoding="utf-8") as f:
        json.dump({"pid": p.pid, "at": time.time()}, f)
    print("已启动 (PID %d)，脱离会话独立运行" % p.pid)
    print("日志: %s" % os.path.join(LOG_DIR, "daemon.out"))
    return 0


def cmd_stop():
    stopped = []
    pid = _read_pid()
    if pid and _alive(pid):
        subprocess.run(["taskkill", "/PID", str(pid), "/T", "/F"],
                       capture_output=True, timeout=15)
        stopped.append(pid)
    # 兜底: 按命令行清理残留子进程
    for pat in ("danger_monitor", "rkc_auto.safety.hotkey"):
        try:
            r = subprocess.run(
                ["powershell", "-NoProfile", "-Command",
                 "Get-CimInstance Win32_Process -Filter \"name='python.exe'\" | "
                 "Where-Object { $_.CommandLine -like '*%s*' } | "
                 "ForEach-Object { Stop-Process -Id $_.ProcessId -Force; $_.ProcessId }" % pat],
                capture_output=True, text=True, timeout=20)
            for ln in (r.stdout or "").split():
                if ln.strip().isdigit():
                    stopped.append(int(ln))
        except Exception:
            pass
    try:
        os.remove(PIDFILE)
    except Exception:
        pass
    if stopped:
        print("已停止: %s" % ", ".join(str(x) for x in sorted(set(stopped))))
    else:
        print("没有在运行的守护进程")
    return 0


def cmd_status():
    pid = _read_pid()
    running = bool(pid and _alive(pid))
    print("守护主进程: %s" % (("运行中 PID %d" % pid) if running else "未运行"))

    # 子进程
    for pat, label in (("danger_monitor", "危险监控"), ("rkc_auto.safety.hotkey", "暂停热键")):
        try:
            r = subprocess.run(
                ["powershell", "-NoProfile", "-Command",
                 "(Get-CimInstance Win32_Process -Filter \"name='python.exe'\" | "
                 "Where-Object { $_.CommandLine -like '*%s*' }).ProcessId" % pat],
                capture_output=True, text=True, timeout=15)
            pids = [x.strip() for x in (r.stdout or "").split() if x.strip().isdigit()]
            print("  %-8s %s" % (label, ("PID " + ",".join(pids)) if pids else "未运行"))
        except Exception as e:
            print("  %-8s 查询失败: %s" % (label, str(e)[:40]))

    # DANGER.json 新鲜度
    try:
        with open(DANGER, encoding="utf-8") as f:
            d = json.load(f)
        age = time.time() - d.get("ts", 0)
        print("")
        print("危险状态 (%s 秒前):" % round(age, 1))
        print("  online=%s  pos=(%s,%s)" % (d.get("online"), d.get("x"), d.get("y")))
        print("  体力 %.1f%%  水中=%s  战斗=%s" % (
            (d.get("staminaRatio") or 0) * 100, d.get("swimming"), d.get("inBattle")))
        lvl = d.get("maxLevel") or 0
        if lvl:
            for r in (d.get("risks") or [])[:3]:
                print("  [L%d] %s: %s" % (r.get("level"), r.get("kind"), r.get("msg")))
        else:
            print("  无危险")
    except Exception:
        print("")
        print("危险状态: 无数据（监控未运行过）")
    return 0


def main():
    cmd = sys.argv[1] if len(sys.argv) > 1 else "status"
    if cmd == "start":
        return cmd_start()
    if cmd == "stop":
        return cmd_stop()
    if cmd == "status":
        return cmd_status()
    print("用法: python -m rkc_auto.safety.ctl [start|stop|status]")
    return 1


if __name__ == "__main__":
    raise SystemExit(main())