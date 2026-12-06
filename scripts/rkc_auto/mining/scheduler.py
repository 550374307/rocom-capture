"""采集调度 —— mining 模块内部。"""

import time

from . import COLLECT_SECONDS, BUSY_SECONDS


class Slot:
    """一个精灵的采集位。"""

    def __init__(self, idx, point):
        self.idx = idx
        self.point = point
        self.started_at = 0.0
        self.done = False

    def busy(self, now=None):
        """开始后 BUSY_SECONDS 内忙碌; 超过 COLLECT_SECONDS 算空闲。"""
        if self.done or not self.started_at:
            return False
        now = now if now is not None else time.time()
        elapsed = now - self.started_at
        if elapsed <= BUSY_SECONDS:
            return True
        return elapsed < COLLECT_SECONDS

    def expired(self, now=None):
        if self.done or not self.started_at:
            return False
        now = now if now is not None else time.time()
        return (now - self.started_at) >= COLLECT_SECONDS


class Scheduler:
    """管理 1-5 号精灵的采集状态。"""

    def __init__(self, team_size=5, collect_seconds=COLLECT_SECONDS):
        self.team_size = team_size
        self.collect_seconds = collect_seconds
        self.slots = {}

    def idle_members(self):
        """当前空闲的编队序号(1-based)。"""
        used = set()
        for s in self.slots.values():
            if s.busy():
                used.add(s.idx)
        return [i for i in range(1, self.team_size + 1) if i not in used]

    def assign(self, idx, point):
        s = Slot(idx, point)
        s.started_at = time.time()
        self.slots[idx] = s
        return s

    def release(self, idx):
        self.slots.pop(idx, None)

    def harvest(self):
        """收掉已超时的槽位, 返回可再次使用的序号。"""
        ready = []
        for idx, s in list(self.slots.items()):
            if s.expired():
                ready.append(idx)
                self.slots.pop(idx, None)
        return ready