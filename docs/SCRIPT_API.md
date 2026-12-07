# 脚本 / 自动化对接接口

给**外部脚本**（Python、按键精灵、AutoHotkey、Node…）用的只读接口。
设计与前端页面接口分离：字段精简、契约稳定、高频轮询友好。

> 数据全部来自**抓包**（真实协议），比 OCR / 识图准确得多，且没有延迟。

## 基址

```
https://<抓包机 IP>:4939
```

自签证书，脚本里记得关校验：

```python
import urllib.request, ssl, json
ctx = ssl.create_default_context()
ctx.check_hostname = False
ctx.verify_mode = ssl.CERT_NONE
B = "https://192.168.5.222:4939"
ACC = "UID:436266821"
```

`account` 参数可省略——单账号时会自动取最近有数据的那个。

---

## 1. 当前位置

```
GET /api/script/position?account=UID:xxx
```

```json
{
  "online": true,
  "account": "UID:436266821",
  "sceneResId": 10003,
  "sceneName": "黑水峡",
  "layerId": 0,
  "x": 12345, "y": 6789, "z": 300,
  "u": 0.4821, "v": 0.3310,
  "heading": 90.5,
  "stop": false,
  "ageMs": 120
}
```

- `x/y/z`：世界坐标，**自动寻路用这个**
- `u/v`：底图归一化坐标（0-1），画图/截图定位用
- `heading`：朝向角度（0=东，顺时针）
- `online`：最近 15s 内是否有位置包
- `ageMs`：距最后一次位置上报多久

---

## 2. 附近野生宠物

```
GET /api/script/wildpets?account=UID:xxx&limit=20
```

```json
[
  { "id": 123, "name": "电咩咩", "level": 38,
    "x": 12400, "y": 6800, "z": 300,
    "chess": false, "shiny": false, "dist": 120 }
]
```

已按与玩家的**距离升序**排好，`dist` 是欧氏距离。
`chess=true` 表示战棋（龙骑士）目标。

---

## 3. 一次拿全（推荐）

```
GET /api/script/snapshot?account=UID:xxx
```

```json
{ "ts": 1796229355027, "account": "UID:xxx",
  "position": { ... }, "wildPets": [ ... ] }
```

一个决策周期调一次即可，省一半请求。

---

## 4. 跑图路线导航

```
GET /api/script/route?account=UID:xxx&id=12   # 指定路线
GET /api/script/route?account=UID:xxx         # 自动选当前场景的路线
```

```json
{
  "route": { "id": 12, "name": "矿点 A 线", "points": [...] },
  "nextIndex": 3,
  "nextPoint": { "x": 12500, "y": 6900, "z": 300 },
  "nextDist": 420,
  "totalCount": 8
}
```

**下一跳自动算好**：跳过距玩家 < 150 世界单位的点（视为已到达），返回最近尚未到达的那个。
`nextDist=0` 且 `nextIndex` 是最后一个点 ⇒ 路线走完。

---

## 完整示例：自动跑图

```python
import time, json

def snapshot():
    r = urllib.request.urlopen(B + "/api/script/snapshot?account=" + ACC, context=ctx)
    return json.load(r)

def route():
    r = urllib.request.urlopen(B + "/api/script/route?account=" + ACC, context=ctx)
    return json.load(r)

while True:
    snap = snapshot()
    if not snap["position"] or not snap["position"]["online"]:
        time.sleep(1); continue

    rt = route()
    np = rt.get("nextPoint")
    if not np:
        print("没有可用路线"); time.sleep(3); continue
    if rt["nextDist"] == 0:
        print("路线完成"); break

    p = snap["position"]
    dx, dy = np["x"] - p["x"], np["y"] - p["y"]
    import math
    heading = math.degrees(math.atan2(dy, dx)) % 360
    # 这里换成你的输入方案(模拟摇杆/键盘),朝 heading 走
    print(f"前往第 {rt['nextIndex']} 点, 距离 {rt['nextDist']}, 朝向 {heading:.1f}°")
    time.sleep(0.15)
```

---

## 完整示例：自动找最近的野生宠物

