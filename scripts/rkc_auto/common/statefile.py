"""跨进程状态文件 —— 本项目所有独立进程的统一通信范式。

## 为什么需要（2026-12-08 代码审核结论）

项目里已经有 5 处独立进程，每处都自己实现了一遍「原子写 JSON + ts 判过期」：

    danger_monitor  -> DANGER.json
    safety.daemon   -> HEARTBEAT.json
    safety.hotkey   -> PAUSED.flag
    shots           -> RUNS.json
    common.account  -> ACCOUNT.json

重复实现导致的问题（已实测踩到）：

  1. tmp 文件名固定用 ".tmp" —— 两个进程同时写会互相覆盖。
     实测环境只有一个写者所以没暴露，一旦拆多进程立刻出问题。

  2. 过期判定的阈值各写各的，且**有的地方定义了却没用**。
     例如 battle.STALE_BATTLE_SEC 定义了 180 秒但代码里从未引用，
     导致抓包状态卡 True 就永久 True（已修，降到 30s 并真正生效）。

  3. 读取端有的判 stale、有的不判。

## 本模块的统一约定

  写入：原子替换（写唯一 tmp -> os.replace），tmp 名带 pid + 线程 id
  读取：永远返回 (data, ageSec, stale)，调用方必须处理 stale
  过期：每个状态自己声明 ttl，不同频率的状态用不同阈值
"""

import json
import os
import threading
import time


def write(path, data):
    """原子写入状态文件。返回是否成功。自动补 ts 字段。"""
    if not isinstance(data, dict):
        return False
    d = dict(data)
    d.setdefault("ts", time.time())
    tmp = "%s.%d.%d.tmp" % (path, os.getpid(), threading.get_ident())
    try:
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(d, f, ensure_ascii=False)
        os.replace(tmp, path)
        return True
    except Exception:
        try:
            os.remove(tmp)
        except Exception:
            pass
        return False


def read(path, ttl=None):
    """读状态文件。永远返回 dict，不会抛异常。

    返回的 dict 一定含三个键：
        ts     写入时间（文件没写就用 0）
        ageSec 距现在多少秒
        stale  是否过期（文件不存在 / 超过 ttl / 解析失败 都为 True）

    ttl=None 表示不判过期（仍会算 ageSec）。
    """
    try:
        with open(path, encoding="utf-8") as f:
            d = json.load(f)
        if not isinstance(d, dict):
            raise ValueError("not a dict")
    except FileNotFoundError:
        return {"ts": 0, "ageSec": None, "stale": True, "reason": "文件不存在"}
    except Exception as e:
        return {"ts": 0, "ageSec": None, "stale": True,
                "reason": "读取失败: %s" % str(e)[:40]}

    ts = d.get("ts") or 0
    age = (time.time() - ts) if ts else None
    d["ageSec"] = round(age, 2) if age is not None else None
    d["stale"] = (age is None) or (ttl is not None and age > ttl)
    if d["stale"] and "reason" not in d:
        d["reason"] = ("无时间戳" if age is None
                       else "已过期 %.1fs > %.1fs" % (age, ttl))
    return d


def remove(path):
    """删除状态文件（恢复暂停、清除账号钉住等）。"""
    try:
        os.remove(path)
        return True
    except Exception:
        return False


# 各状态默认 TTL（秒）—— 按刷新频率定，2~5 倍于刷新间隔
TTL_DANGER = 2.0     # danger_monitor 每 200ms 刷新
TTL_BATTLE = 3.0     # battle_watcher 每 500ms 刷新
TTL_WILDS = 2.0      # aoi_watcher 每 500ms 刷新
TTL_FOCUS = 5.0      # focus_keeper 每 1.5s 兜底
TTL_STAMINA = 5.0    # 体力约 1s 采样
TTL_ACCOUNT = 600.0  # 账号切换不频繁


def root():
    """项目根目录（rkc_ctl/）。"""
    return os.path.abspath(os.path.join(
        os.path.dirname(os.path.abspath(__file__)), "..", ".."))


def path_of(name):
    """按名字取状态文件路径：path_of("DANGER") -> <root>/DANGER.json。"""
    return os.path.join(root(), "%s.json" % name)