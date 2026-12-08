"""状态机导航：把「位置 + 风险」翻译成「下一步动作」。

设计：
  Navigator.step() 一次决策 = 读状态 → 评估风险 → 选动作 → 返回动作指令。
  真正的执行（推摇杆/按键）由调用方做，便于：
    - 单测（喂假状态看决策）
    - 换执行器（虚拟手柄 / 手动 / 回放）

状态转移（见 docs/NAV_SAFETY.md）：
  NAVIGATE  正常走
  AVOID     卡住，侧移试探
  BATTLE    战斗中，逃跑
  WATER     落水，召唤水系或上岸
  CLIFF     悬崖，召唤飞行
  LOWSTA    体力低，落地休息
  STUCK     全失败，放弃
"""

import math
import time

from . import geo, safety, probe as probe_mod

# 状态
NAVIGATE = "NAVIGATE"
AVOID = "AVOID"
BATTLE = "BATTLE"
WATER = "WATER"
CLIFF = "CLIFF"
LOWSTA = "LOWSTA"
STUCK = "STUCK"
ARRIVED = "ARRIVED"
IDLE = "IDLE"


class Action:
    """一个动作指令。"""
    __slots__ = ("kind", "params", "why")

    def __init__(self, kind, why="", **params):
        self.kind = kind        # 'stick' / 'press' / 'wait' / 'done' / 'abort'
        self.params = params
        self.why = why

    def __repr__(self):
        return "<%s %s %s>" % (self.kind, self.params, self.why)


