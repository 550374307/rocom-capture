# 精灵全量权威映射

> 2026-12-09 建立。**覆盖游戏内全部精灵与形态。**
> 数据：`navdata/pets_all.json`（0.7 MB，自动生成）
>
> 生成脚本逻辑见本文第五节，可随时重跑。

---

## 一、总量

| 项 | 数量 | 来源表 |
|---|---|---|
| **基础形态**（base）| **1315** | `PETBASE_CONF` |
| **具体实例**（conf）| **7423** | `PET_CONF` |
| **可骑乘** | **804** | `ALL_RIDE_PET` |
| **形态变体种类** | **100** | `PETBASE_CONF.form` |

三张表的关系：

```
PETBASE_CONF   1315 行   精灵的「基础形态」（一个 base_id = 一个形态）
PET_CONF       7423 行   具体实例（同一 base 可有多个 conf，如活动/异色/等级）
ALL_RIDE_PET    804 行   可骑乘的 base（含坐骑技能配置）
```

一个名字可以有多个 base（不同形态），一个 base 可以有多个 conf（不同个体）。

---

## 二、能力分类（可骑乘的 804 只）

| 能力 | 数量 | 判据 |
|---|---|---|
| **冲刺** `dash` | **142** | 曲线路径含 `dash` |
| **飞行** `fly` | 79 | `fly_up_speed_N` / `ride_gliding` |
| **地面起飞** `takeoff` | 26 | `fly_up_speed_ground` |
| **悬停** `hover` | 18 | `fly_up_speed`（无后缀，最高消耗）|
| 被动 `passive` | 505 | 无曲线无飞行路径 |
| 其他 `other` | 120 | 有参数但非上述 |

> 一只精灵可以有多个能力，所以合计 > 804。

### 2.1 冲刺细分（按曲线）

| 曲线前缀 | 含义 | 优先级 |
|---|---|---|
| `ride_dash2_*` | 二级冲刺 | **最快** |
| `ride_dash_*` | 普通冲刺 | 快 |
| `powerdash_*` | 蓄力冲刺 | 需蓄力，最短 |

---

## 三、形态变体（100 种）

`PETBASE_CONF.form` 字段。常见值：

| form | 数量 |
|---|---|
| `None`（无特殊形态）| 964 |
| 首领形态 | 89 |
| 本来的样子 | 32 |
| 草系徽章-首领形态 | 22 |
| 领地试炼用 | 10 |
| 悲鸣的样子 | 9 |
| 陪伴阿布的样子 | 9 |
| 草系徽章-BOSS专属精灵 | 9 |
| 白子 / 黑子 | 各 5 |
| 枯水期的样子 / 草地附近的样子 / 球球尾巴的样子 | 各 4 |
| 海神球形态 / 崖间地的样子 / 春夏秋冬的样子 / 火山附近的样子 / 沙地附近的样子 | 各 3 |

完整 100 种见 `navdata/pets_all.json` 的 `form_dist`。

### 3.1 形态影响技能吗？会

**火神双形态是最好的例子**：

| 形态 | base_id | active_skill_list | 效果 |
|---|---|---|---|
| 火神 | 3006 | `[140002, 70001]` | 二段跳 |
| 火神（陪伴阿布的样子）| 3899 | `[60105, 70001]` | **冲刺** |

所以查技能必须用 **base_id**，不能用名字。

---

## 四、移动方式（move_type）

| move_type | 数量 |
|---|---|
| 步行 | 557 |
| 地面 | 335 |
| `None` | 250 |
| 浮游 | 173 |

**注意**：`move_type` 是**移动方式**，不是可骑乘能力。
浮游的精灵也可能可骑乘。

---

## 五、生成逻辑

```python
# 1. 遍历全部 PETBASE_CONF（1315 个基础形态）
for base in PETBASE_CONF:
    bid = base["id"]

    # 2. 查是否可骑乘
    ride = ALL_RIDE_PET.get(bid)

    # 3. 展开坐骑技能
    for sid in ride["active_skill_list"]:
        m = RIDE_BASIC_MOVEMENT[sid]
        curve  = m.move_param_3   # 曲线资源路径
        flyp   = m.move_param_6   # 飞行路径
        cost   = m.vitality_cost  # 体力消耗
        kind   = classify(curve, flyp)

    # 4. 挂上所有具体实例
    confs = PET_CONF.filter(base_id == bid)
```

