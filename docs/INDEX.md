# 文档索引

> 本仓库全部技术文档的入口。按「先看什么」排序，不按字母。

## 文档状态总览（2026-12-06 校对）

| 状态 | 文档 | 说明 |
|---|---|---|
| 🔧 **调试必用** | [PACKET_DEBUG.md](PACKET_DEBUG.md) | **通用 opcode 包转储接口**：一条 curl 拿任意报文明文载荷，查协议字段首选。比解析 pcap 简单得多 |
| ✅ **最新** | [MAIN_PET.md](MAIN_PET.md) | **出战精灵识别**：协议 0x18ba 只给 gid，槽位靠 slots 反查。含实测记录与互访前置条件 |
| ⚠️ **踩坑** | [PIT_ACCOUNT.md](PIT_ACCOUNT.md) | **多账号下接口不传 account 会返回错数据**：表现为「按键不生效」，实际读错了账号 |
| ✅ **行为模型** | [ROUTE_STYLE.md](ROUTE_STYLE.md) | **跑图操作偏好**：冲刺 2s/停 0.6s、转向 20° 小步修正、49% 覆盖率。用户实测 300s 提取 |
| ✅ **跑图必读** | [ROUTE_MOVEMENT.md](ROUTE_MOVEMENT.md) | **跑图移动的正确入口**：用 `run_route` 不是 `move_to`（后者无威胁感知会反复卡住）|
| ✅ **实操权威** | [RIDE_FACTS.md](RIDE_FACTS.md) | **坐骑实操数据**：纯飞行双击空格 / 深渊罗隐蓄力冲刺 / 迪莫是精灵视野。用户实测，优先级高于逆向数据 |
| ✅ **实测权威** | [THROW_PET.md](THROW_PET.md) | **投掷精灵**：PetStatusFlag.THROW_IN_SCENE=1 判「已投出」/ selectedBallKind 映射 / ChargeStage 恒 0 / BALL_ACT 弹道 11.3m / 静止转向必须靠瞄准发包 + B 取消 |
| ⚠️ **踩坑** | [PIT_KEYNAME.md](PIT_KEYNAME.md) | **键盘键名 vs 手柄键名**：发 `r` 直接被拒，所有召唤静默失败；手柄只有 `y`，靠按住时长区分乘骑/取消 |
| ✅ 最新 | `AUDIT_PLAYBACK.md` | **移动状态/乘骑/手柄映射的权威来源**（2242 行） |
| ✅ 最新 | `SCRIPT_API.md` | 20 个脚本接口全部覆盖（822 行） |
| ✅ **最新** | `SESSION_2026_12_09.md` | **2026-12-09 实测成果汇总**（飞行/落体伤害/魔力值/三维地形/惯性）|
| ✅ **按键权威** | `GAME_KEYMAPPING.md` | **按键唯一权威文档**（392 行）：三层映射/证据等级/整套操作链/落体伤害 |
| ⚠️ 原始记录 | `INPUT_SYSTEM.md` | IMC 层逆向原始记录；按键请用 `GAME_KEYMAPPING.md` |
| [TRANSPORT.md](TRANSPORT.md) | **地图传送实测**：定位中位 4.1s / 成功 88%，含 NCC 解 S、并行平移、现场清理 | 传送能力与性能 |
| ⚠️ 部分过时 | `AUTOMATION.md` | 手柄映射表缺长按（Y→X 等） |
| ⚠️ 部分过时 | `WEGAME_PAD_MAPPING.md` | 基于 2026-11 旧快照，缺 ChordedPress+LB 与 turbo |
| ✅ 有效 | 其余文档 | 见下方分类 |

**冲突时的优先级**：**用户实操确认 > dump 数据验证 > 资产逆向 > WeGame 快照**。

> 2026-12-09 更新：此前写的「`AUDIT_PLAYBACK.md` > 代码 > 其它文档」已废弃 ——
> 实测中发现 AUDIT 里逆向出的键位（水中 E、R 收起）与实操不符。
> 按键类问题一律查 `GAME_KEYMAPPING.md`。
遇到冲突先实测验证，再决定改代码还是改文档。


---

## 一、快速上手

| 文档 | 内容 | 何时看 |
|---|---|---|
| [architecture.md](architecture.md) | 服务架构：抓包 → 解析 → 存储 → API 全链路 | 第一次接触本项目 |
| [SCRIPT_API.md](SCRIPT_API.md) | **自动化对接接口**：位置/宠物/采集/战斗/体力/传送点 | 写脚本时查接口 |
| [AUTOMATION_STATUS.md](AUTOMATION_STATUS.md) | 跑图自动化**当前进度与续跑指南** | 继续做自动化 |
| [PATHING_RESEARCH.md](PATHING_RESEARCH.md) | **自动寻路调研**：BetterGI 的 MoveTo 六技巧、Steering Behaviors、我们缺什么 | 做跑图自动化 |
| [CALIBRATION_TODO.md](CALIBRATION_TODO.md) | **待真机标定清单**：A移动/B跳跃/C丢球/D采集/E传送，含优先级 | 开机测试前必读 |
| [FAST_THROW.md](FAST_THROW.md) | **无后摇丢球**：机制还原 + 手柄参数实测（390ms 周期）+ 协议时序 | 做丢球自动化 |
| [REF_DATASET.md](REF_DATASET.md) | **参考数据集**：克制表交叉验证（113/113）、回顾值规律、术语/栖息地/物品 | 查静态数据 |
| [RKCCTL_VERDICT.md](RKCCTL_VERDICT.md) | **rkcctl 归档判定**：49 文件的保留/淘汰/并入清单（29 保留 / 17 淘汰 / 3 并入） | 处理分叉归档 |
| [PETS_ALL.md](PETS_ALL.md) | **精灵全量权威映射**：1315 形态 / 7423 实例 / 804 可骑乘（冲刺/飞行/悬停） | 选坐骑/查精灵 |
| [GAME_KEYMAPPING.md](GAME_KEYMAPPING.md) | **按键权威表**：手柄→键盘→IA 三层映射、空格四种含义、完整操作链 | 查按键/写自动化 |
| [SESSION_2026_12_09.md](SESSION_2026_12_09.md) | **2026-12-09 实测汇总**：飞行脉冲/体力双峰/落体伤害/魔力值/三维地形/惯性 | 查最近校准数据 |
| [MAGIC_HP.md](MAGIC_HP.md) | **魔力值（角色血量）**：0x0208 协议、摔死判据 | 做血量功能 |
| [KNOWLEDGE.md](KNOWLEDGE.md) | **知识库说明书**：知识写在代码里，文档只是说明书 |

