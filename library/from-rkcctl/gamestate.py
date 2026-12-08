"""抓包状态查询：一次调用拿到人物/场景/战斗/体力状态。

用户要求（2026-12-05）：
  把解析出来的数据写成对应的方法，调用接口就能获得状态，
  快速判断人物状态、所处场景。

在线判据（用户早先明确指正过）：
  不能只发位置包就判断在线 —— 客户端能判定在线必有心跳包。
  所以 Online = 位置新鲜 OR 心跳新鲜。
"""
import json
import ssl
import urllib.request

CTX = ssl._create_unverified_context()
BASE = "https://192.168.5.222:4939"

# 场景资源 id -> 名称（大地图底图只有这 5 个）
MAP_RES = {10003: "卡洛西亚大陆", 10018: "魔法学院",
           30001: "家园室内", 30002: "家园种植园", 50005: "圣龙乐园"}

# moveMode 枚举（协议 SceneMoveType）
MOVE_MODE = {1: "STATIC", 2: "MOVE", 3: "SPURT", 6: "FLY_UP", 7: "FLY_DOWN",
             8: "FLY_GLIDING", 9: "FLY_STATIC", 11: "SWIM", 12: "SWIM",
             13: "SWIM", 16: "CLIMB", 17: "CLIMB", 18: "CLIMB", 19: "CLIMB"}

POS_FRESH_MS = 15000      # 位置包新鲜阈值
HB_FRESH_MS = 30000       # 心跳新鲜阈值


class GameState:
    """游戏状态查询。所有方法走抓包 API，不用 UI 识别。"""

    def __init__(self, account, timeout=12):
        self.acc = account
        self.timeout = timeout
        self._last = None

    def _get(self, path):
        try:
            return json.loads(urllib.request.urlopen(
                BASE + path, context=CTX, timeout=self.timeout).read())
        except Exception as e:
            return {"_error": str(e)[:80]}

    # ── 原始 ───────────────────────────────
    def position(self):
        return self._get("/api/script/position?account=" + self.acc)

    def battle(self):
        return self._get("/api/script/battle?account=" + self.acc)

    def stamina(self):
        return self._get("/api/script/stamina?account=" + self.acc)

    def snapshot(self):
        return self._get("/api/script/snapshot?account=" + self.acc)

    def pois(self, res=10003):
        return self._get("/api/pois?res=%d&account=%s" % (res, self.acc))

    # ── 派生状态（一次拿全，后续属性零请求）──
    def refresh(self):
        p = self.position()
        b = self.battle()
        s = self.stamina()
        self._last = {"pos": p, "battle": b, "stamina": s}
        return self._last

    @property
    def _p(self):
        if self._last is None:
            self.refresh()
        return self._last["pos"]

    @property
    def _b(self):
        if self._last is None:
            self.refresh()
        return self._last["battle"]

    @property
    def _s(self):
        if self._last is None:
            self.refresh()
        return self._last["stamina"]

    # ── 人物状态 ───────────────────────────
    @property
    def scene_name(self):
        return self._p.get("sceneName")

    @property
    def scene_res(self):
        return self._p.get("sceneResId")

    @property
    def layer(self):
        return self._p.get("layerId", 0)

    @property
    def xyz(self):
        p = self._p
        return (p.get("x"), p.get("y"), p.get("z"))

    @property
    def uv(self):
        p = self._p
        return (p.get("u"), p.get("v"))

    @property
    def heading(self):
        return self._p.get("heading")

    @property
    def move_mode(self):
        return MOVE_MODE.get(self._p.get("moveMode"), "UNKNOWN")

    @property
    def is_moving(self):
        return not self._p.get("stop", True)

    @property
    def is_riding(self):
        return bool(self._p.get("riding"))

    @property
    def speed(self):
        return self._p.get("speed", 0)

    @property
    def stamina_now(self):
        s = self._s
        return (s.get("cur"), s.get("max"), s.get("ratio"))

    @property
    def stamina_low(self):
        return bool(self._s.get("low"))

    # ── 在线判据（位置 OR 心跳）────────────
    @property
    def pos_age_ms(self):
        return self._p.get("ageMs", 1 << 30)

    @property
    def heartbeat_ms(self):
        return self._p.get("heartbeatMs", 1 << 30)

    @property
    def online(self):
        """位置新鲜 或 心跳新鲜 -> 在线。

        单纯看位置包会把站桩的人误判成离线（用户明确指正过）。
        """
        return self.pos_age_ms < POS_FRESH_MS or self.heartbeat_ms < HB_FRESH_MS

    # ── 战斗 ───────────────────────────────
    @property
    def in_battle(self):
        return bool(self._b.get("inBattle"))

    @property
    def can_flee(self):
        return bool(self._b.get("canFlee"))

    # ── 场景类别 ───────────────────────────
    @property
    def has_bigmap(self):
        return self.scene_res in MAP_RES

    @property
    def map_name(self):
        return MAP_RES.get(self.scene_res, self.scene_name)

    def summary(self):
        """一行摘要，便于日志。"""
        return ("%s(%s) L%d (%d,%d) uv(%.4f,%.4f) %s %s 体力%d/%d %s"
                % (self.scene_name, self.scene_res, self.layer,
                   self._p.get("x", 0), self._p.get("y", 0),
                   self._p.get("u", 0), self._p.get("v", 0),
                   self.move_mode, "骑" if self.is_riding else "步",
                   self.stamina_now[0] or 0, self.stamina_now[1] or 0,
                   "战斗" if self.in_battle else "非战斗"))


if __name__ == "__main__":
    gs = GameState("UID:436266821")
    gs.refresh()
    print("summary:", gs.summary())
    print()
    print("online        =", gs.online, " (pos %dms / hb %dms)" % (
        gs.pos_age_ms, gs.heartbeat_ms))
    print("scene         =", gs.scene_name, gs.scene_res, "bigmap=", gs.has_bigmap)
    print("uv            = %.5f, %.5f" % gs.uv)
    print("move_mode     =", gs.move_mode, "moving=", gs.is_moving)
    print("riding        =", gs.is_riding)
    print("in_battle     =", gs.in_battle)
    print("stamina       =", gs.stamina_now, "low=", gs.stamina_low)
