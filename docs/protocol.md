# 协议说明:游戏消息

游戏客户端通过 TCP 连接远端服务器 **8195** 端口,使用腾讯 tsf4g 框架的 GCP 模式通信。
字节层(GCP 包头布局、会话密钥与 AES 解密、应用层 internal header、TCP 重组)是 rocom-parse 的
`gcp`/`capture` 包实现,记录在其 docs/protocol.md;本文只记录本项目解析的**游戏消息**,
opcode 名称对应 `ZoneSvrCmd` 枚举(rocom-parse `pcapdump` 可按名称转储)。

## 1. 宠物列表消息

- 客户端打开宠物仓库时发 `ZONE_GET_PET_INFO_BY_PAGE_REQ(0x1345)`；
- 服务器分页回 `ZONE_GET_PET_INFO_BY_PAGE_RSP(0x1346)`，每页约 40KB(常跨多 TCP 段)；
- RSP body 是 `ZoneGetPetInfoByPageRsp`：`total_page=2`、`req_page=3`、
  `pet_info=4`(`PetDataInfoList`，含 `repeated PetData`)、`page_num=5`。

本项目只手动取 field 4 再 `proto.Unmarshal` 成 `PetDataInfoList`，无需编译庞大的 zonesvr 消息。
解析细节见 [parsing.md](parsing.md)。

## 2. 实时位置与场景消息(`internal/scene`,实时地图页)

只跟踪**登录账号自己**的位置(不解析其他玩家/AOI)。字段语义经当前版客户端 Scene luac 坐实、
真实 pcap 验证。

| opcode | 方向 | 消息 | 用途 |
| --- | --- | --- | --- |
| `0x0133` | c2s | `ZONE_SCENE_MOVE_REQ` | 自己移动:`to_pos`(2)、`speed`(4)、`to_rot`(3)、`move_mode`(6)、`stop_move`(8)、`move_seg_list`(12)、`scene_cfg_id`(17) |
| `0x0152` | s2c | `ZONE_ENTER_SCENE_RSP` | 进入场景:`scene_cfg_id`(2)、`scene_res_cfg_id`(3) |
| `0x015c` | s2c | `ZONE_SCENE_TELEPORT_NOTIFY` | 传送:`to_scene_cfg_id`(11)、`to_scene_res_cfg_id`(12)、**落点 `to_pt`(14,`Point{pos,dir}`)**、`home_room_level`(31) |
| `0x0414` | s2c | `ZONE_SCENE_PLAY_ACTS_NOTIFY` | 动作集合 `acts`(1);其中 `enterted_catcher`(61)/`left_catcher`(62)= 区域进/出:`{actor_id, area_id, area_func_conf_id}` |
| `0x1838` | c2s | `ZONE_SCENE_CLIENT_CAVE_STATE_REQ` | 洞穴层:`cave_name`(1,string)+ `pos`(2);**只在传送进流送洞穴时才发,不可靠,未用** |
| `0x1505` | s2c | `ZONE_SCENE_CLIENT_CAVE_STATE_NOTIFY` | 同上(服务器侧下发) |

- **坐标**:`Position{x,y,z}` = UE 世界坐标,1 单位 = 1 厘米,取整。玩家 `to_pos.z` 是**脚底**高度
  (角色中心 +85);`to_rot`/`Point.dir` **不是坐标是旋转**(`FRotator×10`=0.1 度,x=Roll/y=Pitch/z=Yaw)。
- **移动包是事件驱动的,不是定频**(pcap 实测):**操作有变化**(改方向/变速)时约 **0.1s** 一包
  (0.08–0.16s,≈8 次/秒);**输入不变**时退化成 **2.5–3s** 一次心跳(实测密集落在 2.4–3.06s);
  停下补一个 `stop_move=true`(常连发 2–3 条同坐标)。故**收到才画会一顿一顿跳**(心跳期定住数秒)。
  地面与飞行同理——飞行时快速打方向同样是 0.1s 一包(实测绕圈 226 个包,间隔中位 0.108s)。
- **`speed`(field 4)是速度向量**(厘米/秒,跑动约 |v|≈416),客户端据此给其他玩家做平滑。本项目同法:
  后端把它按同一投影换算成「归一化底图坐标/秒」随位置一起推给前端,前端在两包之间逐帧外推
  `pos + speed×Δt`(航位推算)。pcap 回放验证:用上一包外推到下一包实际位置,误差中位 **3cm**
  (原地不动则 43cm),3s 的直线心跳段也仅几米。
