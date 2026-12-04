"""常驻自动化进程：一次启动，长期运行，用户可随时接管。

## 为什么需要（用户 2026-12-04 的两点指正）

1. 「焦点问题，这个只有我们调试的时候存在，调试的时候使用常驻进程就不会一直切换焦点了；
   实际使用的时候，程序启动了，就会切换到游戏界面，然后不会再随意切换焦点了，
   会让电脑给程序操作。」

2. 「对于自动化操作，一定要留给用户暂停、停止的能力，
   否则用户有事情需要接管的时候还会被程序抢夺控制权」

## 架构

    启动 -> 激活游戏窗口（一次）-> 循环执行任务
                |
                +-- 每拍检查 Control（F9 暂停 / F10 停止 / 文件标志）
                |
                +-- 任务被暂停时：松手 + 阻塞等待，不抢焦点
                +-- 任务被停止时：松手 + 退出

**关键设计**：

- 焦点只在**启动时**抢一次。之后不再调用 force_focus，避免打断用户。
- 只有在「检测到位置/心跳长时间无更新」时才尝试重新激活（视为游戏被切走）。
- 用户的暂停/停止请求**立即**松开所有按键，不等当前动作做完。
- 支持三种停止途径：热键、文件标志、HTTP 接口。

## 运行方式

    python rkc_daemon.py                # 前台跑（调试用）
    pythonw rkc_daemon.py               # 后台跑（实际使用）

    控制：
      F9  暂停/继续
      F10 停止
      或创建 runtime/PAUSE / runtime/STOP 文件
      或 POST http://127.0.0.1:8766/control {"action":"pause"}
"""

import argparse
import json
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from rkcctl.control import Control, HotkeyWatcher, PAUSE_FILE, STOP_FILE
from rkcctl.state_nav import Snapshot, force_focus, stick, press

ACC_DEFAULT = "UID:436266821"


class Daemon:
    """常驻进程主体。"""

    def __init__(self, acc, log=print):
        self.acc = acc
        self.log = log
        self.ctl = Control(neutral_fn=self._neutral, log=log)
        self.hotkey = HotkeyWatcher(self.ctl, log=log)
        self._lost_focus = 0

    def _neutral(self):
        try:
            stick(0, 0, 50)
        except Exception:
            pass

    # ── 生命周期 ──────────────────────────────────────

    def start(self):
        self.ctl.clear_all()
        self.log("=== 常驻自动化启动 ===")
        self.log("  账号: " + self.acc)
        self.log("  控制: F9 暂停/继续，F10 停止")
        self.log("  文件: %s" % PAUSE_FILE)
        self.log("        %s" % STOP_FILE)

        self.log("[1] 激活游戏窗口（只做一次）")
        ok = force_focus()
        self.log("    焦点: %s" % ("OK" if ok else "失败"))
        if not ok:
            self.log("    [!] 无法激活游戏窗口，摇杆不会生效")

        self.hotkey.start()
        time.sleep(0.5)

        self.log("[2] 进入主循环")
        self.loop()

    def loop(self):
        """主循环：每拍读状态 -> 检查控制 -> 执行一小步。"""
        tick = 0
        while True:
            # ★ 每拍必查控制状态
            if not self.ctl.check():
                self.log("[停] 主循环退出")
                break

            tick += 1
            s = Snapshot(self.acc).read()

            level, why, act = s.assess()

            # 焦点丢失检测：连续多拍无数据才尝试重新激活（不主动抢）
            if not s.ok:
                self._lost_focus += 1
                if self._lost_focus == 30:
                    self.log("[焦] 连续 30 拍无数据，尝试重新激活窗口")
                    force_focus()
                    self._lost_focus = 0
                time.sleep(0.5)
                continue
            self._lost_focus = 0

            if tick % 20 == 1:
                self.log("  [%5d] %s | %s | 体力%.0f%%" % (
                    tick, s.mm_name(), why, s.stamina_ratio() * 100))

            # 这里接具体任务（跑图/采集/传送），当前只做状态监视
            time.sleep(0.3)

        self.shutdown()

    def shutdown(self):
        self.log("[收尾] 松开所有按键")
        self._neutral()
        self.hotkey.stop()
        self.log("=== 已退出 ===")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--account", default=ACC_DEFAULT)
    args = ap.parse_args()
    d = Daemon(args.account)
    try:
        d.start()
    except KeyboardInterrupt:
        print()
        print("[中断] 收到 Ctrl-C")
        d.ctl.request_stop()
        d.shutdown()
    return 0


if __name__ == "__main__":
    sys.exit(main())