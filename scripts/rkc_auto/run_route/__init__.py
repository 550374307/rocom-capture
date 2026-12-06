"""run_route —— 自动跑图模块。

本模块专属约束(不外溢):
  THREAT_RADIUS       威胁感知半径(此半径内的野怪视为威胁, cm)
  THREAT_CLEAR_RADIUS  绕行后要求的清空半径(cm)
  EVADE_MAX_STEPS     单次绕行最多尝试次数
  ROUTE_NODE_TOL      路线节点到达容差(cm)
  ROUTE_MAX_STEPS     单条路线最多节点数

短期目标: 按固定路线跑图, 途中开启威胁感知自动躲避野生精灵,
          与野生精灵保持距离避免进战斗; 进战斗则快速退出并远离。
"""

import math

from ..common import position, wilds, player_state

# ── 本模块专属常量 ──────────────────────────────
THREAT_RADIUS = 1500.0        # 威胁感知半径(cm)
THREAT_CLEAR_RADIUS = 1800.0  # 绕行后要求清空到该半径
EVADE_MAX_STEPS = 4
ROUTE_NODE_TOL = 1500.0
ROUTE_MAX_STEPS = 200
THREAT_FRESH_MS = 8000