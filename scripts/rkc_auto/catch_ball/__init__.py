"""catch_ball —— 丢球捕捉模块。

本模块专属约束(不外溢):
  AIM_HOLD_MS      长按RT进入瞄准的时长
  CATCH_MAX_DIST   超出该距离不丢(超过就靠近)
  TARGET_FRESH_MS  野怪位置数据的最大有效期(超了位置可能已变)
  YAW_TOL_DEG      允许的瞄准偏差(超了就先转视角)

机制(全部实测/源码逆向):
  1. 瞄准模式下(WPST_AIMTHROWING)客户端自己解算 pitch, 只管 yaw。
  2. 丢球方向 = 相机朝向(camYaw读数 + CAM_YAW_OFFSET = 真实朝向)。
  3. 瞄准时 pitch 被游戏接管并自动回弹到弹道姿态, 玩家改不动 —— 不需要控制 pitch。
  4. 投掷槽必须选球: item_conf_id=0 表示当前是精灵, 丢出去会直接进战斗。
  5. 普通咕噜球(100002)无 bigworld_catch, 野外捕捉面板选不到;
     野外可用: 100003 高级咕噜球 / 100254 / 100274 调温球 等。
"""

import math, time, threading

from ..common import (position, player_state, wilds, get, to180, real_heading,
                     cam_for_direction, TURN_RATE)
from ..common import pad, view

# ── 本模块专属常量 ──────────────────────────────
AIM_HOLD_MS = 3200        # 长按RT进入瞄准
CATCH_MAX_DIST = 2000.0   # 超过这个距离先靠近再丢(cm)
TARGET_FRESH_MS = 8000    # 野怪位置有效期
YAW_TOL_DEG = 8.0         # 瞄准偏差容差
BALL_GUARD = (100003, 100254, 100274, 100255, 100262, 100263, 100271,
              100272, 100273, 100275, 100281, 100282, 100283, 100284,
              100285, 100286, 100287, 100982, 100983, 100984)  # 支持野外捕捉的球种