### 5.1 分类规则

```python
blob = (curve + " " + fly_path).lower()

if "dash" in blob:                                    -> dash（冲刺）
elif fly_path == "fly_up_speed":                      -> hover（悬停）
elif fly_path == "fly_up_speed_ground":               -> takeoff（地面起飞）
elif "flyup" in blob or "gliding" in blob:            -> fly（飞行）
elif "swim" in blob:                                  -> swim（游泳）
elif "acc" in blob:                                   -> accel（加速曲线）
elif blob 为空:                                        -> passive（被动）
else:                                                 -> other
```

### 5.2 为什么这样分 `hover` 和 `takeoff`

`type=4` 的飞行技能按 `move_param_6` 分三类：

| skill | fly_path | 体力 | 语义 |
|---|---|---|---|
| 50001 | `fly_up_speed` | **300** | 空中悬停（最高消耗）|
| 50002 | `fly_up_speed_2` | 263 | 飞行二档 |
| 50003 | `fly_up_speed_3` | 215 | 飞行三档 |
| 50004 | `fly_up_speed_4` | 200 | 飞行四档 |
| 50005 | `fly_up_speed_5` | 150 | 飞行五档 |
| 50006 | `fly_up_speed_6` | 125 | 飞行六档 |
| **50007** | **`fly_up_speed_ground`** | 150 | **地面起飞** |
| 50008/9 | `fly_up_speed_tutorial*` | 125 | 教学用 |

**冥古龙 `[50007, 50001]` = 地面起飞 + 空中悬停**，与用户实测完全一致：

> 「名古龙右键是飞行，向上飞行一段距离」

右键走 `IA_PetRiddingSkillStart_OnPet`，触发的是列表里的技能；
LShift 触发的是另一个，所以效果不同。

---

## 六、数据文件

`navdata/pets_all.json`：

```json
{
  "generated": "2026-12-09",
  "total_base": 1315,
  "total_conf": 7423,
  "rideable": 804,
  "has_dash": 142,
  "has_hover": 18,
  "has_takeoff": 26,
  "has_fly": 97,
  "forms": 100,
  "kind_dist": {...},
  "pets": [
    {
      "base_id": 3626,
      "name": "冥古龙",
      "form": null,
      "move_type": "步行",
      "rideable": true,
      "kinds": ["hover", "takeoff"],
      "has_dash": false,
      "has_hover": true,
      "has_takeoff": true,
      "active_skill_list": [50007, 50001],
      "skills": [
        {"id": 50007, "kind": "takeoff", "start_cost": 150, ...},
        {"id": 50001, "kind": "hover",   "start_cost": 300, ...}
      ],
      "pet_conf_ids": [2401234, ...],
      "conf_count": 3
    }
  ]
}
```

---

## 七、用法

### 7.1 巡检自动选坐骑

```python
import json
pets = json.load(open("navdata/pets_all.json"))["pets"]

# 只从已拥有的里选，且要有冲刺
owned = {3006, 3899, 3011, 3071}
cands = [p for p in pets if p["base_id"] in owned and p["has_dash"]]
# 按曲线优先级排序：ride_dash2 > ride_dash > powerdash
```

### 7.2 查某个形态的技能

```python
# 必须用 base_id，不能用名字（同名的不同形态技能可能不同）
p = next(x for x in pets if x["base_id"] == 3006)   # 火神 = 二段跳
p = next(x for x in pets if x["base_id"] == 3899)   # 火神(阿布) = 冲刺
```

---

## 八、与 RIDE_SKILLS.md 的关系

| 文档 | 范围 |
|---|---|
| `RIDE_SKILLS.md` | 只讲**冲刺**判据的推导过程与失败教训 |
| **本文** | **全量 1315 形态的完整映射**（含冲刺/飞行/悬停/被动） |

`RIDE_SKILLS.md` 里的 142 只冲刺与本文一致。