```python
snap = snapshot()
if snap["wildPets"]:
    target = snap["wildPets"][0]   # 已按距离排序
    print(f"最近目标: {target['name']} Lv.{target['level']} 距离 {target['dist']}")
    # 朝 target 的 x/y 走,进入交互距离后触发战斗
```

---

## 路线管理接口（给页面/脚本建路线用）

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/routes?account=X&scene=10003` | 列出路线 |
| POST | `/api/routes?account=X` | 新建路线 |
| GET | `/api/routes/{id}` | 取单条 |
| DELETE | `/api/routes/{id}` | 删除 |
| POST | `/api/routes/{id}/share` | 生成/取消分享码 |
| POST | `/api/routes/import` | 按分享码导入 |

新建路线请求体：

```json
{
  "name": "矿点 A 线",
  "sceneResId": 10003,
  "kind": "gather",
  "points": [
    { "x": 12300, "y": 6800, "z": 300, "note": "第一个矿" },
    { "x": 12500, "y": 6900, "z": 300 }
  ]
}
```

也可以直接在**地图页**点「🛤 跑图路线」→「画新路线」，按顺序点地图即可。

---

## 实时推送（SSE，可选）

```
GET /api/stream?account=UID:xxx
```

事件类型：`position` / `wildpets` / `battle` / `pet` / `eggs` / `flowers` /
`gather` / `home` / `paint` / `stars` / `starzones` / `event`

比轮询更省资源，适合需要毫秒级响应的场景。

---

## 注意

- 所有接口**只读**（路线管理除外），不会向游戏发送任何操作。
- 接口不负责「操作游戏」——按键/模拟输入需要你自己的方案（ADB、硬件、窗口消息…）。
- 坐标是**世界坐标**，不同场景不可直接比较；跨场景路线需按 `sceneResId` 分组。

## 5. 系别克制（战斗模拟）

```
GET /api/type-chart                    # 整张克制表(22 系)
GET /api/restraint?atk=4&def=3         # 单对查询
```

```json
{ "atk": 4, "atkName": "火系", "def": 3, "defName": "草系",
  "type": 1, "multiplier": 2 }
```

倍率含义（与游戏 `BATTLE_GLOBAL_CONFIG` 一致，已用抓包伤害值验证）：

| type | 含义 | 倍率 |
|---|---|---|
| 0 | 无克制 | ×1.00 |
| 1 / 2 | 克制 | ×2.00 |
| 3 | 三克制 | ×3.00 |
| -1 | 被抵抗 | ×0.50 |
| -2 | 双抵抗 | ×0.75 |
| -3 | 三抵抗 | ×0.99 |

常用系别 id：3 草 / 4 火 / 5 水 / 6 光 / 7 地 / 8 石 / 9 冰 / 10 龙 /
11 电 / 12 毒 / 13 虫 / 14 武 / 15 翼 / 16 萌 / 17 鬼 / 18 恶 / 19 机 / 20 幻

---

## 6. 技能参数

```
GET /api/skill/{id}
```

```json
{ "id": 7040320, "name": "火云车", "desc": "对敌方精灵造成物理伤害。",
  "icon": "704026", "type": "火", "energy": 5 }
```

`id` 是 `SKILL_CONF` 的 id，等于战斗帧里 `skillId ` 除以 100。

---

## 完整示例：判断能否秒杀

```python
def can_oneshot(atk_stat, skill_power, atk_type, def_type, def_hp):
    mult = json.load(
        urllib.request.urlopen(
            B + f"/api/restraint?atk={atk_type}&def={def_type}", context=ctx)
    )["multiplier"]
    # 简化公式:威力 × 克制倍率 × 攻击/防御系数(实际公式见 battle-research)
    dmg = skill_power * mult * (atk_stat / 100.0)
    return dmg >= def_hp, dmg
```

## 7. 采集点坐标（自动采矿）

```
GET /api/script/gathers?scene=10003&near=1&limit=20
```

```json
[{ "sceneResId": 10003, "cfgId": 50096,
   "name": "可可果树-秋天版", "item": "可可果树-秋天版", "quality": 0,
   "x": 533350, "y": 578987, "z": 2839, "dist": 420 }]
