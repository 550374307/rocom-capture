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
