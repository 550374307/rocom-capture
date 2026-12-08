"""角色状态识别：从抓包字段判断静止/行走/奔跑/飞行/游泳。

依据 MoveReq：
  MoveMode  SceneMoveType 枚举 —— 最可靠的判据
  Speed     速度向量(单位/秒) —— 用模长算实际速度
  StopMove  静止标记

SceneMoveType（反编译 Enum.luac 得到）:
  0  NONE            未知
  1  GROUND_STATIC   地面静止
  2  GROUND_MOVE     地面行走
  3  GROUND_SPURT    地面冲刺/奔跑
  6  FLY_UP          起飞上升
  7  FLY_DOWN        下降
  8  FLY_GLIDING     滑翔/飞行
  9  FLY_STATIC      悬停
  11 SWIM_MOVE       游泳
  12 SWIM_SPURT      游泳冲刺
  13 SWIM_STATIC     水中静止
  16 CLIMB_STATIC    攀爬静止
"""
import math

MOVE_MODE = {
    0:  ("none",        "未知"),
    1:  ("ground_idle", "地面静止"),
    2:  ("walk",        "行走"),
    3:  ("run",         "奔跑"),
    6:  ("fly_up",      "起飞"),
    7:  ("fly_down",    "下降"),
    8:  ("fly",         "飞行"),
    9:  ("fly_idle",    "悬停"),
    11: ("swim",        "游泳"),
    12: ("swim_sprint", "游泳冲刺"),
    13: ("swim_idle",   "水中静止"),
    16: ("climb",       "攀爬"),
}

class CharState:
    __slots__ = ("mode", "mode_cn", "speed", "stop", "heading", "x", "y", "z", "scene")

    def __init__(self, **kw):
        for k in self.__slots__:
            setattr(self, k, kw.get(k))

    @property
    def moving(self):
        return (not self.stop) and (self.speed or 0) > 10 and self.mode not in ("ground_idle", "none")

    @property
    def is_flying(self):
        return self.mode in ("fly", "fly_up", "fly_down", "fly_idle")

    @property
    def is_swimming(self):
        return self.mode in ("swim", "swim_sprint", "swim_idle")

    @property
    def is_running(self):
        return self.mode == "run"

    def __repr__(self):
        return "<%s %s speed=%.0f stop=%s>" % (self.mode, self.mode_cn, self.speed or 0, self.stop)


def from_position(pos):
    """从 /api/position 的返回构造 CharState。

    注意：position 接口目前不直接给 move_mode 与 speed 模长，
    这里用 speed 字段（若后端提供）或 stop 推导；mode 由后端提供时优先用它。
    """
    if not pos:
        return None
    mode_id = pos.get("moveMode")
    if mode_id is None:
        # 后端没给 move_mode 时的降级判断
        if pos.get("stop"):
            mode_id = 1
        else:
            mode_id = 2
    mode, cn = MOVE_MODE.get(int(mode_id), ("none", "未知"))

    sp = pos.get("speed")
    if isinstance(sp, dict):
        sp = math.hypot(sp.get("x", 0), sp.get("y", 0))
    elif sp is None:
        sp = 0.0

    return CharState(
        mode=mode, mode_cn=cn, speed=float(sp or 0),
        stop=bool(pos.get("stop")), heading=pos.get("heading"),
        x=pos.get("x"), y=pos.get("y"), z=pos.get("z"),
        scene=pos.get("sceneResId"),
    )