---

## 二、协议与解析

| 文档 | 内容 |
|---|---|
| [INPUT_SYSTEM.md](INPUT_SYSTEM.md) | **游戏输入系统逆向**：IA/IMC 三层结构、各场景键位、骑乘按环境切键 |
| [AUDIT_PLAYBACK.md](AUDIT_PLAYBACK.md) | **回放审计与实测记录**（2242 行）：移动状态判定、乘骑、手柄映射、协议字段 |
| [protocol.md](protocol.md) | 游戏消息协议（tsf4g/GCP、opcode、加解密、**移动包与状态包完整字段**） |
| [parsing.md](parsing.md) | 宠物消息解析（属性、技能、性格、天赋） |
| [map.md](map.md) | **大地图与实时地图**（70KB，最全）：坐标投影、POI、分层、探索进度、传送点 |
| [eggs.md](eggs.md) | 精灵蛋与孵化（34KB） |
| [NATURE_ONLINE.md](NATURE_ONLINE.md) | 性格固定增减表、六维口径、同世界玩家数据 |
| [REVERSE_CROSSCHECK.md](REVERSE_CROSSCHECK.md) | **逆向对照工作法**：怎么用解包 Lua 校协议字段，省时间的关键 |
| [ACTIVITY_LIB.md](ACTIVITY_LIB.md) | S1–S4 历史活动库（周期规律、大量出没、领地试炼、星光系列） |
| [MECHANICS_LIB.md](MECHANICS_LIB.md) | 玩法机制库 41 章（战斗/排位/捕捉/炫彩/噩梦/印记/家园/骑乘/日常重置等） |
| [WINDOWS.md](WINDOWS.md) | Windows 版构建与部署（交叉编译、Npcap 依赖、平台拆分） |
| [ANDROID.md](ANDROID.md) | **Android 支持**：VpnService 抓包、build tag 陷阱、三平台 CI |
| [CROSSCHECK.md](CROSSCHECK.md) | **第三方攻略 vs 解包数据交叉验证报告**（5 项全部一致） |
| [THROW_STATS.md](THROW_STATS.md) | **投掷（丢球）统计**：抓哪些包、字段布局、频率算法、踩坑 |

---

## 三、自动化（按主题）

| 文档 | 内容 | 状态 |
|---|---|---|
| [AUTOMATION.md](AUTOMATION.md) | 可行性分析 + 实施规划 + 现有资产盘点 | 已完成 |
| [GAME_MECHANICS.md](GAME_MECHANICS.md) | 游戏机制实测：速度、体力、跳跃、坐骑 | 已完成 |
| [NAV_SAFETY.md](NAV_SAFETY.md) | 状态机设计（8 状态：走/跑/游/飞/爬/战斗/卡住/休息） | 已完成 |
| [NAV_PROBE.md](NAV_PROBE.md) | 移动与预判能力现状 | 已完成 |
| [PREVENT_FALL.md](PREVENT_FALL.md) | 防摔死：从「反应式」改为「预防式」 | 已完成 |
| [RIDE_FORM.md](RIDE_FORM.md) | 坐骑形态判定（陆地/游泳/飞行/攀爬） | 已完成 |
| [WATER_RESCUE.md](WATER_RESCUE.md) | 落水自救优先级（骑乘 > 传送 > 游） | 已完成 |
| [TERRAIN_BREAKTHROUGH.md](TERRAIN_BREAKTHROUGH.md) | 真实地形数据接入（高度图 + 可行走图） | 已完成 |

---

## 四、外部资料（不在仓库）

| 路径 | 内容 |
|---|---|
| `E:\Games\洛克王国：世界(2002304)\rail_files\rail_gamepad_config\<wegame_id>\Xbox\config.toml` | **WeGame 手柄映射权威源**（当前生效，20265 字节） |
| `D:\Software\WeGame\apps\Rail\Config\gamepad_setting.cfg` | 手柄映射总开关（按 wegame_id 记录启用状态） |
| `D:\Portable\wegame-pad-analysis\mapping_full.txt` | ⚠️ **2026-11 旧快照，已过时**（缺 ChordedPress+LB、turbo 80ms） |
| `D:\Portable\wegame-pad-analysis\REPORT.md` | WeGame 手柄通道逆向分析报告 |
| `D:\Portable\rkc_ctl\` | 跑图工具库（geo/route/mover/probe/navigator/terrain） |

---

## 五、写文档的约定

1. **实测数据必须标注来源与日期**（如「实测 2026-12-04，卡洛西亚大陆」）
2. **踩过的坑要写进去**（避免重复踩）
3. **不确定的标注「未验证」**，不写成结论
4. 新文档必须在本索引登记