```

- `scene` 省略时用玩家当前场景
- `near=1` 时按与玩家距离升序，并返回 `dist`
- 同一点位重复出现会被归并（同 cfgId 且距离 < 300 世界单位）

```
GET /api/gather/stats        # 覆盖情况
````

```json
{ "total": 5, "byScene": { "10003": 5 } }
```

**重要**：采集点坐标**跑过才有**——采集物是场景实体，坐标只在进场景快照
（0x014a）与 AOI 进入通知（0x0414/0x0413）里下发，配置表
（`MEGAMAP_GATHERING_CONF`）只有分类没有坐标。跑得越多，库越全。

### 补数据的两种方式

**实时**（游戏在线时自动积累）：抓包服务运行时自动写入，无需干预。

**离线**（用历史 pcap 回放）：

```bash
rocom-capture -db rocom.db -addr :49399 \
  -account "UID:436266821" \
  -pcap "pcap/rocom-20261202-140058.pcap00"
```

`-account` 是**回放专用**：pcap 常从会话中途开始、没有登录包，
不加它所有消息会因无法归属账号被丢弃。

---

## 完整示例：自动采矿

```python
import time, math

def nearest_gather(max_dist=2000):
    """找最近的采集点。"""
    r = urllib.request.urlopen(
        B + "/api/script/gathers?near=1&limit=1", context=ctx)
    lst = json.load(r)
    if lst and lst[0].get("dist", 99999) <= max_dist:
        return lst[0]
    return None

def move_to(target):
    """朝目标走一步（换成你的输入方案）。"""
    snap = json.load(urllib.request.urlopen(
        B + "/api/script/snapshot?account=" + ACC, context=ctx))
    p = snap["position"]
    if not p:
        return False
    dx, dy = target["x"] - p["x"], target["y"] - p["y"]
    dist = math.hypot(dx, dy)
    if dist < 150:
        return True   # 到达，可以交互采集
    heading = math.degrees(math.atan2(dy, dx)) % 360
    print(f"前往 {target['name']} 距离 {dist:.0f} 朝向 {heading:.0f}°")
    # TODO: 按 heading 推摇杆
    return False

while True:
    t = nearest_gather()
    if not t:
        print("附近没有采集点"); time.sleep(5); continue
    if move_to(t):
        print(f"到达 {t['name']}，触发采集交互")
        time.sleep(2)
    time.sleep(0.2)
```

## 8. 战斗实时状态（跑图时及时逃跑）

```
GET /api/script/battle?account=UID:xxx
```

```json
{ "inBattle": true, "battleRow": 42, "battleCfgId": 307003,
  "battleMode": 1, "round": 3, "chess": false,
  "canFlee": true, "ageMs": 12500, "startedAt": 1796300000 }
```

- `inBattle`：0x1316 进战斗时置 true，0x132c 结束时置 false
- `canFlee`：按 `battle_mode` 判定 —— **1=PVE 可逃**，PVP / 龙骑士棋局不可逃
- 内部走内存（不查库），**100ms 级轮询也无压力**

**逃跑动作**：确认 `canFlee=true` 后，手柄按 **B**（B→Escape→`IA_BattleRunAwayStart`）。

---

## 9. 传送点

```
GET /api/script/gathers?kind=teleport&scene=10003
```

与采集点同一个接口，用 `kind` 区分：

| kind | 内容 | 数量 |
|---|---|---|
| `gather` | 矿石/果树/灵石等采集物 | 630 种 |
| `teleport` | 魔力之源 / 传送石屋 / 副本出入口 | 171 种 |

返回字段与采集点相同（含世界坐标 x/y/z）。

> **注意**：抓包能看到传送协议（`471/473 WORLD_MAP_TELEPORT_TO_NPC_REQ`），
> 但**我们不发包**。正确做法是手柄走 UI：开地图 → 摇杆移光标 → A 确认。
> 地图内是「虚拟光标」而非鼠标，对自动化更友好。

---

## 完整示例：跑图遇战斗自动逃跑

