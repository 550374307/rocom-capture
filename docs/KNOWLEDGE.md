# 游戏知识库（代码化）

> 用户要求：「如何把知识固化下来，把操作写成工具类，这样应该就不会忘记了」
>
> **答案：知识写在 `rkcctl/knowledge.py` 里，文档只是它的说明书。**
> 改代码就是改知识，查代码就是查知识，不依赖记忆。

---

## 一、为什么要代码化

之前的问题：
- 查到的结论只留在对话里，几轮之后忘了
- 文档写了但没人读，代码里又是另一套
- 同一个坑踩多次（`moveMode=4` 是游泳、`ability_path` 不传就空、`\r` 是回车符）

**做法**：把知识写成**可执行的代码常量 + 方法**，
让「查知识」和「用知识」是同一件事。

---

## 二、knowledge.py 的结构

```python
from rkcctl.knowledge import KeyMap, Movement, RideType, MoveMode, Vitality, Knowledge

# 查按键
KeyMap.BIGWORLD["interact"]     # -> ("x", "West -> F", "采集/采矿/交互")

# 算摇杆
Movement.stick_from_heading(want_deg=45, heading_deg=-102)   # -> (lx, ly)

# 判状态
MoveMode.is_swimming(4)          # -> True（实测确认）
MoveMode.is_flying(6)            # -> True

# 算体力
Vitality.distance_left_m(cur=1000, speed_cms=720, cost_per_sec=20)   # -> 360m

# 打印全部知识
Knowledge().report()

# 列未验证项
Knowledge().unverified
```

---

## 三、四个类的内容

### KeyMap —— 按键映射（权威：mapping_full.txt）

```python
BIGWORLD = {
    "jump":      ("a", "South -> Space", "跳跃"),
    "interact":  ("x", "West -> F", "采集/采矿/交互"),
    "map":       ("start", "Start -> M", "打开地图"),
    "cancel":    ("back", "Back -> Escape", "取消/返回"),
    ...
}
MAP = {"click": ("a", ...), "close": ("back", ...)}
BATTLE = {"click": ("a", ...), "escape": ("b", ...), "confirm": ("back", ...), ...}
```

**每条都是三元组 `(虚拟手柄键, WeGame 原文, 用途)`**，来源可追溯。

### Movement —— 移动参数（全部实测）

| 参数 | 值 | 来源 |
|---|---|---|
| `DEADZONE` | 24000 | 实测：低于此值完全不动 |
| `MAG_FULL` | 32767 | 实测：只有推满才正常 |
| `SPEED_CMS` | 380 | 实测：1.5s 走 5.66m |
| `SEG_MS` | 400 | 位置延迟 0.5~1s，超过会冲过头 |
| `POS_WAIT_MS` | 850 | 每段后等待 |

### MoveMode —— 两套枚举（容易混）

```python
# SceneRideAllType（坐骑类型）
SWIM = 4        # ★ 实测确认
FLY = 6
# SceneMoveType（移动方式）—— 另一套
SWIM_A/B/C = 11/12/13

is_swimming(mm)  # 认 4, 11, 12, 13
is_flying(mm)    # 认 6, 7, 8, 9
```

**坑**：原来只认 11/12/13，导致人在水里却报「无风险」。

### Vitality —— 体力

```python
MAX_DEFAULT = 1000
RECOVER_PER_TICK = 20
RECOVER_DELAY_S = 150
DECAY_THRESHOLD_PCT = 25     # 低于此百分比减速
DECAY_PCT = 50               # 减速 50%
COST_RUN = 20   COST_SWIM = 17   COST_FLY = 24
```

---

## 四、teleport.py —— 传送工具

```python
from rkcctl import teleport

teleport.report()                        # 打印现状
teleport.open_map()                      # 开地图（实测有效）
teleport.close_map()
teleport.teleports()                     # 353 个传送点
teleport.nearest_teleport(x, y, npc_id=60280)   # 最近的魔力之源
```

**实测确认的能力**：
- ✓ `start` 键能打开地图（场景识别 `scene=地图`, hit=0.47）
- ✓ 地图界面 `left_stick` = Mouse 模式
- ✓ `a` = 左键点击，`b` = Esc 关闭

**未完成**：`u/v` → 屏幕像素的映射未校准。

---

## 五、未验证清单（必须保留）

写在 `Knowledge().unverified` 里，每次 `report()` 都会打印：

| 项 | 现状 | 下一步 |
|---|---|---|
| 骑乘操作 | 按 `y` / 长按 `y` / `lthumb` / `x` 实测均无效 | 试右摇杆轮盘、背包选精灵、场景识别确认面板 |
| 传送操作 | 开地图已通，选点未通 | 校准 u/v → 屏幕像素 |
| 采集交互 | 按 `x` 后背包是否变化未确认 | 需在陆地采集点验证 |
| 二连跳 | `DoubleJumpCD` 具体值未标定 | 需实测跳跃间隔 |

**原则**：未验证的**不写成结论**，明确标注，避免以后误用。

---

## 六、查证路径（下次遇到新问题照这个走）

1. **WeGame 映射** → `D:\Portable\wegame-pad-analysis\mapping_full.txt`
   （13 场景 + 循环组 + 轮盘菜单，权威）
2. **游戏配置表** → `/root/Downloads/rocom/parsed/.../BinDataCompressed\*.json`
   （注意：`GUIDE_CONF` 是 3D 引导箭头，**不是**教学手册）
3. **客户端逻辑** → 反编译 `.luac`（`/opt/unluac/unluac.jar`）
   （注意：输入绑定在 UE InputAction 资产里，Lua 层看不到）
4. **实测验证** → 场景识别 `http://127.0.0.1:8765/scene` + 截图

**查完立刻写进 knowledge.py**，不要只留在对话里。
