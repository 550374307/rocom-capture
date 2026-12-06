# 球种射程与飞行轨迹

> 目的：自动捕捉选球与瞄准时，必须知道每种球的射程和弹道，否则「瞄准了也丢不中」。
> 数据来源（按可信度排序）：
> 1. **实测 fly_distance**：0x0202 END_THROW_REQ 的 field 7，已落库 throw_log.fly_distance（2026-12-06 起）
> 2. **EndThrowPos**：0x0202 的 field 6，球的落点世界坐标，已落库 end_x/end_y/end_z
> 3. **客户端配置**：SCENE_ABILITY_THROW_CONF.yaml（pitch/yaw 限制）+ THROW_FUNC_CONF.yaml（球种轨迹函数）
>    —— 在 pak 里，需 repak 解包（pakchunk0-WindowsNoEditor.pak 及其 _P 分片）

## 球种清单（bag_items.json 已解析）

| id | 名字 | 备注 |
|---|---|---|
| 100003 | 高级咕噜球 | 常用，历史 2604 发 |
| 100274 | 调温球 | 118 发 |
| 100984 | 拼图球 | 33 发 |
| 100272 | 网兜球 | 3 发（捕网类？待实测确认） |

## 用户提供的经验（待实测验证）

- **捕网球、补光球**：近乎直线飞行，「只要世界加载出来了就能捕捉到」——意味着射程不受抛物线衰减限制，
  但受「目标是否在 AOI/加载范围内」约束。
- **普通球（咕噜球类）**：抛物线弹道，射程内命中率随距离衰减。

## 弹道分类（从 BP 目录逆向）

解包目录 `ScriptC/NewRoco/Modules/Core/Scene/Ability/ThrowBall/`：

| BP | 猜测对应 |
|---|---|
| BP_AimThrowBall | 瞄准球（直线/准星） |
| BP_FastThrowBall | 快速球（低抛物线） |
| BP_HeavyThrowBall? | 重球（HeavyThrowAngle 参数） |
| BP_GlidingThrowBall | 滑翔球 |
| BP_DandelionThrowBall | 蒲公英球（飘落） |
| BP_LanNiaoThrThrowBall | 岚鸟骑乘球 |
| BP_RideThrowBall | 骑乘通用 |
| BP_RecycleThrowBall | 回收球 |
| BP_ThrowBallBase | 基类（maxSpeedCurve/FastThrowAngleOffset/AimThrowSpeedOffset/HeavyThrowAngle） |

## 关键参数（BP_ThrowBallBase）

```
maxSpeedCurve          最大速度曲线
FastThrowAngleOffset   快速球角度偏移
AimThrowSpeedOffset    瞄准球速度偏移
HeavyThrowAngle        重球投掷角
ShowPreThrowTrajectory 显示预投掷轨迹（客户端有预判线！）
```

## 枚举（internal/pb/xls_enum.pb.go）

```
SceneThrowAbilityType: 1=STAT_NORMAL 2=RIDE_WOLF 3=RIDE_LANNIAO 4=RIDE_BALLON
ThrowFunction:        0=TF_NONE 1=TF_PET_BALL
ThrowTarget:          0=NONE 1=WILD_PET 2=MY_PET 3=ENEMY_PET 4=NPC
ThrowWorkType:        0=TOUCH 1=INTERACT_AREA
```

## 实测飞距（fly_distance 落库数据）

### 高级咕噜球 (100003)

| 时间 | 飞距 cm | 落点 | 备注 |
|---|---|---|---|
| 16:54 | 912 | (436721,706047,114) | |
| 16:58 | 79 | (0,0,0) | 贴脸/刚出手 |
| 17:03 | 1352 | (425601,696270,340) | |
| 17:05 | 3550 | (427367,693414,1065) | **捕获护主犬** |

**结论：高级咕噜球射程 ≥ 35.5 米**（35.5m 仍能捕获）。
此前「射程约 30 米」的估计错误，实际更远。

### 其他球种

| 球种 | 飞距样本 | 备注 |
|---|---|---|
| 国王球 (100255) | 912 | 单发 |
| 宝匣棱镜球 (100293) | 79 | 单发 |
| 拼图球 (100984) | 79 | 单发 |

### 采集说明