```python
import time, json

def in_battle():
    r = json.load(urllib.request.urlopen(
        B + "/api/script/battle?account=" + ACC, context=ctx))
    return r

def pad(key, ms=350):
    """调执行器：虚拟手柄（见 docs/AUTOMATION.md 阶段 2）。"""
    req = urllib.request.Request(
        "http://127.0.0.1:47800/pad/press",
        data=json.dumps({"key": key, "ms": ms}).encode(),
        headers={"Content-Type": "application/json"}, method="POST")
    urllib.request.urlopen(req)

while True:
    st = in_battle()
    if st["inBattle"]:
        if st["canFlee"]:
            print(f"进战斗(第{st.get('round',0)}回合)，逃跑")
            pad("b", 300)          # B -> Escape -> 逃跑
            time.sleep(1.5)
            # 二次确认：还在战斗就再按一次
            if in_battle()["inBattle"]:
                pad("b", 300)
        else:
            print("不可逃战斗，等待结束")
            time.sleep(3)
        continue
    # ... 正常跑图逻辑
    time.sleep(0.2)
```
# 补充接口（v2，2026-12-06 补全）

> 本节补齐上面未覆盖的 14 个脚本接口。全部为 `GET`，全部只读。

## 24. 性格对照表 `natures`

每种性格固定 +10% 一维 / -10% 另一维，与个体无关。玩家记不住，脚本里也用得上。

```
GET /api/natures
```

```json
{
  "count": 30,
  "natures": [
    {"id": 2, "name": "固执", "pos": "attack", "neg": "spAttack", "posName": "物攻", "negName": "魔攻"},
    {"id": 28, "name": "平和", "pos": "hp", "neg": "spAttack", "posName": "生命", "negName": "魔攻"}
  ]
}
```

`pos`/`neg` 是六维键名（`hp/attack/spAttack/defense/spDefense/speed`），`*Name` 是中文。
映射来自 `NATURE_CONF` 的 79–84 编码，已用 800 只宠物实测反推校验，详见 [NATURE_ONLINE.md](NATURE_ONLINE.md)。

> 注意 `NATURE_CONF` 有 31 行，第 31 行重名「平和」且 pos/neg 与 28 号互换；
> 接口按 1–30 截断并按名去重，返回的就是游戏内那 30 种。

## 25. 扫描路线规划 `/api/scan/plan`

想「传一遍全图找异色/炫彩」时，给一串尽量少的落点，让它们的覆盖圆盖住所有候选位置。

```
GET /api/scan/plan?scene=10003&radius=100
```

| 参数 | 说明 |
| --- | --- |
| `scene` | `scene_res_id`（如 10003） |
| `radius` | 覆盖半径，**单位米**（默认 100）。坐标内部是厘米，接口按米收 |

```json
{
  "points": 366, "covered": 366, "radius": 100, "radiusCm": 10000, "scene": 10003,
  "stops": [{"x": 360311, "y": 555600, "count": 3}]
}
```

算法：贪心集合覆盖 + 最近邻排序 + 2-opt。落点之间不必连续走（可传送/飞行），故按 TSP 近似。

实测（场景 10003，366 个采集点）：50m→109 落点、**100m→63**、150m→41、200m→29、300m→17、500m→8。

```python
import requests
BASE = "http://192.168.5.222:4939"
acc = "UID:436266821"

d = requests.get(f"{BASE}/api/scan/plan", params={
    "account": acc, "scene": 10003, "radius": 100,
}).json()

print(f"{d['points']} 个候选点 -> {len(d['stops'])} 个落点（{d['radius']}m）")
for i, st in enumerate(d["stops"], 1):
    print(f"{i:3d}. ({st['x']}, {st['y']})  覆盖 {st['count']} 个")
```

> **限制**：野怪刷新点坐标不在任何客户端配置里（`AREA_SCENEOBJ_CONF` 为空，服务器动态生成），
> 所以当前输入是实测累积的采集点，不是野怪点。跑的趟数多了规划才准。

## 关于请求频率（重要）

**服务端目前没有任何限流机制。** 没有令牌桶、没有 429、没有并发上限。

这既是优点也是风险：

```
✅ 优点: 脚本可以按需高速轮询，不会被拒
✅ 数据全在内存/本地 SQLite，单次响应通常 < 2KB
⚠️ 风险: 无保护。脚本写死循环会打满 CPU，影响抓包实时性
```

**实测数据**：