class Navigator:
    def __init__(self, mover, ctl, terrain, opts=None):
        """
        mover    : rkcctl.mover.Mover（精确移动）
        ctl      : 提供 pos()/battle()/stamina()/wilds()/pad 的对象
        terrain  : rkcctl.terrain.TerrainMemory
        opts     : 阈值覆盖
        """
        self.mover = mover
        self.ctl = ctl
        self.terrain = terrain
        self.o = {
            "tol": 200,                 # 到达容差（厘米）
            "stuck_dist": 30,           # 卡住判定：单轮位移小于此
            "stuck_rounds": 3,          # 连续几轮算卡住
            "avoid_angles": (55, -55, 90, -90, 135, -135),
            "avoid_ms": 700,
            "battle_retry": 3,
            "stamina_resume": 0.80,     # 恢复到 80% 才继续
            "water_summon": True,       # 落水自动召唤
            "cliff_summon": True,       # 悬崖自动召唤飞行
        }
        if opts:
            self.o.update(opts)
        self.probe = probe_mod.PathProbe(ctl, terrain)
        self.state = IDLE
        self.target = None
        self._stuck = 0
        self._last = None
        self._battle_fail = 0
        self._water_tries = 0
        self.mount = None      # MountPicker，由外部注入
        self.teleport = None   # 传送器，由外部注入
        self.log = []

    # ---- 主入口 ----

    def step(self, target=None):
        """一次决策。返回 Action。"""
        if target is not None:
            self.target = target
        if self.target is None:
            self.state = IDLE
            return Action("wait", "无目标")

        pos = self.ctl.pos()
        if not pos:
            return Action("wait", "位置未知")

        # 记录足迹（累积地形）
        self.terrain.observe(pos.get("sceneResId"), pos.get("x", 0), pos.get("y", 0),
                             pos.get("z", 0), pos.get("moveMode", 0), pos.get("ts", 0))

        battle = self.ctl.battle()
        stamina = self.ctl.stamina()
        wilds = self.ctl.wilds()

        risks = safety.assess(pos, self._last, battle, stamina, wilds,
                             self.target, self.terrain)
        self._last = pos

        # ---- 按最高风险决定动作 ----
        top = safety.worst(risks)
        if top is not None and top.level >= safety.CRITICAL:
            return self._handle_critical(top, pos)

        if top is not None and top.level == safety.HIGH:
            a = self._handle_high(top, pos)
            if a:
                return a

        # ---- 正常导航 ----
        return self._navigate(pos)

    # ---- 危急处理 ----


    def _land_heading(self, pos, target=None):
        """落水后朝哪游：优先最近已知的干燥格，否则朝目标。"""
        scene = pos.get("sceneResId")
        x, y = pos.get("x", 0), pos.get("y", 0)
        if self.terrain is not None and scene:
            wl = self.terrain.scene_water_level(scene)
            if wl is not None:
                # 8 方向找最近的干燥格（不在水域且高度高于水位）
                best = None
                for ang in range(0, 360, 45):
                    import math
                    rad = math.radians(ang)
                    for dist in (300, 600, 1000, 1500):
                        px = int(x + dist * math.cos(rad))
                        py = int(y - dist * math.sin(rad))
                        if self.terrain.known(scene, px, py):
                            h = self.terrain.height_at(scene, px, py)
                            if h is not None and h > wl + 50:
                                if best is None or dist < best[0]:
                                    best = (dist, ang)
                                break
                if best:
                    return best[1]
        if target:
            return geo.bearing((x, y), target)
        return pos.get("heading") or 0

    def _handle_critical(self, risk, pos):
        k = risk.kind
        if k == "in_battle_no_flee":
            self.state = BATTLE
            return Action("wait", "不可逃战斗，等待结束", ms=2000)
        if k == "in_water":
            # 落水处理优先级（用户指正 2026-12-04）：
            #   1) 队伍里有会游泳的坐骑 -> 先骑上（游泳耗体力 17/s，手动游更慢更费）
            #   2) 骑不上 -> 打开地图传送到最近传送点（彻底脱离水域）
            #   3) 都不行 -> 朝最近陆地游（保底）
            self.state = WATER
            self._water_tries += 1

            # 1) 尝试骑游泳坐骑
            if self.mount is not None and self._water_tries <= 2:
                pet, rtype = self.mount.pick_for_env(in_water=True)
                if pet is not None:
                    return Action("mount", "落水：先骑游泳坐骑 %s" % pet.get("name", "?"),
                                  pet=pet, ride_type=rtype)

            # 2) 尝试传送（有传送点时）
            if self._water_tries >= 2 and getattr(self, "teleport", None) is not None:
                return Action("teleport", "落水：传送到最近传送点脱离水域")

            # 3) 保底：朝最近陆地游
            return Action("stick", "落水：朝最近陆地游（无可用坐骑/传送）",
                          heading=self._land_heading(pos, self.target),
                          ms=800, magnitude=32000)
        if k == "falling":
            # 空中**无法召唤**飞行精灵（多来源一致）。
            # 已经在下坠就只能减少水平漂移、等落地。
            self.state = CLIFF
            return Action("wait", "下坠中（空中无法召唤，只能等落地）", ms=200)
        if k == "stamina_critical":
            self.state = LOWSTA
            return Action("press", "体力危急：落地收坐骑", key="y", ms=400)
        return Action("wait", risk.msg, ms=300)

    def _handle_high(self, risk, pos):
        k = risk.kind
        if k == "in_battle":
            self.state = BATTLE
            self._battle_fail += 1
            if self._battle_fail > self.o["battle_retry"]:
                self._battle_fail = 0
                return Action("wait", "逃跑多次失败，等待", ms=2000)
            return Action("press", "战斗中：按 B 逃跑", key="b", ms=300)
        if k == "stamina_low":
            self.state = LOWSTA
            return Action("press", "体力低：降落休息", key="y", ms=400)
        if k == "cliff_ahead":
            # **预防式**：现在还在安全地面，必须在此刻完成骑乘+起飞。
            # 起飞 = 骑乘翼系精灵状态下原地连跳两下。
            self.state = CLIFF
            if not self.o["cliff_summon"]:
                return Action("abort", "前方悬崖且禁用召唤，停止")
            return Action("sequence", "前方悬崖：原地预骑+连跳起飞（空中无法召唤）",
                          steps=[("press", "space", 120), ("press", "space", 120)],
                          note="若未骑乘，需先呼出精灵面板选飞行精灵")
        if k == "water_ahead":
            # 同上：水域必须提前处理，落水后不会自动上岸。
            self.state = WATER
            if not self.o["water_summon"]:
                return Action("abort", "前方水域且禁用召唤，停止")
            return Action("sequence", "前方水域：原地预骑水系坐骑再下水",
                          steps=[("press", "space", 120), ("press", "space", 120)],
                          note="先换上会游泳的精灵")

        if k == "flight_budget":
            # 体力不够飞完这段：在地面先休息，不要起飞。
            self.state = LOWSTA
            return Action("wait", "体力预算不足，地面待机回复", ms=3000)
        return None

    # ---- 正常导航 ----

    def _navigate(self, pos):
        self.state = NAVIGATE
        cur = (pos.get("x", 0), pos.get("y", 0))
        d = geo.dist(cur, self.target)
        if d < self.o["tol"]:
            self.state = ARRIVED
            return Action("done", "到达目标", dist_m=d / 100.0)

        # 卡住检测
        if self._last and geo.dist((self._last.get("x", 0), self._last.get("y", 0)), cur) < self.o["stuck_dist"]:
            self._stuck += 1
        else:
            self._stuck = 0

        if self._stuck >= self.o["stuck_rounds"]:
            self._stuck = 0
            self.terrain.mark_blocked(pos.get("sceneResId"), cur[0], cur[1])
            self.state = AVOID
            ang = self.o["avoid_angles"]
            return Action("stick",
                          "卡住：侧移试探 %d°" % ang[0],
                          heading=(geo.bearing(cur, self.target) + ang[0]) % 360,
                          ms=self.o["avoid_ms"], magnitude=30000)

        # 正常朝目标走 —— 先做前瞻预判
        wilds = self.ctl.wilds() if hasattr(self.ctl, "wilds") else None
        dec = self.probe.best_direction(pos, self.target, wilds)

        if dec["angle"] is None:
            self.state = STUCK
            return Action("abort", dec["reason"])

        brg = dec["angle"]
        mag = 32000 if d > 800 else 18000
        v = self.mover._speed_for(mag) if hasattr(self.mover, "_speed_for") else 300.0
        ms = int(min(1500, max(250, d / v * 1000)))
        return Action("stick",
                      "走向目标 距 %.0fm（%s）" % (d / 100.0, dec["reason"]),
                      heading=brg, ms=ms, magnitude=mag)

    # ---- 便捷 ----

    def run_to(self, target, max_steps=200, on_action=None):
        """跑到目标（同步循环，供测试/直接调用）。返回 (ok, steps, state)。"""
        self.target = target
        for i in range(max_steps):
            a = self.step()
            if on_action:
                on_action(a)
            if a.kind == "done":
                return True, i, self.state
            if a.kind == "abort":
                return False, i, self.state
            if a.kind == "stick":
                self.ctl.pad_stick(a.params["heading"], a.params.get("magnitude", 32000),
                                   a.params.get("ms", 500))
                time.sleep(0.15)
            elif a.kind == "press":
                self.ctl.pad_press(a.params.get("key", "a"), a.params.get("ms", 300))
                time.sleep(1.2)
            elif a.kind == "sequence":
                for step_kind, step_key, step_ms in a.params.get("steps", []):
                    if step_kind == "press":
                        self.ctl.pad_press(step_key, step_ms)
                        time.sleep(0.25)
                time.sleep(0.8)
            else:
                time.sleep(a.params.get("ms", 300) / 1000.0)
        return False, max_steps, self.state
