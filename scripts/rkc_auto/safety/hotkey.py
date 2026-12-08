"""全局热键守护 —— 按 F12 暂停/恢复自动化。

用法:
    python -m rkc_auto.safety.hotkey

热键:
    F12         暂停 / 恢复（切换）
    Ctrl+Alt+P  同上（备用）

行为:
    按 F12 -> 立即写 PAUSED.flag 并马上松掉虚拟手柄所有输入
    (即使脚本正在推杆, 角色也会立刻停下, 不会漂移)
    再按一次 -> 删掉标志, 脚本继续

平台依赖: Windows ctypes.windll —— Windows 本机运行; Linux 生产环境无此依赖。
"""

import ctypes
import ctypes.wintypes as wt
import sys
import time
import urllib.request
import json

from rkc_auto.safety import pause

PAD = "http://127.0.0.1:8765"
MOD_ALT = 0x0001
MOD_CONTROL = 0x0002
MOD_NOREPEAT = 0x4000
VK_F12 = 0x7B
VK_P = 0x50
HK_F12 = 1
HK_CTRLALT_P = 2
WM_HOTKEY = 0x0312

user32 = ctypes.windll.user32
kernel32 = ctypes.windll.kernel32


def pad_neutral():
    try:
        req = urllib.request.Request(
            PAD + "/pad/neutral",
            data=b"{}",
            headers={"Content-Type": "application/json"})
        urllib.request.urlopen(req, timeout=3).read()
    except Exception:
        pass


def main():
    kernel32.SetConsoleTitleW("rkc 暂停键守护 — F12 暂停/恢复")
    ok1 = user32.RegisterHotKey(None, HK_F12, MOD_NOREPEAT, VK_F12)
    ok2 = user32.RegisterHotKey(None, HK_CTRLALT_P,
                                MOD_CONTROL | MOD_ALT | MOD_NOREPEAT, VK_P)
    print("=" * 56)
    print("  rkc 暂停键守护")
    print("=" * 56)
    print("  F12          %s" % ("OK 已注册" if ok1 else "注册失败(被占用)"))
    print("  Ctrl+Alt+P   %s" % ("OK 已注册" if ok2 else "注册失败"))
    print()
    print("  按一次 = 暂停（立刻松手柄）")
    print("  再按一次 = 恢复")
    print("  关闭本窗口 = 守护退出（保持暂停）")
    print("=" * 56)
    if not ok1 and not ok2:
        print()
        print("两个热键都失败。可手动创建此文件来暂停:")
        print("   " + pause.FLAG_PATH)
        return 1
    print()
    print("当前: %s" % ("已暂停" if pause.is_paused() else "运行中"))
    print("等待热键...")
    sys.stdout.flush()

    msg = wt.MSG()
    # 用 GetMessage 阻塞等待; 返回 0 = WM_QUIT
    while user32.GetMessageW(ctypes.byref(msg), None, 0, 0) != 0:
        if msg.message == WM_HOTKEY:
            now_paused = pause.toggle()
            if now_paused:
                pad_neutral()
                print("[%s] **已暂停** — 手柄已松手" % time.strftime("%H:%M:%S"))
            else:
                print("[%s] 已恢复" % time.strftime("%H:%M:%S"))
            sys.stdout.flush()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())