- **心跳期里玩家可能其实在转弯**,轨迹全靠 `move_seg_list` 补报(这是实时地图平滑的关键):
  - 触发上报的是**操作变化**,不是位置变化。**推住摇杆让坐骑自行盘旋、或直线巡航**时输入不变,
    客户端就只发 2.5–3s 的心跳——**那几秒里哪怕转了 175°,中途一个包都没有**(实测飞行绕圈:
    两个心跳包之间 `to_rot` 差 175°/154°)。而快速连续打方向时,飞行同样是 0.1s 一包。
    所以「静默转弯最多晚一个心跳(~3s)才可见」是游戏的上报节奏决定的,与本项目链路无关。
  - **`move_seg_list`(field 12,`MoveSegmentInfo{pos, time_stamp}`)补报那段空窗的真实轨迹**:
    按约 0.3s 一个点回传(3s 心跳里通常 7–9 个点),末点时刻≈包时刻、位置≈`to_pos`(实测 `to_pos`
    略新 0.2–0.6 个采样步长,故后端把 `to_pos` 补作轨迹终点)。密集上报时它为空或只有一两个点
    (故以 `SegSpan` 而非「是否飞行」判断值不值得回放,见 [architecture.md](architecture.md) 7)。
  - `speed` 的方向是**机头朝向**(等于 `to_rot`),盘旋时与实际行进方向能差几十度。即便如此,
    **直线外推仍是空窗期各策略中最准的**(实测以补报轨迹为真值:直线巡航均值 247cm、静默转弯
    616cm;而阻尼外推 533/809、圆弧外推 484/660、定住不动 769/1052 都更差)。
- `move_mode`(field 6)= `SceneMoveType`:1/2/3 地面(骑乘地面跑仍算地面)、6-9 飞行
  (`SMT_FLY_UP/DOWN/GLIDING/STATIC`)、11-13 游泳、16-19 攀爬。**上报节奏与该模式无关**(同上)。
- **当前场景 res 必须从 0x0152/0x015c 跟踪**,不能只看移动包的 `scene_cfg_id`——一个 scene_cfg_id
  可对应多个 scene_res(103 → 10003 卡洛西亚 或 10018 魔法学院)。
- **传送落点 `to_pt` 要用起来**:传送通知一下发就带着目的地坐标/朝向,而客户端要过几秒(加载)才落地
  并开始发移动包(实测 3-5s)。据此可立刻把地图切到目的地;否则地图会停在原地干等,玩家落地后若站着
  不动更是一直不更新。实测(3 份 pcap)`to_pt` 与落地后首个移动包的坐标/朝向一致(误差几厘米)。
- 状态机:收 0x0152/0x015c 更新当前 scene_res(并清空区域集合);收 0x0133 取 `to_pos` 配当前
  scene_res 投影;收 0x0414 的区域进/出事件维护「玩家当前所在区域」,据其 `area_func_conf_id`
  选洞穴/楼层分层地图(见 map.md 2)。**区域进/出是服务器在玩家真正踩进/离开触发体(3D 体积)时
  才下发的,是选层的唯一权威依据**——按位置点做 2D 多边形判定会在洞穴正上方的地表误叠洞穴图。
- **重启恢复**:进入/传送只在切场景时下发,区域进/出也只在跨越触发体时下发,游戏中途都不重发,故
  当前 scene_res 与区域集合须像会话密钥一样落盘(`sessions.scene_res` / `sessions.areas`),
  抓包服务重启后从缓存预热;否则重启后虽能解密移动包,却因不知 res 而无法
  定位底图。另有兜底:res 未知时(中途开抓/无缓存)用移动包 `scene_cfg_id` 经 SCENE_CONF 取默认 res
  (`DB.DefaultSceneRes`,同 cfg 多 res 时取主行,子场景仍以缓存/通知的精确 res 为准)。


---

## 补充：移动包与状态包的完整字段（2026-12-06 实测）

### 0x0133 ZoneSceneMoveReq（c2s，移动上报）

**完整字段表**（来源 `all.pb` 偏移 1010134）：

```protobuf
message ZoneSceneMoveReq {
  uint64   time_stamp       = 1;   // 服务器时钟毫秒
  Position to_pos           = 2;   // 位置
  Position to_rot           = 3;   // 朝向（z=Yaw×10）
  Position speed            = 4;   // 速度向量 cm/s
  Position acceleration     = 5;   // 加速度
  int32    move_mode        = 6;   // SceneMoveType
  int32    custom_mode      = 7;   // 飞行子模式（8=正常滑翔，6=体力耗尽）
  bool     stop_move        = 8;   // 停止标志
  repeated MoveSegmentInfo move_seg_list = 12;
  uint64   platform_actor_id = 14;
  Position ctrl_rot         = 15;
  int32    scene_cfg_id     = 17;
  bool     ride_move        = 18;  // 乘骑标志（proto3: false 不写入）
  Point    mate_point       = 19;
  int32    mate_move_mode   = 20;  // 坐骑自身移动模式
}
```

**关键实测事实**：

- `ride_move` 是**事件驱动**：只在乘骑状态变化时上报，静止期间完全不发包
- 同一次操作会产生一对包（`true` + `false` 常在 5ms 内先后到达），单帧采样会误判
- 服务端用 **200ms 窗口**吸收这个成对间隔
- `custom_mode` 实测两个值：`8` 缓慢滑翔（z 中位 +40）、`6` 体力耗尽高速下坠（z 中位 -125，可到 -1407）

