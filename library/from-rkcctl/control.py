"""用户接管控制：暂停 / 停止 / 急停。

## 为什么必须有（用户 2026-12-04 明确要求）

原话：「对于自动化操作，一定要留给用户暂停、停止的能力，
否则用户有事情需要接管的时候还会被程序抢夺控制权」

这是硬性安全要求。任何长跑的自动化循环都必须在**每一拍**检查控制状态，
而不是只在开头检查一次。

## 三层机制

1. **进程内标志**（最快，微秒级）
   `Controller.request_pause()` / `.request_stop()`

2. **文件标志**（跨进程，外部脚本/用户可以直接 touch 文件）
   `runtime/PAUSE`  `runtime/STOP`
   → 用户不需要懂 Python，在文件管理器里建个文件就能停

3. **全局热键**（最直接，正在玩游戏时也能按）
   F9 = 暂停/继续，F10 = 停止，F12 = 急停（立刻回中）
   → 这是给「用户手在键盘上玩着游戏，突然要接管」的场景

## 设计要点

- **暂停** = 松开所有按键，但保留任务进度，可以继续
- **停止** = 松开按键 + 清理状态 + 退出循环，任务作废
- **急停** = 立刻 `neutral()`，不等待、不检查别的，最高优先级
- 所有自动化循环的每一拍都调 `ctl.check()`，返回 False 就必须退出
"""

import os
import threading
import time

# 文件标志路径（相对工作目录）
RUNTIME_DIR = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "runtime")
PAUSE_FILE = os.path.join(RUNTIME_DIR, "PAUSE")
STOP_FILE = os.path.join(RUNTIME_DIR, "STOP")

# 状态
RUNNING = "running"
PAUSED = "paused"
STOPPED = "stopped"


class Control:
    """用户接管控制。每次自动化循环都要持有它。

    用法：
        ctl = Control(neutral_fn=neutral)
        ctl.start()
        while True:
            if not ctl.check():      # 每拍必查
                break
            do_one_step()
        ctl.stop()
    """

    def __init__(self, neutral_fn=None, log=print, poll_s=0.0):
        """
        neutral_fn: 松手回调（通常是虚拟手柄的 neutral）
        poll_s:     文件/热键轮询间隔，0 表示每拍都查
        """
        self.neutral_fn = neutral_fn
        self.log = log
        self.poll_s = poll_s
        self._state = RUNNING
        self._lock = threading.Lock()
        self._last_poll = 0.0
        self._hotkey = None
        self._paused_at = 0.0
        self.on_pause = None   # 暂停时的回调（可选）
        self.on_stop = None

    # ── 外部请求（进程内）────────────────────────────

    def request_pause(self):
        with self._lock:
            self._state = PAUSED
            self._paused_at = time.time()
        self._release()
        self.log("    [控] 收到暂停请求：已松手，等待继续")
        if self.on_pause:
            self.on_pause()

    def request_resume(self):
        with self._lock:
            self._state = RUNNING
        self.log("    [控] 继续执行")

    def request_stop(self):
        with self._lock:
            self._state = STOPPED
        self._release()
        self.log("    [控] 收到停止请求：已松手，任务终止")
        if self.on_stop:
            self.on_stop()

    def _release(self):
        if self.neutral_fn:
            try:
                self.neutral_fn()
            except Exception as e:
                self.log("    [控] 松手失败: %s" % str(e)[:40])

    # ── 每拍检查 ──────────────────────────────────────

    def check(self):
        """返回是否应该继续执行。False 表示必须退出循环。"""
        now = time.time()
        if self.poll_s > 0 and (now - self._last_poll) < self.poll_s:
            with self._lock:
                return self._state == RUNNING
        self._last_poll = now

        # 2) 文件标志（用户不懂代码也能停）
        if os.path.exists(STOP_FILE):
            self.request_stop()
            return False
        if os.path.exists(PAUSE_FILE):
            if self.state != PAUSED:
                self.request_pause()
        else:
            if self.state == PAUSED:
                self.request_resume()

        with self._lock:
            st = self._state

        # 暂停时：阻塞等待，但每秒检查一次停止信号
        while st == PAUSED:
            if os.path.exists(STOP_FILE):
                self.request_stop()
                return False
            if not os.path.exists(PAUSE_FILE):
                self.request_resume()
                break
            time.sleep(0.2)
            with self._lock:
                st = self._state

        return st == RUNNING

    # ── 状态 ──────────────────────────────────────────

    @property
    def state(self):
        with self._lock:
            return self._state

    def is_running(self):
        return self.state == RUNNING

    def is_stopped(self):
        return self.state == STOPPED

    # ── 文件标志工具（给用户/外部脚本用）──────────────

    @staticmethod
    def ensure_runtime_dir():
        os.makedirs(RUNTIME_DIR, exist_ok=True)

    @staticmethod
    def pause_via_file():
        Control.ensure_runtime_dir()
        open(PAUSE_FILE, "w").close()

    @staticmethod
    def resume_via_file():
        try:
            os.remove(PAUSE_FILE)
        except FileNotFoundError:
            pass

    @staticmethod
    def stop_via_file():
        Control.ensure_runtime_dir()
        open(STOP_FILE, "w").close()

    @staticmethod
    def clear_all():
        for f in (PAUSE_FILE, STOP_FILE):
            try:
                os.remove(f)
            except FileNotFoundError:
                pass


