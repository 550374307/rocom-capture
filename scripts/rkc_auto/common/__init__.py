"""common —— 公共基础设施层。

本层只放「设备与协议」级别的事实, 不含任何功能约束:
  RO / PAD        服务端与虚拟手柄地址(环境事实)
  账号检测        玩家可能切号, 运行时动态取
  视角偏移        camYaw读数 与 真实朝向 的固定偏差(设备事实)
  摇杆档位        死区/走档/跑档 的实测推杆值(设备事实)

功能约束(如「捕捉只在 X 米内」「跑图要避开野怪」)一律放各功能模块内,
不得放到本层, 也不得跨模块复用。
"""

import json, ssl, urllib.request, time

# ── 环境事实 ──────────────────────────────────
RO = "https://192.168.5.222:4939"
PAD = "http://127.0.0.1:8765"
CTX = ssl._create_unverified_context()

# ── 设备事实(实测标定) ─────────────────────────
# camYaw 读数 = ctrl_rot.yaw/10。实测(2026-12-06): 位移方向与 camYaw 读数**完全一致**(差0.1度),
# 所以不存在 180 度偏差 —— 之前的偏差是「转向后再测位移」造成的测量误差。
# 真实朝向 = camYaw + CAM_YAW_OFFSET = camYaw
CAM_YAW_OFFSET = 0.0

# 摇杆档位(实测 1.5s 持续推杆)
STICK_DEADZONE = 18000   # 10000/18000 完全不动
STICK_WALK = 24000       # 走路档 ~166 cm/s
STICK_RUN = 32767        # 跑步档 ~377 cm/s

# 视角转速(实测 103 度/秒, 用方向键转时也是这个量级)
TURN_RATE = 103.1

# 投掷槽类型码 —— 权威来自源码枚举 MainUIModuleEnum.MainUIChooseType:
#   ITEM=0 球(投掷物) / PET=1 精灵 / MAGIC=2 魔法
# 0x0204 切包 field1.field1 就是这个值。
THROW_SLOT_KIND = {0: "ball", 1: "pet", 2: "magic"}

# 转向用**方向键**(大世界 WeGame 映射: left/right = A/D = 转向),
# 不是右摇杆 —— 右摇杆在大世界映射为 Mouse(移光标)。
# 实测: 走动中按 left 800ms -> camYaw +73 度, 同步改变位移方向。
TURN_KEY_LEFT = "left"
TURN_KEY_RIGHT = "right"

_account_cache = [None]


def get(path, timeout=8):
    try:
        return json.loads(urllib.request.urlopen(RO + path, context=CTX, timeout=timeout).read().decode())
    except Exception as e:
        return {"err": str(e)[:60]}


def post(path, payload=None, timeout=25):
    try:
        req = urllib.request.Request(
            PAD + path,
            data=json.dumps(payload).encode() if payload else None,
            headers={"Content-Type": "application/json"})
        return json.loads(urllib.request.urlopen(req, timeout=timeout).read().decode())
    except Exception as e:
        return {"err": str(e)[:60]}


def accounts():
    d = get("/api/accounts")
    return d if isinstance(d, list) else []


def account():
    """当前活跃账号(优先战斗中 > 世界场景 > 位置包最新)。"""
    if _account_cache[0]:
        return _account_cache[0]
    best, ba = None, 10 ** 9
    for a in accounts():
        acc = a.get("account")
        if not acc:
            continue
        st = get("/api/script/player_state?account=" + acc)
        p = get("/api/script/position?account=" + acc)
        if st.get("inBattle"):
            return acc
        if st.get("uiState") == "world" and p.get("x"):
            age = p.get("ageMs") or 10 ** 9
            if age < ba:
                ba, best = age, acc
    if best is None:
        for a in accounts():
            acc = a.get("account")
            if not acc:
                continue
            p = get("/api/script/position?account=" + acc)
            if p.get("x"):
                age = p.get("ageMs") or 10 ** 9
                if age < ba:
                    ba, best = age, acc
    if best:
        _account_cache[0] = best
    return best


def reset_account_cache():
    _account_cache[0] = None


def position(acc=None):
    a = acc or account()
    if not a:
        return {"err": "无活跃账号"}
    return get("/api/script/position?account=" + a)


def player_state(acc=None):
    a = acc or account()
    if not a:
        return {"err": "无活跃账号"}
    return get("/api/script/player_state?account=" + a)


def wilds(acc=None):
    a = acc or account()
    if not a:
        return []
    d = get("/api/script/wilds?account=" + a)
    return (d.get("pets") if isinstance(d, dict) else []) or []


def to180(v):
    return ((v + 180) % 360) - 180


def real_heading(cam_yaw):
    """真实朝向 = camYaw读数 + CAM_YAW_OFFSET。"""
    return (cam_yaw + CAM_YAW_OFFSET) % 360


def cam_for_direction(world_angle):
    """让真实朝向 = world_angle 时, camYaw读数应设为多少。"""
    return (world_angle - CAM_YAW_OFFSET) % 360

