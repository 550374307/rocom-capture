"""mining —— 自动采矿模块。

本模块专属约束(不外溢):
  COLLECT_SECONDS     每只精灵的采集耗时(全局可调)
  BUSY_SECONDS        开始采集后多少秒算忙碌
  MAX_PARALLEL        最大并行采集数(编队 1-5 号)
  PICK_RADIUS_M       采集点判定就位的半径(米)
  RESERVE_RADIUS_M    采集点之间的最小间隔(米, 避免两个精灵挤一起)
  SLOT_TIMEOUT        投掷后确认落位的超时(秒)
  THROW_HOLD_MS       长按RT进入瞄准的时长

短期目标: 在自动跑图基础上, 结合自动丢球逻辑, 自动定位路线上的采集点位,
          自动把编队内的精灵投掷到采矿点, 精灵会自动采集矿物。
中期目标: 并行采集 —— 同时定位附近不超过 5 个采集点, 依次把编队 1-5 号精灵
          投掷到对应点位; 每只按 COLLECT_SECONDS 计耗时, 开始后 BUSY_SECONDS
          内算忙碌, 超过采集耗时算空闲, 空闲精灵可参与采集。
长期目标: 自动匹配采集点可采集物品的类型; 追加采集果树、宝箱能力。
"""

# ── 本模块专属常量 ──────────────────────────────
COLLECT_SECONDS = 5.0
BUSY_SECONDS = 3.0
MAX_PARALLEL = 5
PICK_RADIUS_M = 800.0
RESERVE_RADIUS_M = 50.0
SLOT_TIMEOUT = 10.0
THROW_HOLD_MS = 3000