| 指标 | 数值 |
|---|---|
| 单次响应大小 | 0.3 ~ 3 KB |
| 常规轮询（前端默认） | 500 ms |
| 已验证可用最快 | 100 ms |
| 单次响应耗时 | < 5 ms（局域网） |

**建议频率**：

| 场景 | 建议间隔 | 说明 |
|---|---|---|
| 角色状态跟踪 | 200 ~ 500 ms | 与前端轮询同量级 |
| 跑图导航 | 100 ~ 300 ms | 需要及时修正方向 |
| 采集点扫描 | 1 ~ 2 s | 数据变化慢，不必高频 |
| 静态配置查询（克制表/技能） | 一次性缓存 | 内容不变，缓存即可 |

**并发建议**：所有 `/api/script/*` 接口共享同一个 SQLite 读连接池，
并发请求会排队。**建议串行调用**，不要开多线程狂打。

**如果发现服务变慢**：先看 `journalctl -u rocom-capture -n 50`，
若出现 `[HB]` 日志堆积，说明高频查询挤占了抓包线程，应降低轮询频率。

---

## 10. 角色完整状态 `player_state`

```
GET /api/script/player_state?account=UID:xxx
```

一次拿全角色状态，**45 个字段**。是自动化脚本最该用的接口。

```json
{
  "account": "UID:436266821",
  "hasData": true,
  "hasPosition": true,
  "sceneSource": "position",
  "uiState": "world",
  "uiReason": "",
  "online": true,
  "heartbeatMs": 1204,
  "sceneResId": 10003,
  "sceneName": "卡洛西亚大陆",
  "layerId": 0,
  "x": 442346, "y": 667989, "z": 1265,
  "u": 0.3342, "v": 0.6372,
  "heading": -123.8,
  "ageMs": 120,
  "moveMode": 6,
  "moveModeName": "FLY_GLIDING",
  "moveModeLabel": "飞行·滑翔",
  "stop": false,
  "speed": 740.5,
  "speedX": 730.1, "speedY": 124.4,
  "riding": true,
  "moving": true,
  "flying": true,
  "swimming": false,
  "climbing": false,
  "spurting": false,
  "staminaDrain": false,
  "staminaOk": true,
  "staminaCur": 2100,
  "staminaMax": 2100,
  "staminaRatio": 1.0,
  "staminaLow": false,
  "staminaCritical": false,
  "inBattle": false,
  "battleId": 0,
  "battleCfgId": 0,
  "battleMode": 0,
  "battleRound": 0,
  "battleChess": false,
  "nearbyThreats": 0
}
```

**关键字段说明**：

| 字段 | 类型 | 说明 |
|---|---|---|
| `moveMode` | int | SceneMoveType 枚举（见下） |
| `moveModeName` | string | 英文名，如 `FLY_GLIDING` |
| `moveModeLabel` | string | 中文标签，如 `飞行·滑翔`、`乘骑·冲刺` |
| `riding` | bool | 是否乘骑（**200ms 窗口判定**，见注意事项） |
| `moving` | bool | 是否在动（速度 > 30 cm/s 或非静止模式） |
| `flying` | bool | `moveMode ∈ {4,5,6,7}` |
| `swimming` | bool | `moveMode ∈ {8,9,10}` |
| `climbing` | bool | `moveMode ∈ {11,12,13,14}` |
| `spurting` | bool | 冲刺且未乘骑 |
| `staminaOk` | bool | 是否已抓到体力包（**false 时体力字段全部无效**） |

**`moveMode` 枚举**（来自 `all.pb` 的 `SceneMoveType`）：

```
0  NONE              未知
1  GROUND_STATIC     地面静止
2  GROUND_MOVE       地面移动
3  GROUND_SPURT      地面冲刺（也可能表示坠落，看 z 速度）
4  FLY_UP            飞行·上升
5  FLY_DOWN          飞行·下降
6  FLY_GLIDING       飞行·滑翔
7  FLY_STATIC        飞行·悬停
8  SWIM_MOVE         游泳
9  SWIM_SPURT        游泳冲刺
10 SWIM_STATIC       游泳静止
11 CLIMB_STATIC      攀爬静止
12 CLIMB_MOVE        攀爬移动
13 CLIMB_JUMP        攀爬跳跃
14 CLIMB_WATER_JUMP  涉水攀爬
100 RUNNING           跑步（**自定义值**，协议里没有）
```

