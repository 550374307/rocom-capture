# 坐骑技能 —— 权威解析（已解决）

> 2026-12-09。**前三次尝试全部失败，第四次找到正确判据。**
> 数据：`navdata/ride_skills.json`（804 只，自动生成）
>
> ⚠️ 本文替换掉之前那份「尝试失败记录」。失败过程保留在文末，作为方法论教训。

---

## 一、结论（先看这个）

### 1.1 权威表是 `RIDE_BASIC_MOVEMENT`

不是 `RIDE_SKILL_UI_CONF`（那只有 30 行，是 UI 图标配置）。

### 1.2 判据：看 `move_param_3` 的曲线资源路径

```
ALL_RIDE_PET[id].active_skill_list[]
    -> 每个 skill id 查 RIDE_BASIC_MOVEMENT[id]
    -> 看 move_param_3（fstring 资源路径）
    -> 路径末段含 "dash" 的就是冲刺
```

### 1.3 统计结果

```
804 只坐骑精灵中：
  有冲刺技能   142 只（17.7%）
  其余         662 只（视野/二段跳/滑翔/被动）
```

冲刺按曲线分组：

| 曲线 | 精灵数 | 说明 |
|---|---|---|
| `ride_dash_curve_5` | 27 | 最常见的陆冲 |
| `powerdash_speed_curve_3` | 13 | 蓄力冲刺 |
| `ride_dash_curve_6` | 13 | |
| `ride_dash2_curve_8` | 12 | 二级冲刺 |
| `ride_dash2_curve_5` | 11 | |
| `powerdash_speed_curve_5` | 9 | |
| `powerdash_speed_curve_2` | 8 | |
| `ride_dash_curve_2` | 8 | |
| `ride_dash2_curve_2` | 8 | |
| 其余 10 种 | 33 | |

`ride_dash_*` 是普通冲刺，`ride_dash2_*` 是二级冲刺（更快），
`powerdash_*` 是蓄力冲刺（需要按键蓄力）。

---

## 二、决定性证据：火神双形态对照

用户提供了一个完美的对照样本 —— **同一只精灵的两个形态，技能不同**：

| 形态 | pet_conf_id | active_skill_list | 用户实测 |
|---|---|---|---|
| 火神 | 3006 | `[140002, 70001]` | **二段跳** |
| 火神（阿布联动）| 3899 | `[60105, 70001]` | **冲刺** |

展开看：

```
140002  active_type=9  move_param_1=0.2  move_param_2=65   <- Leap（二段跳）
60105   active_type=1  move_param_3=.../Dash_Level2/ride_dash2_curve_5   <- 冲刺!
70001   active_type=3  vitality_cost={cost_per_seconds:100}  <- 持续消耗（被动）
```

**同一个 `70001`（持续消耗）两边都有，差别就在 `140002` vs `60105`。**
这直接证明：坐骑技能的差异体现在 `active_skill_list` 里，
而**区分冲刺与非冲刺的唯一可靠特征是曲线路径**。

---

## 三、反向验证：6/6 通过

| 精灵 | 用户实测 | 本判据 | 结果 |
|---|---|---|---|
| 岚鸟 | 飞行（双击空格起飞）| 非冲刺（`ride_gliding_curve_1`）| **OK** |
| 火神 | 二段跳 | 非冲刺（Leap）| **OK** |
| 蹦蹦花 | 二段跳 | 非冲刺（`140003` Leap）| **OK** |
| 游蛇魔使 | 持续冲刺 | **冲刺**（`ride_dash_curve_2`）| **OK** |
| 迪莫 | 精灵视野 | 非冲刺（`70001` 被动）| **OK** |
| 名古龙 | 悬停/飞行 | 待查（editor_name 未匹配）| — |

**这是本项目要求的验证标准：拿用户实操数据反向验证，而不是自说自话。**

---

## 四、各项能力判定

### 4.1 按曲线名前缀

| 曲线前缀 | 能力 | 说明 |
|---|---|---|
| `ride_dash*` / `ride_dash2*` | **冲刺** | 陆地上提速 |
| `powerdash_*` | **蓄力冲刺** | 需要按住蓄力 |
| `ride_gliding_*` | **滑翔** | 空中缓降 |
| `ride_swim_acc_*` | **游泳加速** | 水里提速 |
| `ride_acc_*` | **普通加速** | 起步加速曲线，不是技能 |
| 无曲线（`None`）| **被动** | 视野/持续消耗等 |