- 空投（无锁定目标）时客户端不填 fly_distance/落点，都是 0
- 只有朝野怪丢（有锁定）才记录，测射程必须朝目标丢
- 数据落库字段：throw_log.fly_distance / end_x / end_y / end_z

## 捕获瞬间相机状态（回放解析）

从 handhold.dump 提取 0x0133 的 ctrl_rot(field 15)，可还原任意投掷时刻的相机朝向。
工具: cmd/camx（解析 dump 中指定时间窗口的 camYaw/camPitch）。

### 调温球捕获(17:06:29 那发, 飞距 5557cm)

球出手瞬间相机状态:

| 参数 | 值 |
|---|---|
| camYaw | ~167.6 度 |
| camPitch | ~342.1 度 (俯视约 -18 度) |

过程: 左转瞄准(177→166) → 右转过冲(→227) → 回修(→167.6 稳定3帧) → 丢球 → 抬头看轨迹(pitch 342→26.8)

**结论: 真人瞄准也有过冲回修, 最终锁定误差约 ±2 度。我们的闭环瞄准策略与真人行为一致。**

## 弹道物理公式（源码逆向，2026-12-06）

**来源**: BP_NPCItemBase_C.lua（球实体）+ BALL_ACT.json（配置表，已在仓库 D:/Portable/rkc_ctl/BALL_ACT.json）

### 抛体运动参数（UE ProjectileMovementComponent）

```lua
-- 出手初速: Strength(3600cm/s 常规球) 经 maxSpeedCurve 修正
-- 重力: ProjectileGravityScale = Gravity / 1000
--   常规球 Gravity=1400 → scale=1.4 倍 UE 默认重力(980)
-- 弹跳: Bounciness = projectile_bounciness ± disturb(±0.05 随机扰动)
-- 摩擦: Friction = projectile_friction ± disturb
-- 拟人扰动: TrailDisturb=true, 每发球弹跳/摩擦有 ±0.05 随机扰动 ——
--   所以同一角度重复丢, 落点有小偏差, 是游戏自带的(非 RNG 恶意)
```

### 球种差异（BALL_ACT 30 条全量）

| 参数 | 说明 | 典型值 |
|---|---|---|
| Strength | 出手初速 cm/s | 3600（普通）；**263好战球=4400、285捕光球=4400（最快）**；261=800（最慢,重力仅300!） |
| Gravity | 重力 cm/s² | 1400 常规；**261=300（漂浮球）**；283淘沙球=1600 |
| projectile_bounciness | 弹跳恢复系数 | **0.2 常规**；287绝缘球=0.8(超弹)；275/290=0.6；**984拼图球=0.4** |
| projectile_friction | 落地摩擦 | 全部 0.6 |
| beyond_fly_distance | 超程奖励距离 | 1500 常规；**272网兜球=2500** |
| ball_raise_angle | 抬角补偿(度) | 3.5 常规；261/283=8.0 |

### 拼图球(100984)弹跳参数（用户实测弹跳捕捉的那发）

```
Strength=3800(比常规快200) Bounciness=0.4(常规2倍) Friction=0.6 Gravity=1400
首次落地反弹速度 = 入地速度 × 0.4(±0.05扰动)
```

### 射程推断（抛物线射程公式 R = v²·sin(2θ)/g）

```
普通球: v=3600, g=1400 → 理论最大射程(45度) = 3600²/1400 ≈ 92.5m
  实测 35.5m(高级球, 低角度) 吻合 —— 非满力出手, Strength 被 maxSpeedCurve 衰减
好战球: v=4400 → 理论 ≈ 138m
捕光球: v=4400, beyond_fly=2000 → 更远
漂浮球(261): v=800, g=300 → 理论 ≈ 21m 但滞空极久(可越过障碍)
网兜球(272): beyond_fly=2500 → 超程奖励最大
```

### 有效捕捉半径（NPC_GLOBAL_CONFIG）

```
air_overlap_range_expansion: 750cm(带宠时的 ActionArea)
ball_land_effectiveradius / ball_sky_effectiveradius / ball_water_effectiveradius: 分地形
```

## 弹道计算器与校准说明（2026-12-06）

工具: `D:/Portable/rkc_ctl/ballistics.py`（本地）+ `BALL_ACT.json` 同目录。

