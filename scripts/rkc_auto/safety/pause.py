"""暂停守卫 —— 用户随时可以叫停自动化。

设计原则:
  **唯一收口点**。所有游戏输入都走 common/pad.py, 所以暂停检查放在那里,
  一个地方拦住全部操作, 不需要每个功能模块各自实现。

机制:
  热键守护进程(独立窗口)按下 F12 -> 写 PAUSE 标志文件
  pad.press/stick/rstick/trigger 每次调用前调 check(),
  发现暂停 -> 先回中(避免摇杆卡住) -> 抛 Paused 异常 -> 调用方立即中止

为什么用文件而不是内存标志:
  脚本是独立进程、可能多个同时跑, 文件是天然的跨进程信号。
"""

import os
import time

FLAG_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "PAUSED.flag")
FLAG_PATH = os.path.abspath(FLAG_PATH)


class Paused(Exception):
    """用户按下暂停键。调用方应捕获并干净退出。"""


def is_paused():
    return os.path.exists(FLAG_PATH)


def pause(reason=""):
    try:
        with open(FLAG_PATH, "w", encoding="utf-8") as f:
            f.write("%s\n%s\n" % (time.strftime("%Y-%m-%d %H:%M:%S"), reason))
    except Exception:
        pass


def resume():
    try:
        os.remove(FLAG_PATH)
    except FileNotFoundError:
        pass
    except Exception:
        pass


def toggle():
    if is_paused():
        resume()
        return False
    pause("手动暂停")
    return True


def check():
    """暂停中就抛异常。所有游戏输入前都要调。"""
    if is_paused():
        raise Paused("用户已暂停（PAUSED.flag 存在）")