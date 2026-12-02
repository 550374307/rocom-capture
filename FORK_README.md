# 二开说明（本 fork 相对上游的改动）

本仓库是 [whoisnian/rocom-capture](https://github.com/whoisnian/rocom-capture) 的个人 fork，
在洛克王国:世界 抓包分析的基础上增加了**战斗战报、地图探索、全量抓包**三块能力。

## 新增能力

### 1. 战斗记录与逐回合战报

- **持久化**（上游战斗只走 SSE、不落库）：
  - `battle_log`：进场（enter）/ 现身（reveal）/ 结束（end）三阶段各一条
  - `battle_round`：每条 `0x131a`/`0x1324` 原始字节，供离线重放与逆向
- **解析**（`internal/server/round_decode.go`）：
  - 走 `protojson` → `encoding/json`，绕开 protoreflect 的类型陷阱
  - 宠物：confId/baseConfId/等级/HP/护盾/性别/系别/buff，名字按 **baseConfId 查 petbase**（不是 confId，否则显示初始形态）
  - 动作：skillCast（技能名/图标/系别/能耗/描述）、damageInfo（伤害/暴击/克制倍率/结算 HP）、buffChange、deadInfo、changePet
  - **同回合合并**：`0x131a`（队伍态）+ `0x1324`（表现态）按回合号合并成一张卡片
  - **倒下归零**：deadInfo 目标的当前 HP 置 0
- **前端**（`web/src/pages/battles/`）：游戏战报风格卡片，我方/敌方分栏、立绘 + 头像 + HP 条 + buff 图标 + 技能图标动作流

### 2. 地图探索进度（地名详情）

- 数据源：传送通知 `0x015c` 的 `self_info.avatar.world_map_info.layered_world_map_explore_info`
- 表 `worldmap_explore`（按账号）：`npc_id × belong_camp → got/total`
- 按 `CAMP_CONF.camp_name` 聚合到地名、按 `WORLD_EXPLORING_STATISTIC_CONF` 归类到统计类型
- 前端：地图页「探索进度」面板

### 3. 眠枭之星 / 不咕钟零件收集判定

- 上游已有逐点判定（走近 50m 无实体 ⇒ 已收集）
- 本 fork 修复：`star_zone` 从 upsert 改为**全量覆盖**（旧条目残留会把收满的营地算成未收满）
- 合并 `worldmap_explore`（传送包）与 `star_zone`（进场景包）两个来源，按 (camp, npc) 取最大值
- 前端：收集模式开关，已收集点半透明压暗（不再隐藏）

### 4. 全量 pcap 抓包（离线分析）

- `scripts/capture.sh`：tcpdump 旁路抓 8195 端口，300s/200MB 轮转
- `scripts/pcap-cleanup.sh`：占用超限删最旧，防塞满磁盘
- `scripts/systemd/`：对应的 service + timer
- 价值：抓一次游戏会话后，后续协议分析可离线回放，无需反复登录
  ```bash
  rocom-capture -pcap 'pcap/rocom-*.pcap00' -addr :4939
  ```

## 数据依赖

`internal/gamedata/data/`（约 12MB）**不入库**，由 `make gamedata` 从
[rocom-parse](https://github.com/whoisnian/rocom-parse) 生成。本 fork 在其基础上
额外导出了以下映射表（生成脚本待补充，见 `internal/gamedata/data/*.json`）：

| 文件 | 内容 | 来源配置 |
|---|---|---|
| `skill_full.json` | 技能名/描述/图标/系别/能耗 | `SKILL_CONF` |
| `buff_full.json` | buff 名/类型/图标 | `BUFF_CONF` |
| `camp_names.json` | 营地 → 地名 | `CAMP_CONF` |
| `explore_types.json` | npc_id → 探索统计类型 | `WORLD_EXPLORING_STATISTIC_CONF` |

图标：`img/skill/`（727 个，来自 `BattleUI/Raw/Atlas/SkillIcon`）、
`img/buff/`（248 个，来自 `BuffIcon` 图集按 UV 裁剪）。

## 已知限制

- 旧版抓包（本 fork 之前）没有 `0x1324` 表现数据，回合里只有 buff 变化，没有技能/伤害
- 部分 buff 在游戏原始数据里就没有 `name` 字段（客户端 UI 也只显示图标），本 fork 显示图标对齐游戏行为
- 精灵踪迹是客户端本地计算（`GetPetGatherRate`），服务器不下发，暂未实现
