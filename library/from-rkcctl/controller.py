"""主控制器：把抓包、手柄、地图、拟人串起来。"""
import json
import os
import ssl
import time
import urllib.request

from . import client, geo, humanize, mover as mover_mod, state as state_mod

CTX = ssl.create_default_context()
CTX.check_hostname = False
CTX.verify_mode = ssl.CERT_NONE


class Controller:
    def __init__(self, rocom="https://192.168.5.222:4939", account="UID:3620757",
                 data_dir=None, style="normal", seed=None):
        self.rocom = rocom.rstrip("/")
        self.account = account
        self.pad = client
        self.human = humanize.Humanizer(seed=seed, style=style)

        data_dir = data_dir or os.path.join(os.path.dirname(os.path.dirname(__file__)), "data")
        self.maps = {}
        mp = os.path.join(data_dir, "maps.json")
        ap = os.path.join(data_dir, "areas.json")
        if os.path.exists(mp):
            self.maps = geo.load_maps(mp)
            if os.path.exists(ap):
                geo.load_areas(ap, self.maps)

        self.mover = mover_mod.Mover(
            pad=self.pad, get_pos=self.pos, get_map=self.map_of)

    # ---- 抓包侧 ----

    def _get(self, path, timeout=10):
        url = self.rocom + path
        sep = "&" if "?" in path else "?"
        if self.account and "account=" not in path:
            url += sep + "account=" + self.account
        with urllib.request.urlopen(url, context=CTX, timeout=timeout) as r:
            return json.loads(r.read())

    def pos(self):
        return self._get("/api/position")

    def char_state(self):
        return state_mod.from_position(self.pos())

    def battle(self):
        return self._get("/api/script/battle")

    def gathers(self, near=True, limit=10, kind="gather"):
        return self._get("/api/script/gathers?near=%d&limit=%d&kind=%s" %
                         (1 if near else 0, limit, kind))

    def in_battle(self):
        try:
            return bool(self.battle().get("inBattle"))
        except Exception:
            return False

    # ---- 地图 ----

    def map_of(self, res_id):
        if res_id is None:
            return None
        return self.maps.get(int(res_id))

    def current_map(self):
        p = self.pos()
        return self.map_of(p.get("sceneResId"))

    def walkable(self, x, y, res_id=None):
        gm = self.map_of(res_id) if res_id else self.current_map()
        if gm is None:
            return True
        return gm.in_bounds(x, y) and gm.walkable(x, y)

    # ---- 动作（拟人）----

    def press(self, key, ms=300):
        self.pad.press(key, self.human.ms(ms))
        self.human.delay()

    def stick_dir(self, heading, ms, mag=None):
        mag = mag or self.human.magnitude()
        return self.human.stick(self.pad, heading, ms, mag)

    def face(self, heading, ms=260):
        """原地转向（轻推摇杆很短时间）。"""
        self.stick_dir(heading, ms, mag=26000)

    # ---- 组合动作 ----

    def goto(self, target, tol=150, max_rounds=30, avoid=True):
        """走到目标点，带边界检查与绕障。"""
        p = self.pos()
        gm = self.map_of(p.get("sceneResId"))
        if gm is not None:
            if not gm.in_bounds(target[0], target[1]):
                target = gm.clamp(target[0], target[1])
            if avoid and not gm.walkable(target[0], target[1]):
                target = gm.nearest_walkable(target[0], target[1])

        ok, rounds, why = self.mover.move_to(target, tol=tol, max_rounds=max_rounds)
        if ok:
            return True, rounds, why

        # 绕障：卡住时侧移试探
        if why == "stuck" and avoid:
            for delta in (55, -55, 90, -90, 135, -135):
                cur = self.pos()
                want = (geo.bearing((cur["x"], cur["y"]), target) + delta) % 360
                self.stick_dir(want, 700)
                time.sleep(0.2)
                ok2, r2, w2 = self.mover.move_to(target, tol=tol, max_rounds=8)
                if ok2:
                    return True, rounds + r2, None
        return False, rounds, why


    # ---- 导航器所需接口 ----

    def stamina(self):
        """当前体力（飞行依赖，耗尽会摔死）。"""
        try:
            return self._get("/api/script/stamina")
        except Exception:
            return {"ok": False}

    def wilds(self):
        """附近野生宠物（避让用）。"""
        try:
            return self._get("/api/script/wildpets?limit=20")
        except Exception:
            return []

    def pad_stick(self, heading_deg, magnitude=32000, ms=500):
        """按世界方位角推摇杆。"""
        import math
        r = math.radians(heading_deg)
        self.pad.stick(int(magnitude * math.cos(r)), int(-magnitude * math.sin(r)), ms)

    def pad_press(self, key, ms=300):
        self.pad.press(key, ms)

    def make_navigator(self, terrain=None, opts=None):
        """构造状态机导航器。"""
        from . import navigator, terrain as terrain_mod
        if terrain is None:
            import os
            path = os.path.join(os.path.dirname(os.path.dirname(__file__)), "data", "terrain_mem.json")
            terrain = terrain_mod.TerrainMemory(path)
        return navigator.Navigator(self.mover, self, terrain, opts), terrain

    def wait_not_battle(self, timeout=60):
        t0 = time.time()
        while time.time() - t0 < timeout:
            if not self.in_battle():
                return True
            time.sleep(0.3)
        return False

    def escape_battle(self):
        """战斗中按 B 逃跑（WeGame 映射 B -> Escape -> IA_BattleRunAwayStart）。"""
        self.press("b", 300)
        time.sleep(1.2)
        if self.in_battle():
            self.press("b", 300)
            time.sleep(1.0)
        return not self.in_battle()