### 0x0159 ZoneSceneSyncPlayerStatusReq（c2s，玩家状态同步）

**opcode 数值**（来源 `Data/PB/ProtoCMD.lua` 明文）：

```lua
ZONE_SCENE_SYNC_PLAYER_STATUS_REQ = 345   -- 0x0159
ZONE_SCENE_SYNC_PLAYER_STATUS_RSP = 346   -- 0x015a
```

**实测结构**（56 包验证）：

```
f1 = time_stamp (uint64)     例: 1796491114130
f8 = repeated 子消息 {
       f1 = 状态实例号        例: 27, 26
       f2 = status            WorldPlayerStatusType
       f3 = op_code           WPST_OpCode
       f5 = 附加参数(bytes)
     }
```

**`WorldPlayerStatusType` 完整枚举**（27 个，来源 `ProtoEnum.luac` 偏移 516435）：

```
0  WPST_RIDING              乘骑
1  WPST_GLIDING             滑翔
2  WPST_SWIMMING            游泳
3  WPST_FALLING             下落
4  WPST_LANDING             落地中
5  WPST_LANDED              已落地
6  WPST_SLIDING             滑行
7  WPST_DASHING             冲刺
8  WPST_RIDE_DASHING        乘骑冲刺
9  WPST_GLIDING_ASCENDING   滑翔上升
10 WPST_BALLOON_ASCENDING   气球上升
11 WPST_AIMTHROWING         瞄准投掷
12 WPST_CROUCHING           蹲伏
13 WPST_BATTLE              战斗
14 WPST_LANNIAO_THR_ASCENDING
15 WPST_DEATH               死亡
16 WPST_DIESHA
17 WPST_DIESHA_DASHING
18 WPST_DIESHA_CLIMBING
19 WPST_GANZHI
20 WPST_UNRIDE              下坐骑
21 WPST_MAGIC               施法
22 WPST_CLIMB               攀爬
23 WPST_CLIMB_DASH          攀爬冲刺
24 WPST_EXPOSED
25 WPST_RIDEALL
26 WPST_RIDEALL_ABILITY
```

**`WPST_OpCode`**（增删式状态维护）：

```
0  NONE          1  OVERRIDE 覆盖   2  MAINTAIN 维持   3  BLOCK 阻断
4  ADD 进入      5  REMOVE 退出     6  RECOVER 恢复    7  REQUIRE 前置
8  REFRESH 刷新  9  SERVER_ADD     10 SERVER_REMOVE  11 SERVER_REFRESH
```

**注意**：`WPST_CLIMB` 在实测中**从未出现**（87 个状态包全是 LANDED/GLIDING_ASCENDING/SLIDING），
说明攀爬状态可能不走这个通道。当前服务端**未解析 0x0159**。

### 体力包（三路并存）

| opcode | 方向 | 类型 | 实测频率 |
|---|---|---|---|
| `0x035e` | c2s | 同步请求 | **323 次**（主力） |
| `0x035f` | s2c | 同步回应 | **323 次**（主力） |
| `0x142f` | s2c | 变化增量 | 50 次 |
| `0x1425` | c2s | 查询请求 | 5 次 |
| `0x1426` | s2c | 查询回应 | 5 次 |

**体力是请求驱动的**，不是持续推送。`0x035e/0x035f` 是主力通道（比例 65:1）。

### 战斗包

| opcode | 说明 | 实测次数 |
|---|---|---|
| `0x1316` | 战斗进入 | 2 |
| `0x131a` | 回合开始 | 3 |
| `0x132c` | 战斗结束 | 2 |

**PVP 战斗被服务端主动跳过**（`if scene.IsPVP(be.BattleMode) { cs.battle = nil; return }`），
所以 `inBattle` 在 PVP 中恒为 false 是设计行为，不是 bug。

### 其它已验证 opcode

| 常量 | opcode | 说明 |
|---|---|---|
| `OpHeartbeatReq` | `0x01a9` | 心跳请求 |
| `OpHeartbeatRsp` | `0x01aa` | 心跳回应 |
| `OpEnterSceneRsp` | `0x0152` | 进入场景 |
| `OpTeleportNotify` | `0x015c` | 传送通知 |
| `OpWorldMapTeleport` | `0x01d7` | 传送请求 |
| `OpWorldMapTeleportRsp` | `0x01d8` | 传送回应（`ret_info.ret_code`） |
| `OpWorldMapTeleportNpc` | `0x01d9` | 传送到 NPC |
| `OpWorldMapEntryIncr` | `0x01df` | 地图入口增量 |
| `OpMapMarkOperateReq` | `0x0276` | 地图标记操作 |
| `OpPlayActsNotify` | `0x0414` | **AOI 主通道**（6546 次/会话） |
| `OpPlayActsBatchNotify` | `0x0413` | AOI 批量进入（146 次） |