**注意 `moveMode=100` 是后端按速度推断的自定义档**：
地面时速度 250~530 cm/s 判为跑步，530+ 判为冲刺。

**乘骑判定的坑**：

```
riding 不是直接读单帧 ride_move 字段，而是 200ms 窗口。
原因: 同一次操作产生的一对包(true/false)常在 5ms 内先后到达，
      单帧采样会随机落在 false 上。
实测: 客户端是事件驱动，静止期间完全不发包，所以 200ms 足够。
```

---

**关于字段完整性**（2026-12-06 修正）：

早期版本的 `player_state` 有 15 个字段带 `json:",omitempty"`，零值时整个字段被省略。
这导致调用方无法区分「字段不存在」和「值为 0」——例如 `staminaCur` 为 0 时字段消失，
脚本会误以为接口变了。**已全部移除 `omitempty`**，现在 45 个字段恒定返回。

唯一保留 `omitempty` 的是 `account`（单账号时可省略该参数，由服务端兜底取值）。

## 11. 多账号列表 `characters`

```
GET /api/script/characters
```

一次拿全部账号的状态（每个账号的主体与 `player_state` 完全同源）。

```json
[
  { "account": "UID:436266821", "hasData": true, "online": true, ... },
  { "account": "UID:3620757",   "hasData": true, "online": false, ... }
]
```

**用于多开场景**：一次请求拿全，不必逐个账号轮询。

---

## 12. 界面状态 `ui_state`

```
GET /api/script/ui_state?account=UID:xxx
```

判断当前在哪个界面，**按键前必须查**（同一手柄键在不同界面含义不同）。

```json
{
  "account": "UID:436266821",
  "state": "world",
  "reason": "",
  "heartbeatMs": 1204,
  "ageMs": 120,
  "signals": { "hasPos": true, "moving": true, "inBattle": false }
}
```

**`state` 取值**：

| 值 | 含义 | 判据 |
|---|---|---|
| `world` | 大世界 | 有心跳 + 有位置 + 在动 |
| `menu` | 菜单/地图 | 有心跳但长时间无位置包 |
| `battle` | 战斗中 | `inBattle == true` |
| `unknown` | 无法判定 | 服务刚启动或客户端未连接 |

---

## 13. 体力 `stamina`

```
GET /api/script/stamina?account=UID:xxx
```

```json
{
  "ok": true,
  "cur": 2100,
  "max": 2100,
  "ratio": 1.0,
  "low": false,
  "critical": false,
  "draining": false,
  "ageMs": 350
}
```

**注意**：体力是**请求驱动**的（客户端按需询问服务器），不是持续推送。
`ok: false` 表示还没抓到体力包，此时 `cur/max/ratio` 全部无效。

---

## 14. 采集点 `gather_points`（服务端维护状态）

```
GET /api/script/gather_points?account=&res=10003&near=1&state=1&limit=50
```

| 参数 | 说明 |
|---|---|
| `res` | 场景 res ID（10003 = 卡洛西亚大陆） |
| `near=1` | 只返回角色附近的点 |
| `state` | 过滤状态：`1`=未采集，`2`=已采集 |
| `limit` | 返回条数上限 |

```json
{
  "total": 3932,
  "unpicked": 3201,
  "collected": 731,
  "unknown": 0,
  "returned": 50,
  "groups": [
    { "name": "黄石榴石", "icon": "gather_100675.webp", "total": 320, "unpicked": 280 }
  ],
  "points": [
    { "x": 442100, "y": 668200, "z": 1200,
      "u": 0.3341, "v": 0.6373,
      "name": "黄石榴石", "icon": "gather_100675.webp",
      "state": 1, "distMeters": 42.5, "priority": 100 }
  ]
}
```

**`state` 语义**：

| 值 | 含义 | 依据 |
|---|---|---|
| 0 | 未知 | AOI 未下发过该点，无法判断 |
| 1 | 未采集 | 该点当前活跃 |
| 2 | 已采集 | 该点从 AOI 消失或发过采集包 |