def game_window():
    """返回 (hwnd, left, top, width, height)。"""
    import ctypes as _ct
    import ctypes.wintypes as _wt
    u = _ct.windll.user32
    u.SetProcessDPIAware()
    wins = []
    EW = _ct.WINFUNCTYPE(_ct.c_int, _ct.c_void_p, _ct.c_void_p)
    def _cb(h, l):
        b = _ct.create_unicode_buffer(256)
        u.GetWindowTextW(h, b, 256)
        if b.value.strip() == "洛克王国：世界":
            r = _wt.RECT()
            u.GetWindowRect(h, _ct.byref(r))
            wins.append((h, r.left, r.top, r.right - r.left, r.bottom - r.top))
        return 1
    u.EnumWindows(EW(_cb), 0)
    return wins[0] if wins else None


_focus_state = [0.0]


def ensure_focus(max_age=2.0):
    """确保游戏窗口在前台。返回是否成功。

    注意: **不要按 Alt** —— 实测会让游戏卡死(用户反馈)。
    只用 SetForegroundWindow。
    """
    import ctypes as _ct
    import time as _t
    u = _ct.windll.user32
    w = game_window()
    if not w:
        return False
    b = _ct.create_unicode_buffer(256)
    u.GetWindowTextW(u.GetForegroundWindow(), b, 256)
    if "洛克王国" in b.value and "Harness" not in b.value:
        _focus_state[0] = _t.time()
        return True
    if _t.time() - _focus_state[0] < max_age:
        return True
    u.SetForegroundWindow(w[0])
    _t.sleep(0.5)
    b = _ct.create_unicode_buffer(256)
    u.GetWindowTextW(u.GetForegroundWindow(), b, 256)
    ok = "洛克王国" in b.value
    _focus_state[0] = _t.time()
    return ok

def scene_state():
    """pad 服务的场景识别。返回 (scene, confident)。

    可识别: 大世界/地图/战斗/剧情对话/纯鼠标/拍照/家园室内/家具装修/互动轮盘。
    **非大世界说明有 UI 面板开着 —— 此时不能移动/转视角**
    (纯鼠标场景尤其: 右摇杆变成移鼠标, 场景切换时还会漂移)。
    """
    import json as _json
    import urllib.request as _req
    try:
        d = _json.loads(_req.urlopen(PAD + "/scene", timeout=6).read().decode())
        return d.get("scene"), bool(d.get("confident"))
    except Exception:
        return None, False


def in_world():
    """当前是否处于大世界(无 UI 面板)。识别不可靠时返回 True(不阻塞)。"""
    sc, ok = scene_state()
    if not ok or sc is None:
        return True
    return sc == "大世界"

def wilds_fresh(max_age_ms=8000, require_world=True):
    """当前 AOI 内的野怪, 只返回数据新鲜的。

    数据时效规则(实测 2026-12-06):
    - 服务端 wilds 由 0x0133 移动包附带的 actor 数据推送(PushWildsAll),
      所以角色移动/瞄准/丢球时才会刷新;
    - 完全静止时不更新, 超过 90s TTL 会被清空 -> 接口返回空列表;
    - 战斗场景没有 AOI 实体, 进战斗期间 wilds 为空是正常的。
    """
    if require_world:
        st = player_state()
        if st.get("inBattle") or st.get("err"):
            return []
    ws = wilds()
    return [w for w in ws if (w.get("ageMs") or 0) <= max_age_ms]

def battle_state(acc=None):
    """战斗状态(专用轻接口, 比 player_state 可靠)。

    返回 {inBattle, canFlee, battleRow, round, chess, mode, ageMs}
    - inBattle: 0x1316 进战斗挂上, 0x132c 结束时摘掉
    - canFlee: PVE(mode 1) 可逃; PVP 与龙骑士棋局不可逃
    服务端注释: 跑图脚本每 100~200ms 轮询这个接口。
    """
    a = acc or account()
    if not a:
        return {"inBattle": False}
    return get("/api/script/battle?account=" + a)

def wilds_refresh(max_age_ms=20000, tries=3, step_cm=900):
    """取新鲜野怪; 列表为空/过期时自动走一小步刷新 AOI 再取。

    为什么需要: wilds 由 0x0133 移动包附带 actor 数据推送,
    角色完全静止时不刷新, 90s TTL 后清空。
    实测: 每次 move_to 停下后几秒内 wilds 就可能变 0。

    这里做的是「小步移动触发刷新」, 不改变朝向语义。
    """
    import random as _rnd
    ws = wilds_fresh(max_age_ms=max_age_ms)
    if ws:
        return ws
    for _ in range(tries):
        p = position()
        if not p.get("x"):
            time.sleep(1)
            continue
        cx, cy = p.get("x"), p.get("y")
        ang = _rnd.uniform(0, 360)
        import math as _m
        tx = cx + _m.cos(_m.radians(ang)) * step_cm
        ty = cy + _m.sin(_m.radians(ang)) * step_cm
        _pad_safe("/pad/stick", {"lx": 0, "ly": 28000, "ms": 700})
        time.sleep(0.9)
        ws = wilds_fresh(max_age_ms=max_age_ms)
        if ws:
            return ws
    return []


def _pad_safe(path, data=None):
    import json as _j
    import urllib.request as _r
    try:
        req = _r.Request(PAD + path,
                        data=_j.dumps(data).encode() if data else None,
                        headers={"Content-Type": "application/json"})
        return _j.loads(_r.urlopen(req, timeout=15).read().decode())
    except Exception as e:
        return {"err": str(e)[:50]}