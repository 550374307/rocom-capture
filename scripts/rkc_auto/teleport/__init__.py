"""teleport —— 自动传送模块。

本模块专属约束:
  MAP_OPEN_WAIT   打开地图后等待渲染的时长
  TELEPORT_NODES  可用传送点类型

短期目标(已实现): 打开地图, 利用魔力之源快速地图传送。
中期目标: 拓展传送点(炼金釜/守护地/花种挑战/首领挑战)。
长期目标: 不同地图间传送。
"""

import time

from ..common import position, get
from ..common import pad

# ── 本模块专属常量 ──────────────────────────────
MAP_OPEN_WAIT = 2.6
MAP_CLOSE_WAIT = 1.8
TELEPORT_NODES = ("magic_source",)
# ── 本模块专属常量 ──────────────────────────────
# cfg_id 分段: 8xxx = 魔力之源类, 9xxxx = 其他(炼金釜/守护地等)
NODE_TYPES = {"magic_source": (8000, 8999),
              "cauldron": (9000, 9499),
              "guardian": (9500, 9999)}
PICK_RADIUS = 800.0
MAP_OPEN_WAIT = 2.6
MAP_CLOSE_WAIT = 1.8