---

## 15. 采集事件流 `gather_events`

```
GET /api/script/gather_events?account=UID:xxx
```

最近 20 条采集事件（环形缓冲），用于「刚采了什么」的即时反馈。

```json
[
  { "ts": 1796497068694, "opcode": "0x15b8", "name": "黄石榴石",
    "x": 442100, "y": 668200, "hex": "0a03..." }
]
```

---

## 16. 附近采集实体 `entities`

```
GET /api/script/entities?account=&radius=50&x=&y=
```

与 `gather_points` 的区别：

| 接口 | 数据来源 | 含义 |
|---|---|---|
| `gather_points` | **静态配置** `wiki_poi.json` | 所有已知采集点（3932 个） |
| `entities` | **实时抓包 AOI** | 当前场景真实存在的采集实体 |

---

## 17. 地图标记分组 `mark_groups`

```
GET /api/script/mark_groups?account=UID:xxx&scene=10003
```

玩家在地图上自定义的标记，按类型分组（任务标记/头目标记/自定义标记）。

```json
[
  { "type": 0, "label": "任务", "total": 12, "track": true },
  { "type": 1, "label": "头目", "total": 5,  "track": false }
]
```

---

## 18. 地图标记点 `marks`

```
GET /api/script/marks?account=UID:xxx&near=1
```

比 `mark_groups` 更细，返回具体坐标。

---

## 19. 传送点 `teleports`

```
GET /api/script/teleports?account=UID:xxx
```

已解锁的魔力之源/庇护所等传送点。

---

## 20. 魔力之源解锁 `mana_unlocked`

```
GET /api/script/mana_unlocked?account=UID:xxx&res=10003
```

与服务端内存一致；服务刚重启时会从库恢复。

---

## 21. 传送结果 `teleport_result`

```
GET /api/script/teleport_result?account=UID:xxx
```

最近一次传送的结果（`ret_code == 0` 表示成功）。

---

## 22. 地图分块 `mapblocks`

```
GET /api/script/mapblocks?account=UID:xxx
```

已解锁的地图区块（用于判断哪些区域可去）。

---

## 23. 探索进度 `progress`

```
GET /api/script/progress?account=UID:xxx
GET /api/script/progress/check?account=&kind=gather&name=黑晶琉璃
```

`progress` 返回各区域收集进度；`progress/check` 查单一项是否已收集。

---

## 接口完整清单（20 个）

| # | 路径 | 用途 | 响应大小 |
|---|---|---|---|
| 1 | `/api/script/position` | 当前位置 | ~1 KB |
| 2 | `/api/script/wildpets` | 附近野生宠物 | ~2 KB |
| 3 | `/api/script/snapshot` | 一次拿全 | ~3 KB |
| 4 | `/api/script/route` | 跑图路线 | ~2 KB |
| 5 | `/api/script/battle` | 战斗实时状态 | ~1 KB |
| 6 | `/api/script/gathers` | 采集点（静态） | ~2 KB |
| 7 | `/api/script/gather_points` | 采集点（含状态） | ~3 KB |
| 8 | `/api/script/gather_events` | 采集事件流 | ~2 KB |
| 9 | `/api/script/entities` | 附近采集实体 | ~1 KB |
| 10 | `/api/script/player_state` | **角色完整状态** | ~2 KB |
| 11 | `/api/script/characters` | 多账号列表 | ~2 KB/账号 |
| 12 | `/api/script/ui_state` | 界面状态 | ~0.5 KB |
| 13 | `/api/script/stamina` | 体力 | ~0.3 KB |
| 14 | `/api/script/mark_groups` | 标记分组 | ~0.5 KB |
| 15 | `/api/script/marks` | 标记点 | ~1 KB |
| 16 | `/api/script/teleports` | 传送点 | ~1 KB |
| 17 | `/api/script/mana_unlocked` | 魔力之源解锁 | ~0.5 KB |
| 18 | `/api/script/teleport_result` | 传送结果 | ~0.3 KB |
| 19 | `/api/script/mapblocks` | 地图分块 | ~0.5 KB |
| 20 | `/api/script/progress` | 探索进度 | ~1 KB |

