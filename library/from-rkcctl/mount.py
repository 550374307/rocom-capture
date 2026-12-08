"""坐骑选择器：按当前环境自动选合适的出战精灵。

数据来源（全部解包，无需运行游戏）：
  ride_ability.json  来自 PETBASE_CONF.move_type + can_swim + ALL_RIDE_PET.not_use_for_ride
  /api/teams         出战队伍（18 个槽位的 gid 列表 + 头像）

类型映射（ProtoEnum.SceneRideAllType，反编译 Enum.luac 得到）：
  1 SRAT_GROUND   陆地跑  <- move_type 步行/地面
  4 SRAT_SWIM     游泳    <- can_swim = 1
  6 SRAT_FLY      飞行    <- move_type 浮游

关键约束：
  - 只有 move_type=浮游 才能飞（105 只），陆地系飞不起来
  - can_swim 与 move_type 独立，陆地精灵也可能会游泳（火花=地面+会游泳）
  - not_use_for_ride 的 43 只不能骑
"""

import json
import os

# 坐骑类型
GROUND = 1
SWIM = 4
FLY = 6

TYPE_CN = {GROUND: "陆地跑", SWIM: "游泳", FLY: "飞行"}


class MountPicker:
    def __init__(self, ability_path=None, team_gids=None):
        """
        ability_path : ride_ability.json 路径
        team_gids    : 出战队伍里的 petbase id 列表（从 /api/teams 取）
        """
        self.ability = {}
        if ability_path and os.path.exists(ability_path):
            with open(ability_path, encoding="utf-8") as f:
                self.ability = json.load(f)
        self.team = list(team_gids or [])


    def set_team_pets(self, pets):
        """用 /api/pets 的宠物列表设置队伍。

        注意：/api/teams 的 slots 是**宠物 gid**，而坐骑能力表的键是
        **petbase id（baseConfId）** —— 必须用 baseConfId 去查表。
        pets: [{"gid":1, "baseConfId":3007, "species":"魔力猫", ...}]
        """
        self.pets = []
        for pt in (pets or []):
            self.pets.append({
                "gid": pt.get("gid"),
                "base": str(pt.get("baseConfId") or ""),
                "species": pt.get("species") or pt.get("name") or "",
            })
        self.team = [str(pt["base"]) for pt in self.pets]

    def team_detail(self):
        """队伍明细：每只精灵 + 其坐骑能力（按 baseConfId 查表）。"""
        out = []
        for pt in getattr(self, "pets", []):
            a = self.ability.get(pt["base"])
            if not a:
                out.append({"gid": pt["gid"], "base": pt["base"],
                            "species": pt["species"], "known": False})
                continue
            out.append({
                "gid": pt["gid"], "base": pt["base"], "species": pt["species"] or a["n"],
                "known": True, "name": a["n"], "moveType": a["mt"],
                "swim": a["swim"], "ride": a["ride"], "noRide": a.get("noRide"),
                "types": [TYPE_CN.get(t, t) for t in a["ride"]] or ["不可骑"],
            })
        return out

    # ---- 队伍 ----

    def set_team(self, gids):
        """设置出战队伍（petbase id 列表）。"""
        self.team = [str(g) for g in (gids or [])]

    def team_info(self):
        """返回队伍里每只精灵的能力信息（用于调试/界面）。"""
        out = []
        for gid in self.team:
            a = self.ability.get(str(gid))
            if not a:
                out.append({"gid": gid, "known": False})
                continue
            out.append({
                "gid": gid, "known": True, "name": a["n"],
                "moveType": a["mt"], "swim": a["swim"],
                "ride": a["ride"],
                "types": [TYPE_CN.get(t, t) for t in a["ride"]],
            })
        return out

    # ---- 选坐骑 ----

    def candidates(self, ride_type):
        """队伍里能干某件事的精灵（按能力数量升序：专用型优先）。"""
        out = []
        for gid in self.team:
            a = self.ability.get(str(gid))
            if not a or a.get("noRide"):
                continue
            if ride_type in a.get("ride", []):
                # 能力越少越"专用"，优先用它（避免占掉多面手）
                out.append({"gid": gid, "name": a["n"], "n_types": len(a.get("ride", [])),
                            "moveType": a["mt"], "swim": a["swim"]})
        out.sort(key=lambda v: (v["n_types"], v["gid"]))
        return out

    def pick(self, ride_type):
        """挑一只最适合该场景的精灵。返回 dict 或 None。"""
        c = self.candidates(ride_type)
        return c[0] if c else None

    def pick_for_env(self, in_water=False, airborne=False, on_ground=True):
        """按当前环境选精灵。

        优先级：
          在水中   -> 游泳（4）
          在空中   -> 飞行（6）
          地面上   -> 陆地跑（1）；若前方要飞，仍选飞行
        """
        if in_water:
            p = self.pick(SWIM)
            if p:
                return p, SWIM
            # 没水性精灵：退回飞行（部分飞行精灵也能离水）
            p = self.pick(FLY)
            return (p, FLY) if p else (None, None)
        if airborne:
            p = self.pick(FLY)
            return (p, FLY) if p else (None, None)
        p = self.pick(GROUND)
        return (p, GROUND) if p else (None, None)

    def coverage(self):
        """队伍的能力覆盖情况（缺什么一目了然）。"""
        cov = {GROUND: 0, SWIM: 0, FLY: 0}
        for gid in self.team:
            a = self.ability.get(str(gid))
            if not a or a.get("noRide"):
                continue
            for t in a.get("ride", []):
                if t in cov:
                    cov[t] += 1
        return {
            "ground": cov[GROUND], "swim": cov[SWIM], "fly": cov[FLY],
            "can_fly": cov[FLY] > 0, "can_swim": cov[SWIM] > 0,
            "missing": [TYPE_CN[t] for t, n in cov.items() if n == 0],
        }

    def best_fly(self):
        """队伍里唯一/最好的飞行精灵。"""
        return self.pick(FLY)


def slot_of(gid, team_gids):
    """返回该精灵在队伍里的槽位（1-based），找不到返回 0。"""
    gs = [str(g) for g in (team_gids or [])]
    s = str(gid)
    for i, g in enumerate(gs):
        if g == s:
            return i + 1
    return 0
