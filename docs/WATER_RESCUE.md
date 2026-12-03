# 落水自救与坐骑选择

> 2026-12-04，用户指正后重写。
> 用户原话：「落水了不尝试看看出战队列是否有可乘骑的游泳精灵吗，怎么会手动游泳呢；
> 或者也可以打开地图传送到最近的传送点」

---

## 一、正确的落水处理优先级

```
1) 队伍里有会游泳的坐骑  -> 先骑上
     游泳耗体力 17/s，手动游更慢更费；骑乘还能加速
2) 骑不上（前 2 次失败）  -> 打开地图传送到最近传送点
     彻底脱离水域，比游过去快得多
3) 都不行               -> 朝最近陆地游（保底）
```

对应代码：`navigator._handle_critical` 的 `in_water` 分支。
新增两种 Action：`mount` / `teleport`，由 `nav_run.exec_action` 执行。

---

## 二、三个必须知道的坑

### 坑 1：`moveMode=4` 才是游泳

`ProtoEnum.SceneRideAllType.SRAT_SWIM = 4`。

但 `safety.check_water_here` 和 `terrain.observe` 原来都只认 `11/12/13`
（那是另一套枚举 `SceneMoveType` 的 SWIM）。

**后果**：人在水里，检查却返回「无风险」，`terrain` 也不记录水位。

**修正**：两处都改成 `if mm in (4, 11, 12, 13)`。

### 坑 2：`MountPicker` 必须传 `ability_path`

```python
# 错：self.ability = {} 空字典，所有精灵判 unknown，pick 永远 None
mp = MountPicker()

# 对
mp = MountPicker(ability_path=os.path.join(DATA, "ride_ability.json"))
```

### 坑 3：路径里的 `\r` 是回车符

```python
DATA + "\ride_ability.json"    # \r 是 CR，路径错误
os.path.join(DATA, "ride_ability.json")   # 正确
```

Windows 路径拼接一律用 `os.path.join`，不要手写反斜杠。

### 附：`set_team_pets` 而不是 `set_team`

`/api/teams` 的 `slots` 是**宠物 gid**，而坐骑能力表的键是 **petbase id（baseConfId）**。

```python
# 错：gid 当 base 用，全部查不到
mp.set_team(slots)

# 对：传完整宠物列表，让它自己按 baseConfId 查表
mp.set_team_pets(team_pets)
```

---

## 三、坐骑能力表（ride_ability.json）

来源：`PETBASE_CONF.move_type` + `can_swim` + `ALL_RIDE_PET.not_use_for_ride`

| 字段 | 含义 |
|---|---|
| `n` | 名称 |
| `mt` | 移动类型（步行/地面/浮游） |
| `swim` | 是否会游泳（`can_swim=1`） |
| `ride` | 可骑乘类型列表（1=陆地跑, 4=游泳, 6=飞行） |
| `noRide` | 不可骑乘 |

**可骑乘的判据**（三条同时满足，见 RIDE_FORM.md）：
1. `not_use_for_ride` 不存在
2. **有 `ride_throw_camera_offset_x` 字段**（关键：骑乘相机偏移）
3. `move_type` 已知

修正后：可骑乘 465 只（不是 804），游泳 83 只，飞行 72 只。

---

## 四、MountPicker 接口

```python
mp = MountPicker(ability_path=...)
mp.set_team_pets(pets)          # 传完整宠物列表

mp.team_detail()                # 队伍明细（含 swim/ride/types）
mp.coverage()                   # 能力覆盖（缺什么一目了然）
mp.pick(ride_type)              # 按类型选（专用型优先）
mp.pick_for_env(in_water=True)  # 按环境选 -> (pet, ride_type)
mp.best_fly()                   # 最好的飞行坐骑
```

---

## 五、实测验证（Nightfall 队伍）

```
魔力猫  swim=False ride=True types=['陆地跑']
迪莫    swim=False ride=True types=['陆地跑']
火神    swim=True  ride=True types=['陆地跑', '游泳']   ← 唯一游泳坐骑
仪使者  swim=False ride=True types=['陆地跑']
音速犬  swim=False ride=True types=['陆地跑']

coverage: ground=5, swim=1, fly=0, missing=['飞行']
落水时选出: 火神 (type=4 游泳) ✓
```

---

## 六、未完成：怎么真正骑上去

`PREVENT_FALL.md` 已记录为待办：
> 骑上飞行精灵的前置操作未实现 —— 连跳起飞前必须先骑上，
> 这需要呼出精灵面板 + 选精灵。

**实测无效**：大世界按 `y`（WeGame North -> R，文档标注为乘骑键），`moveMode` 不变（仍 1）。

**下一步要试**：
1. 长按 `y`（部分游戏是长按呼出坐骑轮盘）
2. `lthumb`（L3 -> G）看是否呼出精灵面板
3. 打开背包（`start` 长按 -> Tab？）选精灵后骑乘
4. 用场景识别确认「精灵面板」是否弹出，再决定后续按键