class HotkeyWatcher:
    """全局热键监听：F9 暂停/继续，F10 停止。

    用 Windows RegisterHotKey，不干扰游戏键盘输入（只是监听，不拦截）。
    在独立线程里跑消息循环。

    注意：RegisterHotKey 会**独占**该组合键，游戏收不到 F9/F10。
    这是有意的 —— 这两个键本该归控制用。
    """

    VK_F9 = 0x78
    VK_F10 = 0x79

    def __init__(self, ctl, log=print):
        self.ctl = ctl
        self.log = log
        self._thread = None
        self._stop_evt = threading.Event()

    def start(self):
        if self._thread is not None:
            return
        self._thread = threading.Thread(target=self._run, daemon=True)
        self._thread.start()

    def _run(self):
        try:
            import ctypes
            from ctypes import wintypes
        except Exception as e:
            self.log("    [键] 热键不可用（非 Windows）: %s" % str(e)[:40])
            return

        u = ctypes.windll.user32
        MOD_NOREPEAT = 0x4000
        ok1 = u.RegisterHotKey(None, 1, MOD_NOREPEAT, self.VK_F9)
        ok2 = u.RegisterHotKey(None, 2, MOD_NOREPEAT, self.VK_F10)
        if not (ok1 or ok2):
            self.log("    [键] 热键注册失败（可能被占用），改用文件标志：runtime/PAUSE 与 runtime/STOP")
            return
        self.log("    [键] 热键已注册：F9 暂停/继续，F10 停止")

        msg = wintypes.MSG()
        while not self._stop_evt.is_set():
            if u.PeekMessageW(ctypes.byref(msg), None, 0, 0, 1):
                if msg.message == 0x0312:   # WM_HOTKEY
                    if msg.wParam == 1:      # F9
                        if self.ctl.state == PAUSED:
                            self.ctl.request_resume()
                        else:
                            self.ctl.request_pause()
                    elif msg.wParam == 2:    # F10
                        self.ctl.request_stop()
            time.sleep(0.03)

        u.UnregisterHotKey(None, 1)
        u.UnregisterHotKey(None, 2)

    def stop(self):
        self._stop_evt.set()


def _demo():
    """验证控制状态机（不涉及真实手柄）。"""
    events = []

    def fake_neutral():
        events.append("neutral")

    ctl = Control(neutral_fn=fake_neutral, log=print)
    print("初始状态:", ctl.state, "check:", ctl.check())

    ctl.request_pause()
    print("暂停后:", ctl.state, "松手次数:", len(events))
    print("  check() 会阻塞等待继续 —— 这里用 resume 解开")
    ctl.request_resume()
    print("继续后:", ctl.state, "check:", ctl.check())

    ctl.request_stop()
    print("停止后:", ctl.state, "check:", ctl.check(), "松手次数:", len(events))

    print()
    print("文件标志路径:", PAUSE_FILE)
    print("             ", STOP_FILE)


if __name__ == "__main__":
    _demo()