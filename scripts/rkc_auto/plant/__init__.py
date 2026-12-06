"""plant —— 自动花种模块。

按指定操作队列进行操作, 实现自动花种调整。

本模块专属约束:
  STEP_INTERVAL   每个操作之间的间隔
  QUEUE_TIMEOUT  单步操作超时
"""

from ..common import position, get

# ── 本模块专属常量 ──────────────────────────────
STEP_INTERVAL = 0.8
QUEUE_TIMEOUT = 10.0