```bash
python ballistics.py                            # 30 球种参数表
python ballistics.py --ball 100984 --dist 8000  # 反解俯仰角
python ballistics.py --ball 100984 --angle 20   # 正算落点(含弹跳模拟)
```

**已知偏差（重要）**: 用裸模型(俯仰角=camPitch, v=Strength)算出的射程与实测 fly_distance 差 5-10 倍。
原因: 客户端出手方向 ≠ 相机朝向 —— 有 AutoAimNPC 锁定 + ball_raise_angle(3.5°) 抬角补偿 +
maxSpeedCurve 速度衰减。**裸模型只能做相对比较(球种间射程比), 精确落点需实测校准。**

校准方法: throw_log 已有 cam_yaw/cam_pitch + fly_distance 落库, 每发球一组数据点。
拟合 `v_scale`(速度衰减) 与 `angle_offset`(出手角-相机角) 两个参数即可让模型对齐实测。

## 批量丢球的 fly_distance 陷阱（2026-12-06 实测）

**现象**: 长按 RT 连丢 132 发（gap 300-380ms），只有 3 发有 fly_distance。

**原因**: 客户端把同一 ThrowBuff 会话内的快速连丢算作连续投掷，0x0202 只在
**球真正落地或超时回收**时上报一次。朝天空/远处丢的球会飞很久或直接超时回收，
客户端的 fly_distance 只在「球停止(落地/被挡)」那一刻计算 —— 球飞出地图边界或
落地太晚都拿不到值。

**校准数据采集的正确姿势**:
1. 单发慢丢（间隔 >2s），每发瞄准一个明确的地面点
2. 角度从 -50° 到 +40° 每隔 5-10° 采一组
3. 同时打开 dump（ROCOM_DUMP_OPS=0x0202）拿原始包做交叉验证

### 已采到的 3 个数据点（高级咕噜球 100003）

| pitch(度) | fly(cm) | hit | 备注 |
|---|---|---|---|
| -8.9 | 2772 | 0 | 空投落地 |
| -2.3 | 1768 | 1 | 命中目标 |
| -36.3 | 2823 | 1 | 大俯视命中 |

**初步结论**: -2.3°(近平视)只有 17.7m，-36.3° 大俯视反而 28.2m —— 说明
**pitch 不是唯一变量**，AutoAim 锁定目标时客户端会自动修正出手弹道，
fly_distance 反映的是「球到锁定目标的实际飞行弧长」而非相机指向的抛物线射程。
裸物理模型只适合空投（无锁定）情形。

## 瞄准模式 pitch 行为实测（2026-12-06 自动操控发现）

**核心发现: 瞄准状态(WPST_AIMTHROWING)下 pitch 由游戏自动控制, 玩家无法自由设定。**

实测现象：
1. 非瞄准静止时 pitch 锁死(±89.9 极值/任意值都不响应 ry)
2. 进入瞄准后 ry 可以短暂移动 pitch(2.6 度/100ms 或一次 800ms 冲 112 度),
   **但松开 ry 后视角立即自动回弹到 +83~+89.9 的弹道瞄准姿态**
3. 自动回弹目标角随情况变化(+74.8/+83.2/+89.9 都出现过) —— 是客户端按
   锁定目标距离自动计算的弹道俯仰角(对应 BALL_ACT 的 ball_raise_angle 补偿)

**设计含义**: 游戏的「瞄准-丢球」本质是**自动弹道解算**: 玩家只负责 yaw 对准 +
扣扳机, pitch 由客户端按锁定目标距离自动算好。这解释了:
- fly_distance 反映「到锁定目标的弧长」而非相机抛物线射程
- AutoAimNPC 存在于 ThrowInfo(0x0200 带锁定目标)
- 3 个实测点里 pitch 与 fly 无单调关系

**对自动捕捉的意义**: 不需要精确 pitch 控制 —— 只要 yaw 对准 + 目标在
捕捉半径内(ball_land/sky/water_effectiveradius), 客户端自己解算弹道命中。
落点精度问题只在「无锁定空投」时存在。

## 待办

- [ ] 用 repak（Rust 工具）解包 pak 拿 SCENE_ABILITY_THROW_CONF.yaml / THROW_FUNC_CONF.yaml 的明文
- [ ] 实测各球种 fly_distance 分布（等投掷数据积累）
- [ ] 捕网球/补光球射程极限实测