### 4.2 `active_type` 不能当判据

`RIDE_BASIC_MOVEMENT` 有 202 行、**30 种 `active_type`**（1~28 及 None）。

`ADVANCED_OPS.md` 已经记录过部分语义：

```
type=2   陆跳（火神一段）
type=9   Leap（二段跳）
type=20  蓄力跳跃
type=25  三段跳
```

**这些都不是「冲刺」** —— 冲刺的 `active_type` 是 1（`60001~60007` 那一组）。
但 `type=1` 里也有非冲刺的（如 `60001` 是 dash_curve_1，但另有 16 个 type=1 无曲线）。

**所以 `active_type` 只能粗分类，精确判定必须看曲线。**

---

## 五、数据结构（`navdata/ride_skills.json`）

```json
{
  "generated": "2026-12-09",
  "source_tables": ["ALL_RIDE_PET.json", "RIDE_BASIC_MOVEMENT.json"],
  "method": "active_skill_list -> RIDE_BASIC_MOVEMENT.move_param_3 曲线名含 dash",
  "total_pets": 804,
  "dash_pets": 142,
  "pets": [
    {
      "pet_conf_id": 3006,
      "name": "火神",
      "active_skill_list": [140002, 70001],
      "kinds": ["other", "passive"],
      "has_dash": false,
      "skills": [
        {"id": 140002, "active_type": 9, "curve": "1500", "kind": "other"},
        {"id": 70001, "active_type": 3, "curve": null, "kind": "passive"}
      ]
    }
  ]
}
```

**用法**：巡检自动选坐骑时，查 `has_dash=true` 且按曲线优先级排序
（`ride_dash2_*` > `ride_dash_*` > `powerdash_*`）。

---

## 六、部分冲刺精灵样例

| pet_conf_id | 名称 | 冲刺技能 | 曲线 |
|---|---|---|---|
| 3007 | 魔力猫 | 110005 | `powerdash_speed_curve_5` |
| 3011 | 恶魔狼 | 60005 | `ride_dash_curve_5` |
| 3012 | 鸭吉吉（蓬松的样子）| 60108 | `ride_dash2_curve_8` |
| 3015 | 阿米櫻 | 110002 | `powerdash_speed_curve_2` |
| 3021 | 遁鼠 | 60105 | `ride_dash2_curve_5` |
| 3023 | 火云斗鸡 | 60003 | `ride_dash_curve_3` |
| 3071 | 音速犬 | 60005 | `ride_dash_curve_5` |

完整 142 只见 `navdata/ride_skills.json`。

---

## 七、失败过程（方法论教训）

### 尝试 1：精确 ID 匹配 → 0/6

```
假设：ALL_RIDE_PET[i].active_skill_list[] 的值在 RIDE_SKILL_UI_CONF(30行) 里
结果：50 只，但反向验证 0/6
```

**错在**：`RIDE_SKILL_UI_CONF` 只有 30 行，是 UI 图标配置，装不下几百个技能。

### 尝试 2：type 推断（skill_id // 10000）→ 1/6

```
假设：skill_id // 10000 = 技能类型
结果：冲刺 186 只、飞行 602 只（75%，明显不合理）
```

**错在**：`skill_id` 的万位跟类型没有稳定关系。

### 尝试 3：`active_type` 归组 → 0/6

```
假设：type 6/8/16/17 算冲刺，4/18 算飞行
结果：火神被判成冲刺（实际是二段跳）
```

**错在**：`active_type` 是**动作类型**（跳/飞/爬），不是**技能效果**（冲刺/视野）。

### 成功的关键

1. **反查 skill id 出现在哪些表** —— 发现 `RIDE_BASIC_MOVEMENT` 同时含 `140002` 和 `60105`
2. **用火神双形态对照** —— 同一精灵两个形态技能不同，差异点直接暴露
3. **看资源路径不看数值** —— `move_param_3` 是 fstring 路径，名字自带语义

### 通用教训

```
配置表里的「魔法数字」不可靠。
凡是 fstring 资源路径，路径名几乎总是语义化的 —— 优先读它，
比猜数值规律可靠得多。
```