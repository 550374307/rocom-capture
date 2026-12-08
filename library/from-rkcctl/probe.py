"""前瞻探测：在真正走之前，先看清楚前方有什么。

两件事：
  1. probe_path()   沿计划路线扫描，返回沿途风险（提前预判）
  2. probe_sectors() 向四周多个方向短推，看哪个方向真能走（反应式避障）

全部用**米**做单位（内部协议是厘米，边界处换算）。

为什么需要 probe_sectors：
  静态地图（AREA_CONF）已证明不可靠（不是碰撞网格）。
  唯一可信的"能否通过"判据是**实际推一下看有没有位移**。
  代价是慢，但这是目前唯一能绕开未知障碍的办法。
"""

import math
import time

from . import geo
try:
    from .heightfield import HeightField
except Exception:
    HeightField = None

# 默认参数（米）
LOOKAHEAD_M = 15.0        # 路线预判距离
STEP_M = 3.0              # 预判采样间隔
SECTOR_ANGLES = (0, 25, -25, 50, -50, 75, -75, 90, -90, 135, -135, 180)
SECTOR_MS = 260           # 扇区探测每次推杆时长
MIN_MOVE_M = 0.6          # 位移小于此视为"走不动"


class PathProbe:
    def __init__(self, ctl, terrain, heightfield=None):
        self.ctl = ctl
        self.terrain = terrain
        self.hf = heightfield

    # ---- 静态预判（靠地形记忆） ----

    def probe_path(self, pos, target, lookahead_m=LOOKAHEAD_M, step_m=STEP_M):
        """沿 pos->target 方向预扫，返回沿途风险列表。

        只报告**已确认**的风险（地形记过、实体看到过），
        未知区域标记为 unknown 但不当作安全。
        """
        x, y = pos.get("x", 0), pos.get("y", 0)
        z = pos.get("z", 0)
        scene = pos.get("sceneResId")
        d_target = geo.dist((x, y), target)
        total = min(lookahead_m * 100, d_target)
        if total <= 0:
            return []

        brg = geo.bearing((x, y), target)
        rad = math.radians(brg)
        water_level = self.terrain.scene_water_level(scene) if scene else None
        step = int(step_m * 100)

        # 有真实高度图时，用它做权威预判（覆盖范围有限，超出则回退地形记忆）
        if self.hf is not None and self.hf.ok and self.hf.in_bounds(x, y):
            return self._probe_path_hf(pos, target, brg, total, step)

        out = []
        dist = step
        base_h = self.terrain.height_at(scene, x, y) if scene else None
        if base_h is None:
            base_h = z

        while dist <= total:
            px = int(x + dist * math.cos(rad))
            py = int(y - dist * math.sin(rad))
            m = dist / 100.0

            if scene and not self.terrain.known(scene, px, py):
                out.append({"kind": "unknown", "dist_m": m,
                            "msg": "前方 %.0fm 未探测过" % m, "level": 1})
                dist += step
                continue

            h = self.terrain.height_at(scene, px, py) if scene else None
            if h is not None:
                drop = (base_h - h) / 100.0
                if drop > 5.0:
                    out.append({"kind": "cliff", "dist_m": m, "drop_m": drop,
                                "msg": "前方 %.0fm 落差 %.1fm" % (m, drop), "level": 2})
                    break
                rise = (h - base_h) / 100.0
                if rise > 8.0:
                    out.append({"kind": "steep_up", "dist_m": m, "rise_m": rise,
                                "msg": "前方 %.0fm 陡升 %.1fm" % (m, rise), "level": 1})
            if scene and water_level is not None and h is not None:
                if h <= water_level + 30:
                    out.append({"kind": "water", "dist_m": m,
                                "msg": "前方 %.0fm 疑似水域" % m, "level": 2})
                    break

            # 卡死格
            if scene and self.terrain.is_blocked(scene, px, py):
                out.append({"kind": "blocked", "dist_m": m,
                            "msg": "前方 %.0fm 曾卡死" % m, "level": 2})
            dist += step
        return out


    def _probe_path_hf(self, pos, target, brg, total, step):
        """用真实高度图沿路线预判。这是权威判据。"""
        x, y = pos.get("x", 0), pos.get("y", 0)
        rad = math.radians(brg)
        base = self.hf.height_at(x, y)
        if base is None:
            base = pos.get("z", 0)
        out = []
        dist = step
        WATER_CM = 0          # 世界 z=0 附近视为水面基准（海平面）
        while dist <= total:
            px = int(x + dist * math.cos(rad))
            py = int(y - dist * math.sin(rad))
            m = dist / 100.0
            z = self.hf.height_at(px, py)
            if z is None:
                out.append({"kind": "out_of_map", "dist_m": m,
                            "msg": "前方 %.0fm 超出高度图范围" % m, "level": 1})
                dist += step
                continue
            drop = (base - z) / 100.0
            rise = (z - base) / 100.0
            if drop > 5.0:
                out.append({"kind": "cliff", "dist_m": m, "drop_m": drop,
                            "msg": "前方 %.0fm 落差 %.1fm（实测）" % (m, drop), "level": 2})
                break
            if rise > 12.0:
                out.append({"kind": "steep_up", "dist_m": m, "rise_m": rise,
                            "msg": "前方 %.0fm 陡升 %.1fm" % (m, rise), "level": 1})
            if z <= WATER_CM:
                out.append({"kind": "water", "dist_m": m, "z_m": z / 100.0,
                            "msg": "前方 %.0fm 低于水面（%.1fm）" % (m, z / 100.0), "level": 2})
                break
            # 陡坡
            sl = self.hf.slope(px, py)
            if sl is not None and sl > 0.8:
                out.append({"kind": "steep", "dist_m": m, "slope": sl,
                            "msg": "前方 %.0fm 陡坡 %.2f" % (m, sl), "level": 1})
            dist += step
        return out

    def probe_entities(self, pos, wilds, radius_m=8.0, target=None, cone_deg=40.0):
        """预判实体威胁。

        有 target 时用**锥形**：只算前进方向 +/- cone_deg 扇形内的实体。
        无 target 时退化为半径判断（保守）。

        为什么用锥形：走近野怪会**被动进战斗**（官方原文「控制角色接近野外的
        精灵，便可进入与它们的战斗」），必须主动绕开；但半径判断会把路边
        不相干的野怪也算进来，导致频繁改向。
        """
        x, y = pos.get("x", 0), pos.get("y", 0)
        r = radius_m * 100
        brg = geo.bearing((x, y), target) if target else None
        out = []
        for w in (wilds or []):
            wx, wy = w.get("x", 0), w.get("y", 0)
            d = math.hypot(wx - x, wy - y)
            if d > r:
                continue
            if brg is not None:
                eb = geo.bearing((x, y), (wx, wy))
                diff = abs((eb - brg + 180) % 360 - 180)
                if diff > cone_deg:
                    continue
            if True:
                out.append({"kind": "wild_pet", "dist_m": d / 100.0,
                            "name": w.get("name"), "x": w.get("x"), "y": w.get("y"),
                            "msg": "野怪 %s 距 %.1fm" % (w.get("name") or "?", d / 100.0),
                            "level": 2})
        out.sort(key=lambda v: v["dist_m"])
        return out

    # ---- 动态探测（真推一下看能不能走） ----

    def probe_sectors(self, pos, prefer_brg=None, angles=SECTOR_ANGLES, ms=SECTOR_MS):
        """向各方向短推，测量实际位移，返回按"能走程度"排序的方向。

        这是绕开**未知障碍**的唯一可靠办法：静态数据不可信，
        只能真的推一下看动没动。

        返回 [{"angle": 绝对方位角, "moved_m": 位移米, "ok": 是否走得动}]
        """
        scene = pos.get("sceneResId")
        x0, y0 = pos.get("x", 0), pos.get("y", 0)
        results = []
        for rel in angles:
            base = prefer_brg if prefer_brg is not None else (pos.get("heading") or 0)
            ang = (base + rel) % 360
            self.ctl.pad_stick(ang, 30000, ms)
            time.sleep(0.12)
            p = self.ctl.pos()
            if not p:
                results.append({"angle": ang, "moved_m": 0.0, "ok": False})
                continue
            moved = math.hypot(p.get("x", 0) - x0, p.get("y", 0) - y0) / 100.0
            ok = moved >= MIN_MOVE_M
            results.append({"angle": ang, "moved_m": moved, "ok": ok, "rel": rel})
            if ok:
                # 记录足迹（能走 = 地形有效）
                self.terrain.observe(scene, p.get("x", 0), p.get("y", 0), p.get("z", 0),
                                     p.get("moveMode", 0), p.get("ts", 0))
            else:
                # 走不动 = 障碍
                self.terrain.mark_blocked(scene, int(x0 + 50 * math.cos(math.radians(ang))),
                                          int(y0 - 50 * math.sin(math.radians(ang))))
            # 回原位
            back = (ang + 180) % 360
            self.ctl.pad_stick(back, 30000, ms)
            time.sleep(0.1)
            p2 = self.ctl.pos()
            if p2:
                x0, y0 = p2.get("x", 0), p2.get("y", 0)
        results.sort(key=lambda v: -v["moved_m"])
        return results

    def best_direction(self, pos, target, wilds=None):
        """综合预判 + 扇区探测，给出当前最该走的方向。

        1. 先静态预判：路线有风险就用扇区探测找替代方向
        2. 路线干净就直走
        """
        x, y = pos.get("x", 0), pos.get("y", 0)
        brg = geo.bearing((x, y), target)

        risks = self.probe_path(pos, target)
        ents = self.probe_entities(pos, wilds)
        hard = [r for r in risks if r["level"] >= 2] + [e for e in ents]

        if not hard:
            return {"angle": brg, "reason": "路线干净", "probed": False}

        # 有风险：扇区探测找可行方向
        secs = self.probe_sectors(pos, prefer_brg=brg)
        for s in secs:
            if s["ok"]:
                return {"angle": s["angle"], "reason": "预判有风险(%s)，改走 %.0f°"
                        % (hard[0]["msg"], s["angle"]), "probed": True, "sectors": secs}
        return {"angle": None, "reason": "四向皆不可走，需绕行或等待",
                "probed": True, "sectors": secs, "risks": risks, "entities": ents}
