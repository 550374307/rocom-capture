
## 9. 回放审计（2026-12-05 夜，二开）

YG 要求「修完用重放数据包对功能和逻辑做审计」。本节记录**用真实 pcap 验证出来的问题**，不是猜测。

### 9.1 回放怎么做

```bash
# 编译独立审计二进制（不碰生产库）
go build -o rocom-audit ./cmd/rocom-capture

# 回放：不要传 -account，让它用 pcap 里真实的登录包归属账号
./rocom-audit -pcap pcap_new/rocom-20261202-091648.pcap00 -addr :18030 -db /tmp/v3.db

# 回放完后 Web 保持运行，直接查接口
curl http://127.0.0.1:18030/api/script/player_state?account=UID:3620757
```

**关键教训**：一开始传了 `-account UID:436266821`（Pal），而这份 pcap 里的账号是
`UID:3620757 (Nightfall)`，强制归属把数据挂到了错的账号下，表现为「回放完成，宠物 0 只」。
**回放时不要传 -account，除非 pcap 真的缺登录包。**

实测该 pcap 解出：背包 294 件、宠物 123 只 3 页、120 种 opcode。

### 9.2 审计发现 ①：在跑/在飞却显示「静止」

回放抓到的真实快照：

```json
{"moveMode":1, "moveModeName":"STATIC", "moveModeLabel":"静止",
 "stop":false, "speed":419.04, "speedX":-6, "speedY":419}
```

三个字段互相矛盾：`move_mode=1` 说静止，`stop=false` 说在动，`speed=419` 说跑得飞快
（419 cm/s = 15 km/h）。

**根因**：`out.Moving = mm > 1`、`out.Flying = mm == 6..9` 全部只看 `move_mode`。
而 `move_mode` 是客户端上报的**意图态**，在网络/插值边界会滞后于实际位移。

**修法**（`api_script_player_state.go`）：以 speed 为主判据。

```go
movingBySpeed := pos.Speed > 20 // 厘米/秒; 低于此视为静止(抖动 0-10)
staticByMode := mm == 1 || mm == 9 || mm == 0
if movingBySpeed && staticByMode {
    if mm == 9 { effMode = 8 }        // 悬停态但在动 = 滑翔
    else if pos.Speed > 800 { effMode = 3 }  // 跑步
    else { effMode = 2 }              // 步行
}
out.Moving = movingBySpeed || (!staticByMode && mm > 1)
// 修正后的档位回写到对外字段，前端直接显示 moveModeLabel
out.MoveMode, out.MoveModeName, out.MoveModeLabel = effMode, moveModeName(effMode), moveModeLabel(effMode, pos.Riding)
```

**回放验证**：

```
修复前: moveMode=1 STATIC 静止  moving=false  speed=419
修复后: moveMode=2 MOVE   步行  moving=true   speed=419
```

### 9.3 审计发现 ②：position 接口三个字段恒为零

同一时刻两个接口的数据不一致：

```
/api/script/player_state   speed=419.04  hasPosition=true   heartbeatMs=6988
/api/script/position       speed=0       hasPosition=false  heartbeatMs=28733
```

三处缺陷：

| 字段 | 问题 | 根因 |
|---|---|---|
| `Speed` | 恒为 0 | 只赋了 `SpeedX/SpeedY`，`math.Hypot` 只写在 player_state 里 |
| `HasPos` | 恒为 false | 从来没有赋值 |
| `AgeMs/HeartbeatMs/Online` | 缺 `tsMs` 时全零 | 三个信号被 `if ts, ok := pos["tsMs"].(int64); ok {` 整块包住 |

**修法**：补 `out.Speed = math.Hypot(...)`、`HasPos: true`，并把心跳/在线判定移到 `tsMs` 块外——
心跳是独立信号，不该依赖位置快照是否带时间戳。

**回放验证**：

```
修复前: speed=0     hasPosition=false
修复后: speed=419   hasPosition=true  heartbeatMs=7227
```

### 9.4 审计发现 ③：移动模式的中文两套并存

```go
moveModeName(3)  = "SPURT"   // 协议名，前端 MOVE_CN 翻成「冲刺」
moveModeLabel(3) = "跑步"    // 后端自己的中文
```

同一个值 3 两处给两个词。而且前端**根本没用后端算好的 `moveModeLabel`**，自己硬编码了 `MOVE_CN` 表——
重复翻译必然发散。

**修法**：前端改为 `const mode = st.moveModeLabel || MOVE_CN[st.moveModeName] || ...`，
以后端为准，前端映射表只作旧版本兜底。

### 9.5 审计发现 ④：静止时客户端不发位置包（不是 bug，是协议行为）

实时 dump 41 行里：

```
0x01aa 心跳响应  23 次
0x0414 AOI 动作  18 次
0x0133 移动包     0 次   ← 静止时客户端完全不发
```

同一份 pcap 里移动时有 567 次 0x0133。这解释了为什么「站着不动时 moveMode=0/1」——
**没有包就没有状态**，前端显示「未知」或「静止」是对的行为。

也正因如此，在线判定必须靠心跳，不能靠位置包（已在 9.3 一并修掉）。

### 9.6 未能验证的两项

**战斗状态**：这份 pcap 里 `0x1316/0x131a/0x132c` 全是零流量，扫了 120 种 opcode 确认。
代码链路本身完整：

```
0x1316 ZONE_BATTLE_ENTER_NOTIFY → pipeline/battle_record.go → srv.SetBattleLive(acc, true, ...)
0x132c ZONE_BATTLE_EXIT_NOTIFY  → srv.SetBattleLive(acc, false, ...)
api_script_player_state.go: if bl != nil && bl.inBattle { out.InBattle = true ... }
```

要确认得抓一次真实战斗包。

**体力不显示**：体力是**请求-响应**，不是推送：

```
0x1425 ZONE_SCENE_GET_STAMINA_INFO_REQ  (c2s)
0x1426 ZONE_SCENE_GET_STAMINA_INFO_RSP  (s2c)
0x035f ZONE_SCENE_SYNC_STAMINA_RSP      (s2c，服务器主动同步)
0x142f STAMINA_CHANGE                   (变化增量)
```

这份 pcap 里 `0x1425/0x1426` 各 3 次（客户端只问了 3 次），`0x035f/0x142f` 零流量。
所以体力数据只在客户端主动查询时才有。前端已有「尚未抓到体力包」的兜底显示，不会错报为 0。

### 9.7 前端轮询间隔改成可配置

原为写死 2000ms。改为默认 **500ms**，页脚可选 200ms / 500ms / 1s / 2s / 5s，存 `localStorage`：

```js
const POLL_KEY = 'char.pollMs'
const POLL_DEFAULT = 500
const POLL_OPTIONS = [200, 500, 1000, 2000, 5000]
```

体力显示不及时的直接原因就是这个 2s 间隔——状态本身是包到达驱动，轮询慢半拍就会看起来「不及时」。

### 9.8 采集点渲染卡顿（同期修复）

3932 个 `<div>` + `<img>`，每个带 `filter: drop-shadow`，各自形成 GPU 合成层，平移必掉帧。
改为单个 `<canvas>`：视口裁剪 + 图标 URL 缓存 + 低倍网格聚合（同格只画一个，未采集优先）。
详见 `web/src/pages/map/GatherCanvas.jsx`。

### 9.9 审计方法本身的三条教训

1. **回放不要传 `-account`**，否则把数据挂到错账号，表现成「什么都没解出来」。
2. **`pkill -f xxx` 会杀掉自己**（命令行里含匹配串），导致脚本以 255 退出、误判成「回放失败」。
3. **SSH 下后台进程要 `setsid` + 重定向**，否则 SSH 通道被占用，`python subprocess` 直接卡死。


## 10. 审计第二轮：14 份 pcap 的可用性盘点（2026-12-05 夜）

### 10.1 逐份回放的结果

| pcap | 结果 | 原因 |
|---|---|---|
| `091126` / `091648` | ✅ 解密成功 | 含登录包，得到 `UID:3620757` 背包 294 件、宠物 123 只 |
| `145304` / `145804` / `150306` / `150807` | ❌ 全部丢弃 | 「804~1253 个数据包因尚无会话密钥被丢弃」——抓包起点早于密钥协商 |

**规律**：只有**抓包起点覆盖了登录/密钥协商过程**的那几份才能解开。后期的分卷是轮转出来的，
本身不含密钥协商，靠缓存也恢复不了（缓存里是别的连接组合）。

### 10.2 可解密那份里没有战斗

```
GET /api/battles?account=UID:3620757     => []
GET /api/battles/count                   => {"count":0}
opcode 扫描: 0x1316 / 0x131a / 0x132c    => 全部 0 流量（共 120 种 opcode）
```

但宠物/背包数据完整（魔力猫 L51、294 件物品），说明解包链路本身没问题，
**只是这份会话没进过战斗**。

结论：**现有历史 pcap 无法验证战斗功能**，只能实时抓。

### 10.3 审计发现的第五个问题：回放时界面判定混用时间基准

回放 3.3 天前的包时：

```
ageMs    = 282767215   (3.3 天)
uiState  = world       ← 判成了大世界
uiReason = 「心跳新且在场景内(位置包陈旧, 可能静止)」  ← 「心跳新」是假的
```

**根因**：两个时间基准混用。

```go
// ageMs 来自位置包的 tsMs —— 回放时是历史时间, 算出来 3.3 天(正确)
if ts, ok := pos["tsMs"].(int64); ok { out.AgeMs = time.Since(...) }

// heartbeatMs 来自 store.HeartbeatAge(acc) —— 实时心跳表, 回放不写它
out.HeartbeatMs = store.HeartbeatAge(acc).Milliseconds()
```

`uiSignalAges` 里的 `opAge` 也是 `time.Now() - 包到达时间`，回放时同样失真。

**影响范围**：只影响**离线回放审计**时的界面判断，实时抓包不受影响
（实时场景下两个基准都是「现在」，一致）。

**如果要修**：回放模式应统一用「包时间基准」——把 `now` 换成「最后一条包的时间」，
所有 age 都相对它算。这样回放出来的 `uiState`、`online`、`moving` 才是那一刻的真实状态，
而不是相对今天的。这是后续审计想继续做深时的必要前提。

### 10.4 战斗功能的正确验证路径

现有 pcap 不可用，必须实时抓。步骤：

```bash
# 1. 开 dump，只抓战斗相关
#    /etc/systemd/system/rocom-capture.service.d/dump.conf
Environment=ROCOM_DUMP_OPS=0x1316,0x131a,0x132c,0x1322,0x1324
Environment=ROCOM_DUMP_FILE=/tmp/battle.dump

# 2. 进一场战斗（普通野怪对战，不要 PVP）

# 3. 查是否到达
grep -c "^0x1316" /tmp/battle.dump

# 4. 查 inBattle 是否翻转
curl -k "https://192.168.5.222:4939/api/script/battle?account=UID:436266821"
# => {"inBattle":true,"canFlee":...}
```

**注意**：`handleBattleInfo` 开头有 `if scene.IsPVP(be.BattleMode) { cs.battle = nil; return }`，
**PVP 战斗会被整场跳过**，`inBattle` 永远为 false。这是设计如此，不是 bug——
但如果 YG 打的是 PVP，就会看到「战斗中显示空闲」。

所以下次验证要**打野怪**，不要打玩家。


## 11. tcpdump 全量 dump 的可用性缺陷（2026-12-05 实测）

### 11.1 现状

222 上有一个从 **12-02 起持续运行**的 tcpdump：

```
root 17649  SNs  Dec02  0:05 tcpdump -Z root -i eth0 -n -s 0 \
  -w /opt/rocom/pcap/rocom-%Y%m%d-%H%M%S.pcap00 -G 300 -C 200 tcp port 8195
```

`-G 300` = 每 300 秒切一份新文件，`-C 200` = 每份最多 200MB。累计 **547 份**，
今天（12-05）就有 **192 份**，磁盘占用仅 2.3G / 32G。

### 11.2 致命缺陷：密钥被切走了

回放今天任意单份或连续多份，结果一致：

```
./rocom-audit -addr :18090 -db /tmp/x.db -pcap A B C D ...
  => 回放完成，0 个账号共宠物 0 只
  => 提示: 9248 个数据包因尚无会话密钥被丢弃
  => GET /api/accounts  = []
  => GET /api/debug/opcodes = []
```

**根因**：目标端口 8195 是**长连接**，会话密钥只在建连那一刻协商（一次 TLS 握手 + 密钥确认）。
`-G 300` 每 5 分钟切文件，而连接往往持续数小时——所以**密钥所在的 pcap 早已被后续文件挤掉**，
当前保留的 192 份里没有一份包含握手。

对照：`pcap_new/` 里那几份「从客户端建连开始抓」的包能解密，实测解出
背包 294 件、宠物 123 只、120 种 opcode。差别就在是否包含握手。

### 11.3 如何修复抓包策略

**方案 A：只按大小切，不按时间切**（最小改动）

```bash
# 去掉 -G 300，只保留 -C 200（每 200MB 切一份）
tcpdump -Z root -i eth0 -n -s 0 -w /opt/rocom/pcap/rocom-%Y%m%d.pcap00 -C 200 tcp port 8195
```

这样一份文件覆盖整个连接生命周期，密钥一定在里面。缺点：单文件可能很大。

**方案 B：保留时间切分，但把密钥协商段永久留档**

```bash
# 用两个抓包进程：
# 1) 只抓握手（前 200 个包），按连接归档，永不覆盖
tcpdump -i eth0 -n -s 0 -c 200 -w /opt/rocom/pcap/handshake-$(date +%s).pcap tcp port 8195
# 2) 常规轮转抓业务包（不需要密钥协商段）
tcpdump ... -G 300 ...
```

**方案 C：让 rocom-capture 自己记密钥**

`pipeline` 已有「从缓存恢复会话密钥」的能力，但它恢复的是**内存/库里**的密钥，
不是从 pcap 里读。如果让它在每次握手成功时把密钥落盘成独立文件，
回放时 `-keyfile` 载入，就能解任何业务包。这是最彻底的方案。

### 11.4 当前可用的验证路径

既然历史 pcap 解不开，**验证只能靠实时抓包**。方法：

```bash
# 配置服务侧的 opcode 定向 dump（不需要解密 pcap，直接从内存包体取）
Environment=ROCOM_DUMP_OPS=0x1425,0x1426,0x035e,0x035f,0x142f,0x0133
Environment=ROCOM_DUMP_FILE=/tmp/flight.dump
/etc/systemd/system/rocom-capture.service.d/dump.conf
```

这个 dump 是**在 rocom-capture 解密之后**取包体的，所以不受密钥问题影响，
是当前验证功能最可靠的手段。


## 12. 历史密钥复用：让 pcap 重新可用（2026-12-05 夜）

### 12.1 密钥存在 sessions 表里，保留两条

```
36.155.229.158:8195|100.70.43.68:12105   1.0h 前   key=16 字节
36.155.229.158:8195|100.70.43.68:11457  18.8h 前   key=16 字节
```

**注意：读主库文件看不到这些行**——`/opt/rocom/rocom.db` 主文件停在 14:49，
而 `rocom.db-wal` 有 2.4MB 更新到 15:41。数据都在 WAL 里，只读连接（不带 WAL 参数）读不到。

正确做法：把 `rocom.db` + `-wal` + `-shm` **三个文件一起拷贝**，再在副本上查询。

### 12.2 密钥有效期的真相

```go
const SessionTTL = 24 * time.Hour
// LoadKey 只读 updated_at >= now-24h 的行
```

但实测「在线超过 24 小时仍在解密」——因为**密钥会被周期性刷新**（`SaveSessionKey` 用 upsert），
每次刷新更新 `updated_at`。所以只要连接活着，`updated_at` 一直在刷新，永远不会过期。

### 12.3 关键：conn_id 的两种视角

这是最容易踩的坑：

```
sessions 表里(服务进程看到的):  36.155.229.158:8195|100.70.43.68:12105   ← tailscale 客户端 IP
pcap 回放时(eth0 抓包点看到的): 36.155.229.158:8195|192.168.5.222:12105  ← 网关 NAT 后地址
```

**端口相同（12105），客户端 IP 不同。** 因为抓包点在网关，看到的是 NAT 转换后的源地址。

所以注入密钥时必须同时写两个 conn_id：

```go
gwCid := srv + "|192.168.5.222:" + port   // 网关视角
// 两条都 INSERT, 回放时才能命中
```

### 12.4 完整的「让历史 pcap 可用」流程

```bash
# 1) 在 222 上拷 walk 三件套
cp /opt/rocom/rocom.db{,-wal,-shm} /tmp/snap.db*
# 注意: cp rocom.db /tmp/snap.db && cp rocom.db-wal /tmp/snap.db-wal && cp rocom.db-shm /tmp/snap.db-shm

# 2) 读密钥（Go + modernc.org/sqlite）
SELECT conn_id, hex(key), updated_at FROM sessions WHERE length(key)>0

# 3) 注入回放库（必须建表 + 两种 conn_id 都写）
CREATE TABLE IF NOT EXISTS sessions (conn_id TEXT PRIMARY KEY, account TEXT, key BLOB, updated_at INTEGER);
INSERT ... 原 conn_id（tailscale 视角）
INSERT ... 网关视角: <server>|192.168.5.222:<clientPort>

# 4) 回放（flag 在前，pcap 路径在后！）
./rocom-audit -addr :18160 -db /tmp/inj2.db -pcap A.pcap B.pcap

# 5) 验证日志出现「缓存密钥已确认有效,继续解析」即成功
```

**成功了**：8125 个 AOI 包、2094 个移动包、120 种 opcode 全部解出。

### 12.5 三处参数陷阱（都踩过）

1. **flag 必须在 pcap 路径之前**。`flag.Args()` 在遇到第一个非 flag 参数后停止解析，
   `-pcap A.pcap -addr :x` 会把 `-addr` 当成文件名，报 `open -addr: no such file`。
2. **注入前必须先建表**。空库直接 INSERT 会静默失败（我没检查 error，白跑一轮）。
3. **`fmt.Sscanf` 不支持 `%[^|]` 扫描集**（那是 C 语法）。用 `strings.SplitN` + `LastIndex` 切端口。

### 12.6 体力包的真相（重大修正）

解密后统计，推翻了我此前的判断：

| opcode | 类型 | 次数 | 结论 |
|---|---|---|---|
| `0x035e` | SYNC_STAMINA_REQ | **323** | 客户端同步请求，**主力** |
| `0x035f` | SYNC_STAMINA_RSP | **323** | 服务器同步回应，**主力** |
| `0x142f` | STAMINA_CHANGE | 50 | 增量变化 |
| `0x1425` | GET_STAMINA_REQ | 5 | 客户端查询 |
| `0x1426` | GET_STAMINA_RSP | 5 | 服务器回应 |

**比例 65:1。** 我之前只监控 `0x1425/0x1426`，所以看到「无流量」就误判成「游戏不推送体力」，
实际上 `0x035e/0x035f` 一直在高频收发。

`internal/pipeline/position.go:23-25` 早就三路全覆盖（0x035f / 0x1426 / 0x142f），
**体力解析代码本来是对的**。你飞行时看不到体力，真实原因是前端 2s 轮询太慢（已改 500ms）。

### 12.7 战斗的真相（也推翻了）

同一份解密数据里：

```
0x1316 BATTLE_ENTER  s2c=2
0x131a ROUND_START   s2c=3
0x132c BATTLE_EXIT   s2c=2
```

且数据库里有完整战斗记录：

```json
{"id":2, "battleCfgId":300109, "battleMode":1, "chess":false,
 "enemy":{"species":"石冠王蜥","level":51,"weightKg":81.35},
 "team":[{"species":"阿米亚特","level":60,"hp":403}]}
```

`battleMode=1` 是普通野怪对战，**不是 PVP**，链路完整。

所以「战斗中显示空闲」不是代码 bug，而是**回放跑完后战斗已结束**（`inBattle=false` 是对的）。
要在战斗进行中验证，必须以「播放到 0x1316 与 0x132c 之间」的时刻采样。


## 13. 移动状态判定（2026-12-05 用真实 pcap 校准）

### 13.1 三个信号及其优先级

```
1. RideMove(field 18)  —— 权威乘骑标志，1=骑在坐骑上
2. MoveMode(field 6)   —— SceneMoveType 意图枚举
3. Speed(field 4)      —— 实测位移速度(cm/s)，用于地面三档细分
```

### 13.2 实测速度直方图（2094 个移动包）

**未乘骑 ride=0（451 包）：**

```
  0- 99 :   5   静止
100-199 :   3   ← 步行 ~120（用户实测）
300-399 :  10
400-499 :  79   ← 主峰！跑步 ~420（用户实测）
600-699 :  32   ← 冲刺 ~610（用户实测）
```

**乘骑 ride=1（1643 包）：**

```
700- 799 : 373   ← 主峰 ~750
1200-1299: 325   ← 次峰 ~1250
1300-1399: 229
```

**乘骑速度是步行的 6 倍以上（750 vs 120）。** 这解释了旧逻辑的两个错误。

### 13.3 修掉的两个真实 bug

**bug a：乘骑高速跑被误判成冲刺**

旧逻辑 `if speed > 800 { effMode = 3 }`。而乘骑巡航本身就 750~1300，直接落进冲刺分支。

**bug b：地面按 Shift 冲刺被误判成步行**

旧逻辑 `if mode == 1 { effMode = 2 }`（步行）。而 mode=1 混了「静止/步行/跑步/冲刺」四档，
按 Shift 冲刺时 mode 仍是 1，速度 610 却被判成步行。

### 13.4 新判据

```go
riding := pos.Riding          // ride_move(field 18) == 1
spd := pos.Speed
movingBySpeed := spd > 30     // 抖动 0-10
staticByMode := mm == 1 || mm == 9 || mm == 0

switch {
case riding:                          // 乘骑最高优先
    if staticByMode && movingBySpeed { eff = 2 }
case mm == 3:      eff = 3            // 客户端明确说冲刺
case mm == 6..9:   if mm == 9 && moving { eff = 8 }  // 悬停在动=滑翔
case mm == 16..19: eff = mm           // 攀爬原样保留
case mm == 11..13: eff = mm           // 游泳
default:                              // 地面按速度分三档
    switch {
    case !movingBySpeed: eff = 1      // 静止
    case spd <= 250:     eff = 2      // 步行 ~120
    case spd <= 530:     eff = 5      // 跑步 ~420（自定义档）
    default:             eff = 3      // 冲刺 ~610
    }
}
```

阈值 30/250/530 取相邻速度峰之间的中点。

**5 = RUNNING 是自定义档**：协议里没有这个值，`moveModeNameEx/moveModeLabelEx` 专门认它，
用来把「双击 Ctrl 跑步」与「步行」「Shift 冲刺」分开。

### 13.5 验证结果（2094 包）

```
乘骑         1542  (73.6%)   ← 修复前会全被判成冲刺
静止          308  (14.7%)
跑步           87  ( 4.2%)   ← 修复前会被判成步行
乘骑·冲刺       85  ( 4.1%)
冲刺           48  ( 2.3%)   ← 修复前会被判成步行
乘骑·飞行       17  ( 0.8%)
步行            7  ( 0.3%)
```

### 13.6 攀爬的修复

用户报「趴在墙上却显示飞行·上升」。代码层面已修：

```go
case mm >= 16 && mm <= 19:
    effMode = mm   // 攀爬族原样保留，不会落到飞行分支
```

此前误判的原因：`pos.Riding` 恒 false（ride 未解析）+ 判据里没有攀爬优先分支。
**但这份 pcap 里 mode 16-19 为 0（没爬墙动作），所以只做了代码修正，没有实测验证。**

### 13.7 关键教训：`moveReqWire` 登记了不代表被解析

`moveReqWire` 表里早就写着：

```go
18: protowire.VarintType, // ride_move
20: protowire.VarintType, // mate_move_mode
```

但 `decodeMoveReq` 的 switch 里**没有 case 18/20**，字段被 `default: ConsumeFieldValue` 静默跳过。
这个表只用于「校验起点是否正确」，不驱动解析。

结果：`Riding` 字段在三个 API 里被读取（`toBool(pos["riding"])`），但**从来没有任何代码写入它**。

**判据：一个字段只有读没有写，就该怀疑解析层漏了。**


## 14. 飞行子状态与枚举错位（2026-12-06 凌晨）

### 14.1 枚举的真实顺序（从 all.pb 提取）

```
SMT_NONE                = 0
SMT_GROUND_STATIC       = 1
SMT_GROUND_MOVE         = 2
SMT_GROUND_SPURT        = 3
SMT_FLY_UP              = 4   ★
SMT_FLY_DOWN            = 5   ★ 体力耗尽下降
SMT_FLY_GLIDING         = 6   ★ 滑翔
SMT_FLY_STATIC          = 7   ★ 悬停
SMT_SWIM_MOVE           = 8
SMT_SWIM_SPURT          = 9
SMT_SWIM_STATIC         = 10
SMT_CLIMB_STATIC        = 11  ★
SMT_CLIMB_MOVE          = 12
SMT_CLIMB_JUMP          = 13
SMT_CLIMB_WATER_JUMP    = 14
SMT_STAR / WIND / CREATE / LIQUEFY / LIGHT = 15..19
```

### 14.2 原来的映射整体错位

| 代码旧映射 | 真实含义 | 后果 |
|---|---|---|
| `case 6: FLY_UP` | 6 = FLY_GLIDING | 滑翔显示成「飞行·上升」（实测 z=-300 在掉高度） |
| `case 7: FLY_DOWN` | 7 = FLY_STATIC | 悬停显示成「下降」 |
| `case 8: FLY_GLIDING` | 8 = SWIM_MOVE | 游泳显示成滑翔 |
| `case 11,12,13: SWIM` | 11-14 = CLIMB_* | **趴墙显示成游泳/飞行** |
| `case 16-19: CLIMB` | 16-19 = WIND/CREATE/LIQUEFY/LIGHT | 永远是 UNKNOWN |

**用户报的「趴在墙上却显示飞行·上升」，根因就是这个错位。**

### 14.3 实测佐证（2094 个移动包）

```
mode 名称            ride  次数  z中位  总速中位  升/平/降
1    GROUND_STATIC    1    1532   0      939      0/1532/0
1    GROUND_STATIC    0    422    0      0        0/422/0
3    GROUND_SPURT     1    85    363    1412     53/5/27
3    GROUND_SPURT     0    20    0      668      7/5/8
6    FLY_GLIDING      1    17    -300   542      0/1/16   ← 全下降！
4    FLY_UP           1    4     0      1241     0/4/0
```

**`mode=6` 的 z 中位是 -300，16 个样本里 16 个都在下降** —— 完美印证它是 FLY_GLIDING
（滑翔时缓慢掉高度），而不是「上升」。

### 14.4 修正后的映射

```go
case 4:  FLY_UP        // 飞行·上升
case 5:  FLY_DOWN      // 飞行·下降（体力耗尽坠落也走这个）
case 6:  FLY_GLIDING   // 飞行·滑翔
case 7:  FLY_STATIC    // 飞行·悬停
case 8, 9, 10:   SWIM  // 游泳
case 11, 12, 13, 14: CLIMB  // 攀爬
```

乘骑时再细分：`乘骑·飞行上升` / `乘骑·飞行下降` / `乘骑·滑翔` / `乘骑·游泳` / `乘骑·攀爬`。

### 14.5 自定义档改用 100

之前把「跑步」定为自定义档 5，但 **5 是 FLY_DOWN**，`switch` 里 `case 5` 会冲突（编译报 duplicate case）。
改用 **100**：

```go
case spd <= 250: effMode = 2    // 步行 ~120
case spd <= 530: effMode = 100  // 跑步 ~420（自定义，远离协议枚举）
default:         effMode = 3    // 冲刺 ~610
```

### 14.6 尚未实测的两项

**攀爬**：这份 pcap 里 `mode 11-14` 出现 0 次（没爬墙动作）。代码已按正确枚举改好，
但没有实测验证。下次趴墙时抓包即可确认。

**体力耗尽下降**：理论上走 `FLY_DOWN(5)`，但这份数据里 `mode=5` 也是 0 次。
需要飞到体力彻底耗尽才可能出现，建议下次专门测一次。

### 14.7 教训：枚举值必须从 .pb 提，不能凭字段名猜

`moveReqWire` 里只写 wire type 不写枚举值，`moveModeName` 的 case 值是当初凭猜测填的。
正确做法：

```
ScriptC/Data/PB/all.pb 里 SceneMoveType 的成员顺序就是值（protobuf enum 默认从 0 递增）。
提取方式：python 读二进制，找 "SceneMoveType" 偏移，向后按 [A-Z][A-Z0-9_]+ 正则抓成员名。
```


## 15. 攀爬与飞行的实测验证（2026-12-06 凌晨，320 包）

YG 专门爬墙+飞行后抓了 320 个移动包（`/tmp/climb.dump`）。

### 15.1 交叉验证结果

```
f6(move_mode)  f7(custom_mode)  次数   z中位   总速中位   升/平/降
1              0                197    0       426        0/197/0     ← 地面
6              8                119    +90     90         104/15/0    ← 飞行(上升)
3              0                1      600     857        1/0/0       ← 地面冲刺
```

**`f6=6` 与 `f7=8` 完全一一对应**（119 个包无一例外）。
3 个孤例（`f7=4173`、`f7=1625181119`、`f6=38`）各 1 包，是解析起点错位造成的假象。

### 15.2 修正了上一节的判断

上一份数据（`142242`）里 `mode=6` 的 z 中位是 **-300**（下降），我说它是 FLY_GLIDING。
这一份数据里 `mode=6` 的 z 中位是 **+90**（上升）。

**两次数值相反，说明 `f6=6` 是「飞行」这个大类，升降方向要看 z 实际分量**，
不能从枚举名硬推。真正的细分类应该综合 `f6 + z` 判断：

| f6 | z 分量 | 实际含义 |
|---|---|---|
| 6 | z > +30 | 飞行·上升 |
| 6 | z < -30 | 飞行·下降 |
| 6 | z ≈ 0 且水平速度小 | 飞行·悬停 |
| 6 | z ≈ 0 且水平速度大 | 飞行·滑翔 |

### 15.3 f6 重复字段的真相

320 包里 f6 出现 2 次的只有 2 个包（值 `[1,38]` 和 `[6,91]`），其余 318 包都是单值。

**这是解析起点错位造成的假象**：`ParseMoveReq` 循环尝试 start=0..16 作为起点，
取 consumed 最大者。当错位起点恰好把某段负载读成合法的 f6 时，就会多出一个 f6。

原代码 `mr.MoveMode = int32(v)` 是**覆盖式赋值**，后出现的会盖掉先出现的。
所以偶发的 `mode=38`、`mode=91`、`mode=7652` 等乱值都是这么来的。

**建议修法**：`case 6` 只在 `mr.MoveMode == 0` 时赋值（取第一个），并加合理性校验（只接受 0-19）。

### 15.4 攀爬仍然无法识别

这次 320 包里 `f6 ∈ {1, 6, 3}`，**完全没有 11-14（CLIMB_*）**。

结论：**这游戏爬墙时很可能不通过移动包上报攀爬状态**，而是：

- 客户端把状态体现在角色模型动作（纯客户端表现）
- 移动包仍报 `f6=1`（地面静态），因为位置几乎不变

**间接识别思路**：贴墙时速度极低 + 位置几乎不变 + 高度在上升（z 变化为正但水平位移为 0），
这三者组合可以概率性判断「在爬墙」。但不是协议级判据，可靠性有限。

### 15.5 体力耗尽下降需要专门测

`f6=5`（FLY_DOWN）这次也是 0 次。要验证「体力耗尽下降」，必须：

1. 飞到体力彻底耗尽，让它自动坠落
2. 抓 `f6` 是否变 5，或 z 是否变成大幅负值

### 15.6 已验证可用的判据

```go
// 飞行大类：f6 == 6（地面是 1）
// 细分靠 z 分量：
flying := effMode == 6 || effMode == 4 || effMode == 5 || effMode == 7
if effMode == 6 {
    switch {
    case zSpeed > 30:   label = "飞行·上升"
    case zSpeed < -30:  label = "飞行·下降"
    case horizSpeed > 200: label = "飞行·滑翔"
    default:            label = "飞行·悬停"
    }
}
```

**关键：把 z 分量传进判定逻辑。** 当前 `buildPos` 只传了 `speedX/speedY`，没有 `speedZ`。


## 16. 完整飞行判据（1012 包实测校准，2026-12-06）

### 16.1 YG 描述的动作序列

> 爬墙也消耗体力，我前面在爬墙，后面才飞行，最后体力耗尽缓慢飞行下落，
> 接近地面的时候会直接自动取消飞行直接下落。

### 16.2 四段实测数据

| 阶段 | 包号 | f6 | f7 | z 中位 | 水平速度 | 判定 |
|---|---|---|---|---|---|---|
| 地面跑步 | 0-120 | 1 | 0 | 0 | ~427 | 跑步 |
| 地面冲刺 | 130-190 | 1 | 0 | 0 | ~612 | 冲刺 |
| 起跳 | 199 | 3 | 0 | +600 | 612 | 冲刺 |
| 飞行（正常） | 200-890 | 6 | **8** | +40 | 90 | 飞行·上升/悬停/滑翔 |
| 飞行（体力耗尽） | 954-990 | 6 | **6** | -125 | 576 | 飞行·下坠 |
| 自动取消飞行 | 991-1000 | 3 | 0 | **-1407** | 0 | 坠落 |
| 落地 | 1002 | 1 | 0 | 0 | 0 | 静止（f8=1） |

### 16.3 关键发现：f7 是飞行子模式

```
f6=6 f7=8  461 包  z中位 +40   总速 90   288升/117平/56降   → 正常飞行（缓慢起伏）
f6=6 f7=6  250 包  z中位 -125  总速 576  99升/15平/136降    → 体力耗尽高速下坠
```

**两个 f7 值的 z 中位符号相反（+40 vs -125），总速差 6 倍（90 vs 576）。**
这是区分「正常飞行」与「体力耗尽坠落」最可靠的信号。

### 16.4 完整判据

```go
zSpd := pos.SpeedZ
horiz := math.Hypot(pos.SpeedX, pos.SpeedY)
cm := pos.CustomMode  // f7

case mm == 6 || mm == 4 || mm == 5 || mm == 7:
    switch {
    case zSpd > 200:   flySub = "飞行·急速上升"
    case zSpd < -200:  flySub = "飞行·急速下坠"
    case cm == 6:      flySub = "飞行·下坠"    // 体力耗尽
    case zSpd > 30:    flySub = "飞行·上升"
    case zSpd < -30:   flySub = "飞行·下降"
    case horiz > 200:  flySub = "飞行·滑翔"
    default:           flySub = "飞行·悬停"
    }
case mm == 3:
    if zSpd < -200 { flySub = "坠落" }   // 自动取消飞行后的自由落体
```

**优先级设计**：`z` 极值（±200）> `f7==6`（濒死）> `|z|>30`（升降）> `horiz>200`（滑翔）> 悬停。

### 16.5 验证结果（1012 包）

```
飞行·上升       285  (28.2%)
跑步            131  (12.9%)
飞行·急速下坠    123  (12.2%)   ← 体力耗尽
冲刺            118  (11.7%)
飞行·悬停       115  (11.4%)
飞行·急速上升     86  ( 8.5%)
飞行·下降        56  ( 5.5%)
飞行·下坠        45  ( 4.4%)   ← f7=6 段
坠落             26  ( 2.6%)   ← z=-1407
静止             19  ( 1.9%)
步行              4  ( 0.4%)
飞行·滑翔          4  ( 0.4%)
```

### 16.6 新增字段

| 字段 | 来源 | 用途 |
|---|---|---|
| `speedZ` | `speed.z` | 垂直速度，判升降/坠落必需 |
| `customMode` | `field 7` | 飞行子模式（8=正常，6=濒死） |
| `riding` | `field 18` | 乘骑标志 |

`buildPos` 之前只传 `speedX/speedY`，没有 `speedZ` —— 这是「飞行只能显示上升」的直接原因：
**没有垂直分量，就无法区分上升、下降、悬停、坠落。**

### 16.7 爬墙放弃识别

YG 明确同意：「如果攀爬识别不到就算了」。

实测依据：320 包和 1012 包两份数据里，`f6 11-14`（CLIMB_*）**均出现 0 次**。
爬墙期间上报的就是 `f6=1 f7=0`（和地面跑步完全一样），状态只在客户端模型动作上。


## 17. 逆向客户端字节码：找到真正的状态协议（2026-12-06）

### 17.1 反向工程路径

游戏脚本是 **Lua 5.4 字节码**（`.luac`），6978 个文件里 `Data/` 下的 `.bytes` 已加密，
但 `NewRoco/` 与 `Data/PB/` 下的 `.luac` **是明文**（头部 `\x1bLuaT`，即 `1b 4c 75 61 54`）。

**唯一完全未加密的源文件：`Data/PB/ProtoCMD.lua`**（明文 Lua，不是字节码）——
它直接给出了所有 opcode 的数值，是这次逆向的关键突破口。

字节码解析：`unluac` 的 GitHub/SourceForge 下载在服务器上拿到的都是 HTML 页面（代理拦截），
改用**字符串常量扫描**（提取连续可打印字节）即可定位函数名与调试字符串，足够用于协议反查。

### 17.2 关键发现一：EMovementMode 只有 4 个值

`Data/Config/Enum.luac` 偏移 289229：

```
MM_NONE
MM_WALK
MM_FLY
MM_SWIM_WATER
```

**没有 MM_CLIMB。** 这是 UE 引擎层的移动模式，攀爬不属于其中。
这就从源码层面解释了为什么移动包里始终看不到攀爬枚举。

### 17.3 关键发现二：SceneMoveType 顺序与我提取的 all.pb 一致

`Data/PB/ProtoEnum.luac` 偏移 514562 起，严格按字母顺序列出：

```
SMT_NONE  SMT_GROUND_STATIC  SMT_GROUND_MOVE  SMT_GROUND_SPURT
SMT_FLY_UP  SMT_FLY_DOWN  SMT_FLY_GLIDING  SMT_FLY_STATIC
SMT_SWIM_MOVE  SMT_SWIM_SPURT  SMT_SWIM_STATIC
SMT_CLIMB_STATIC  SMT_CLIMB_MOVE  SMT_CLIMB_JUMP  SMT_CLIMB_WATER_JUMP
```

**这验证了我第 14 节的修正（4=FLY_UP, 5=FLY_DOWN, 6=FLY_GLIDING, 7=FLY_STATIC）是对的。**

### 17.4 关键发现三：真正的中文状态在 WorldPlayerStatusType

`ProtoEnum.luac` 偏移 516435，共 27 个成员：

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
22 WPST_CLIMB               攀爬  ★
23 WPST_CLIMB_DASH          攀爬冲刺
24 WPST_EXPOSED
25 WPST_RIDEALL
26 WPST_RIDEALL_ABILITY
```

**攀爬在这里，是第 22 号。** 这才是判断角色状态的正解。

### 17.5 协议：0x0159 ZoneSceneSyncPlayerStatusReq

`Data/PB/ProtoCMD.lua` 明文：

```lua
ZONE_SCENE_SYNC_PLAYER_STATUS_REQ = 345   -- 0x0159 客户端上报
ZONE_SCENE_SYNC_PLAYER_STATUS_RSP = 346   -- 0x015a 服务端回应
ZONE_SCENE_SYNC_PLAYER_STATUS_PRE_CHECK_REQ = 6370
ZONE_SCENE_SYNC_PLAYER_STATUS_PRE_CHECK_RSP = 6371
```

protobuf 定义（从 `all.pb` 偏移 1010936 提取）：

```protobuf
message ZoneSceneSyncPlayerStatusReq {
  uint64 time_stamp = 1;
  int32  status     = 2;
  int32  op_code    = 3;
  int32  sub_status = 4;
  bool   is_normal_remove = 6;
  PlayerStatusCustomParams custom_status_param = 7;
  repeated PlayerStatusSyncInfo sync_status_info_list = 8;
}
```

**实测的真实嵌套结构**（56 个真实包验证）：

```
f1 = time_stamp (uint64)            例: 1796491114130
f8 = repeated PlayerStatusSyncInfo:
     f1 = 状态 id / 实例号           例: 27, 26
     f2 = status (WorldPlayerStatusType)  例: 5=LANDED, 9=GLIDING_ASCENDING
     f3 = op_code (WPST_OpCode)      例: 1=OVERRIDE, 0=NONE
     f5 = 附加参数(bytes)
```

**注意：状态列表是 `f8` 里的 repeated 子消息，不是顶层字段。**
按顶层解析会得到错的 status（因为 f2/f3 在子消息里语义不同）。

### 17.6 WPST_OpCode（增删式状态维护）

```
0  WPST_OPCODE_NONE
1  WPST_OPCODE_OVERRIDE     覆盖
2  WPST_OPCODE_MAINTAIN     维持
3  WPST_OPCODE_BLOCK        阻断（不允许进入该状态）
4  WPST_OPCODE_ADD          进入
5  WPST_OPCODE_REMOVE       退出
6  WPST_OPCODE_RECOVER      恢复
7  WPST_OPCODE_REQUIRE      前置要求
8  WPST_OPCODE_REFRESH      刷新
9  WPST_OPCODE_SERVER_ADD
10 WPST_OPCODE_SERVER_REMOVE
11 WPST_OPCODE_SERVER_REFRESH
```

**状态是增删式维护的**：进入攀爬发 `ADD`，退出发 `REMOVE`，不需要每帧上报。
服务端只需维护「当前活跃状态集合」。

### 17.7 攀爬组件的源码证据

`NewRoco/Modules/Core/Scene/Component/ClimbComponent.luac`：

```
状态:   None / Climbing / CDing
方法:   OnVitalityOver        ← 体力耗尽时触发
        OnMovementModeChanged
        HasMove / IsInCD / CanClimb
        AdjustCamera         ← 攀爬时调整相机
属性:   viewObj.CharacterMovement.IsClimbing
        _state  _cdLeft  AdjustCameraCD
事件:   ON_UPDATE_VITALITY_COST   ← 攀爬消耗体力
        PLAYER_MOVEMENT_MODE_CHANGE
挂载:   ProtoEnum.WorldPlayerStatusType.WPST_CLIMB
```

**`OnVitalityOver` + `ON_UPDATE_VITALITY_COST` 证实攀爬持续消耗体力**，
与 YG 的描述一致。

### 17.8 移动组件的上报逻辑

`MovementComponent.luac` 的调试字符串：

```
[DebugMove1P][MovementComponent] OnMovementModeChanged, MoveMode:
CustomMode:
PreMoveMode  CurMoveMode  PreCustomMode  CurCustomMode  isRiding
[DebugMove1P]DoSendMoveReq:(%d),RideMove(%d),Pos(%d,%d,%d),Rot(%d,%d,%d),MovementMode(%d)
[DebugMove1P]DoSendMoveReq#2:(%d),MatePos(%d,%d,%d),MateRot(%d,%d,%d),MateMoveMode(%d)
```

`ReplicateMovementComponent.luac`：

```
[DebugMove3P]PushToNativeMovementComponent#0:(%d),RideMove(%d),MainQueue(%d),RideQueue(%d),...
```

**`MoveMode` 与 `CustomMode` 是两个并列字段**，各有 `Pre/Cur` 状态跟踪——
证实 `custom_mode(field 7)` 是独立的飞行子模式，不是冗余。

**`MainQueue` / `RideQueue` 是两条独立队列**，主角色与坐骑分别上报，
这解释了 `mate_move_mode(field 20)` 的用途。

### 17.9 下一步：用 WPST 替代速度推断

当前实现（靠推断）：

```go
f6=6 + z>30    → 飞行·上升
f6=6 + z<-200  → 坠落
f6=3 + z<-200  → 坠落
```

改造后（读协议状态）：

```go
WPST_CLIMB(22)             → 攀爬
WPST_CLIMB_DASH(23)        → 攀爬冲刺
WPST_GLIDING(1)            → 滑翔
WPST_GLIDING_ASCENDING(9)  → 滑翔上升
WPST_FALLING(3)            → 下落
WPST_LANDING(4)/LANDED(5)  → 落地
WPST_RIDING(0)             → 乘骑
WPST_CROUCHING(12)         → 蹲伏
WPST_AIMTHROWING(11)       → 瞄准投掷
```

**能覆盖之前完全无法识别的状态**：攀爬、蹲伏、瞄准投掷、气球上升。

### 17.10 已验证与未验证

**已验证（56 包实测）**：

```
LANDED            OVERRIDE   33
GLIDING_ASCENDING OVERRIDE   32
SLIDING           OVERRIDE    6
SLIDING           NONE        5
```

时间戳、status、op_code 三个字段解析全部正确。

**未验证**：

- `WPST_CLIMB(22)` 未在实测中出现（抓包窗口与 YG 爬墙时间错开）
- `WPST_FALLING(3)`、`WPST_RIDING(0)` 也未出现
- 需再抓一次爬墙 / 坠落 / 上坐骑的数据确认


## 18. 位置持久化与部署陷阱（2026-12-06）

### 18.1 三个叠加故障

YG 报「无法识别乘骑状态」，排查发现是三个问题叠加：

| # | 问题 | 证据 | 修法 |
|---|---|---|---|
| 1 | 部署的是旧二进制 | `strings /opt/rocom/rocom-capture \| grep -c speedZ` = 0，文件时间 17:05 而服务 17:14 启动 | 重新构建并验证二进制内含新字段 |
| 2 | `omitempty` 隐藏零值字段 | API 返回里完全没有 `speedZ`/`customMode` | 去掉 `omitempty`，让前端能区分「字段缺失」与「值为 0」 |
| 3 | 位置只有内存缓存 | `lastPos` 在 `internal/pipeline/pipeline.go` 是纯内存 map，`internal/store/` 无任何位置持久化 | 新增 `position_snapshot` 表 + 启动预热 |

**问题 3 是根本原因**：服务重启后 `hasPosition` 长期为 false，而客户端静止时不发 `0x0133`
（实测站立 41 秒内 0 个移动包），所以 `riding` 永远没有数据源。

### 18.2 位置快照表

```sql
CREATE TABLE IF NOT EXISTS position_snapshot(
  account TEXT PRIMARY KEY,   -- 每账号一行，只留最新
  payload TEXT NOT NULL,      -- 位置 map 的 JSON
  updated_at INTEGER NOT NULL
);
```

**为什么 payload 存 JSON 而不是建列**：位置字段随协议解析演进会变化
（这轮就新增了 `speedZ`、`customMode`），建列意味着每次加字段都要改表结构。

写入点：`internal/pipeline/position.go` 的 `pushPos`，紧跟 `p.acct(acc).lastPos = pos` 之后。
预热点：`internal/pipeline/pipeline.go` 的 `New()`，与 `LoadSessionAccounts` / `LoadSessionScenes` 并列。

```go
// 时限 7 天：太久远的位置回显反而误导。
if saved := st.LoadPositions(7 * 24 * time.Hour); saved != nil {
    for acc, pl := range saved {
        p.acct(acc).lastPos = pl
    }
}
```

### 18.3 验证

```
重启前: x=442346 y=667989 z=1265 moveMode=6
重启后: x=442346 y=667989 z=1265 moveMode=6   ← 完全一致
hasPosition = true（无需客户端再发移动包）
```

### 18.4 教训：部署必须验证二进制内容

**这次踩的坑**：`_dzf.sh` 报告 `BUILD_OK / active`，但实际跑的是旧文件。

原因是脚本里 `go build -o /tmp/zf` 后 `scp /tmp/zf`，而构建失败时 `/tmp/zf` 会保留上次的旧文件，
`set -e` 只在命令返回非零时退出，`go build` 失败但被 `head -8` 吞掉了退出码（管道最后一个命令是 head）。

**正确做法**：

```bash
# 1. 先删旧产物
rm -f /tmp/rf
# 2. 构建并检查退出码（不要管道到 head）
go build -o /tmp/rf ./cmd/rocom-capture || exit 1
# 3. 验证新字段确实在二进制里
strings /tmp/rf | grep -c "speedZ"
# 4. 部署后再验证线上二进制
ssh ... "strings /opt/rocom/rocom-capture | grep -c speedZ"
```

**注意 `strings` 对中文无效**：`strings /tmp/rf | grep -c "乘骑·飞行"` 恒为 0，
因为 `strings` 默认只提取 ASCII 可打印序列。中文要用 `grep -a` 直接搜二进制：

```bash
grep -ac "乘骑·飞行" /tmp/rf
```

### 18.5 攀爬仍未抓到

87 个 `0x0159` 状态包、127 条记录，全部是：

```
GLIDING_ASCENDING OVERRIDE  54
LANDED            OVERRIDE  53
SLIDING           NONE      10
SLIDING           OVERRIDE  10
```

**一条 `CLIMB` 都没有。** 两种可能：

1. 攀爬时客户端不发 `0x0159`（纯本地表现，`ClimbComponent.IsClimbing` 只在本机生效）
2. 抓包窗口与爬墙时间再次错开

若再抓一次仍无 `CLIMB`，则放弃协议级识别，改用间接推断：
**贴墙 + 速度极低 + 高度持续上升 + 水平位移为 0**。


## 19. 乘骑识别：ride_move 是每帧快照，会高频翻转（2026-12-06）

### 19.1 现象

YG 骑乘时 API 返回 `riding:false`，但速度明显是乘骑速度（740cm/s，步行 120/跑步 420/冲刺 610）。

### 19.2 protobuf 定义确认

从 `all.pb` 偏移 1010134 提取的 `ZoneSceneMoveReq` 完整定义：

```protobuf
message ZoneSceneMoveReq {
  uint64   time_stamp       = 1;   // varint
  Position to_pos           = 2;   // bytes
  Position to_rot           = 3;   // bytes
  Position speed            = 4;   // bytes
  Position acceleration     = 5;   // bytes
  int32    move_mode        = 6;   // varint
  int32    custom_mode      = 7;   // varint
  bool     stop_move        = 8;   // varint
  repeated MoveSegmentInfo move_seg_list = 12;
  uint64   platform_actor_id = 14;
  Position ctrl_rot         = 15;
  int32    scene_cfg_id     = 17;
  bool     ride_move        = 18;  // ← bool!
  Point    mate_point       = 19;
  int32    mate_move_mode   = 20;
}
```

**字段号 18 是对的，`ride_move` 确实是 `bool`。**

### 19.3 根因：不是解析错误，是采样窗口太窄

175 个移动包的时序分析（相对时间戳）：

```
#    ts(ms)  mode f7 f8 ride   stop  speed  z
45   155     1    0  1  false  1     0      0
48   170     1    0  1  true   1     0      0   ← 开始骑乘
53   219     1    0  1  false  1     0      0   ← 翻转
55   224     1    0  1  true   1     0      0   ← 又翻转
57   225     1    0  1  false  1     0      0
59   225     1    0  1  true   1     0      0
61   226     1    0  1  false  1     0      0
63   226     1    0  1  true   1     0      0
65   227     1    0  1  false  1     0      0
67   227     1    0  1  true   1     0      0
...（持续到 #89）
```

**`ride` 在骑乘期间以 1-2ms 的间隔反复 true/false 翻转，而 `speed` 恒为 0、`stop` 恒为 1。**

API 只取最后一条位置快照，所以随机落在 `false` 那一帧上。

### 19.4 修复：窗口判定

「乘骑」语义上是一个**持续状态**，不是瞬时动作，所以不能单帧采样：

```go
// internal/pipeline/ride_state.go
const rideWindow = 2 * time.Second

func (p *Pipeline) ridingActive(acc string, rideNow bool, t time.Time) bool {
    if acc == "" { return rideNow }
    cs := p.acct(acc)
    nowMs := t.UnixMilli()
    if rideNow {
        cs.rideSeenAt = nowMs    // 记录最近一次 true
        return true
    }
    if cs.rideSeenAt == 0 { return false }
    return nowMs-cs.rideSeenAt <= rideWindow.Milliseconds()
}
```

**窗口取 2 秒**：比翻转周期（1-2ms）大三个数量级，又足够短能在下坐骑后迅速回落。

`acctState` 新增 `rideSeenAt int64` 字段记录最近一次 true 的时刻。

### 19.5 之前的误判与纠正

**2094 包那次的错误结论**：

```
mode 1 ride=1  1532 包  速度中位 939   →  我判定 ride=1 是乘骑
mode 1 ride=0   422 包  速度中位 0
```

看到「ride=1 的都很快」就断定 ride=1 是乘骑。**这是相关性误判为因果**——
真正的解释是：那批数据里 ride=1 与「正在移动」恰好重合，但 ride 本身是每帧快照，
翻转后的采样结果与速度没有稳定对应关系。

### 19.6 教训

1. **协议字段是「每帧快照」还是「状态位」，必须先看时序再定实现。**
   单帧采样 + 高频翻转 = 随机结果。
2. **「相关不等于因果」在协议逆向里尤其致命。** 两个字段同时变化不代表有因果关系，
   必须找到赋值处的源码或做对照实验。
3. **验证时要看完整时序，不能只看聚合统计。** 聚合把 `true/false` 翻转平均掉了，
   反而看不出问题。


### 19.7 最终验证（2026-12-06 02:20）

99 个真实移动包的时序（YG 手动按 R 骑乘）：

```
#    ts(ms)  mode f7 f8 ride   stop  speed  z
53   55       3   0  0  false  0     0      863
56   55       1   0  1  false  1     0      0     [mode变化]
58   55       1   0  1  true   1     0      0     [RIDE变化]
60   56       1   0  1  false  1     0      0
63   57       1   0  1  true   1     0      0
65   57       3   0  0  true   0     0      874   ← 移动中也 true
66   58       3   0  0  false  0     0      874
72   61       1   0  1  true   1     0      0
76   62       1   0  1  true   1     0      0
...
```

```
ride=1: 39 包（其中 stop=37）
ride=0: 60 包（其中 stop=52）
```

**关键：`#65` 是 `mode=3` + `z=874`（移动中）且 `ride=true`** —— 推翻了「ride 只在静止时上报」的假设。
`ride_move` 就是乘骑标志，只是高频翻转。

### 19.8 API 验证

```
[00s] riding=True  mode=1  speed=0  hb=591
[05s] riding=True  mode=1  speed=0  hb=2838
[10s] riding=True  mode=1  speed=0  hb=2084
...
[45s] riding=True  mode=1  speed=0  hb=2631
```

**`riding=True` 稳定保持 45 秒，心跳持续更新（591~2838ms），不是缓存残留。**

### 19.9 游戏输入限制（重要）

YG 明确指出：**该游戏不支持任何键鼠模拟，操作只能通过手柄映射和触控。**

实测确认：

| 输入方式 | 结果 |
|---|---|
| 手柄 start 键（pad 服务注入） | ✅ 有效（场景从「大世界」切到「地图」） |
| 手柄 x 键 | ❌ 不是乘骑键（只在已乘骑时用于取消） |
| 键盘 SendInput R 键 | ❌ 完全无效 |

**所以自动化操作必须走 pad 服务的手柄映射，键盘注入这条路走不通。**
乘骑的手柄对应键需要从 pad 映射配置或实测确认。

### 19.10 完整链路（现已全部打通）

```
客户端 0x0133 移动包
  ↓  field 18 (ride_move, bool)
  ↓  proto3: false 不写入 → 缺失即 false
rideSeenAt 窗口（2 秒）
  ↓  翻转周期 1-2ms，窗口内必有一次 true
pos["riding"] = true
  ↓
API /api/script/position → riding: true
  ↓
前端角色页显示「乘骑」
```


### 19.11 精确规律：每 2 帧交替上报（172 包分析）

**连续段长度分布：**

```
长度 2 : 42 次   ← 主峰
长度 3 : 14 次
长度 4 :  2 次
长度 5 :  2 次
长度 6 :  2 次
长度 7 :  1 次
长度 9 :  1 次
```

**ride 序列（前 60 包，按出现顺序）：**

```
000110000000001100110011001100110011001100110011001110000011
                 ↑ 从这里开始稳定的 0011 交替
```

**这不是随机采样，是固定的 2-2 交替模式（`0011 0011 0011...`）。**

最可能的解释：主角色与坐骑实体**交替上报**，两个 actor 轮流占用同一个
`ZoneSceneMoveReq` 通道，各自的 `ride_move` 值不同。

### 19.12 ride 与 stop 完全独立

```
           stop=1   stop=0
ride=1       67       2
ride=0       93      10
```

`stop=1`（静止）时 `ride` 有真有假，说明两者无相关性。
**`ride_move` 是纯粹的乘骑标志**，只是被交替上报机制污染了采样。

### 19.13 窗口判定的最终验证

20 次连续采样（1.5 秒间隔，客户端正在乘骑）：

```
[00] riding=True  hb=893
[01] riding=True  hb=2620
[02] riding=True  hb=1359
[03] riding=True  hb=90
[04] riding=True  hb=1818
[05] riding=True  hb=540
[06] riding=True  hb=2261
[07] riding=True  hb=998
[08] riding=True  hb=2719
[09] riding=True  hb=1377
[10] riding=True  hb=116
[11] riding=True  hb=1848
[12] riding=True  hb=579
[13] riding=True  hb=2301
[14] riding=True  hb=1030
[15] riding=True  hb=2753
[16] riding=True  hb=1430
[17] riding=True  hb=179
[18] riding=True  hb=1903
[19] riding=True  hb=645

true=20  false=0
```

**心跳在 90~2753ms 波动（实时数据），`riding` 零抖动。**

对比：

| 方案 | 正确率 |
|---|---|
| 单帧采样 | ~50%（`0011` 交替，随机落在 false） |
| 2 秒窗口 | 100%（窗口内必含 true） |

### 19.14 顺带发现：分析工具的 uint64 下溢

`seq` 工具用 `(r.ts - base) / 1000` 算相对时间，遇到 `r.ts < base`（包乱序或时钟回退）
会下溢成 `18446742277215487` 这样的巨大值。

**同样的风险在服务端也存在**，`internal/scene/parse.go` 的 `SegSpan()` 已经处理过这个问题：

```go
// 两个 uint64 相减：move_seg_list 无顺序保证，服务器时钟也可能回绕，
// 直接相减会下溢出成巨大正数（约 1.8e16 秒），恒 >= minSegSpan，
// 结果是把乱序点当成真实轨迹回放，前端箭头乱跳。
if last < first {
    return 0
}
```

**教训：任何 uint64 时间戳相减都要先判大小。**


## 20. 手柄映射实测确认与乘骑自动化验证（2026-12-06）

### 20.1 时区修正

222/223 原本是 `Etc/UTC`，日志与 pcap 文件名都是 UTC 时间，
排查时经常与北京时间差 8 小时导致误判「时间对不上」。

```bash
timedatectl set-timezone Asia/Shanghai
```

改后：`Sun Dec  6 02:17:43 CST 2026`（+0800）。
**注意：改时区不改系统时钟，历史 pcap 文件名仍是 UTC，无法追溯。**

### 20.2 游戏输入层的真相

从 `Content/Input/Mappings/IMC_PlayerAbilityOnPet.json`（乘骑状态映射）提取：

```json
{"Action": "IA_AbilitySlotPerceptionStart", "Key": {"KeyName": "R"}, "Triggers": "InputTriggerPressed"}
{"Action": "IA_AbilitySlotPerceptionEnd",   "Key": {"KeyName": "R"}, "Triggers": "InputTriggerReleased"}
{"Action": "IA_CanelRideAbility",           "Key": {"KeyName": "X"}, "Triggers": "InputTriggerReleased"}
```

该文件全部 `KeyName`：

```
R, R, X, LeftShift, RightMouseButton, LeftShift, RightMouseButton,
X, R, SpaceBar, R, R, R, C, SpaceBar, C, C, SpaceBar, LeftShift
```

**`grep -c "Gamepad"` = 0 —— 整个文件一个手柄键都没有。**

**结论：游戏的输入层只认键盘/鼠标。** 手柄必须经 WeGame 的 `pad_map` 转成键盘事件才能被游戏读到。

### 20.3 实测的手柄映射（YG 确认）

| 手柄操作 | 转换后键盘键 | 游戏动作 |
|---|---|---|
| **单击 Y（~120ms）** | **R** | **乘骑** |
| **长按 Y（~1000ms）** | **X** | **取消乘骑** |
| 长按 LT | 轮盘菜单 | 快捷功能 |

**注意：`AUTOMATION.md` 里的旧表格写 `Y → R`、`X → F`，与实测不符，以本节为准。**

### 20.4 自动化验证结果

用 pad 服务（`POST /pad/press {"keys":"y","ms":N}`）测试：

```
初始              riding=True    ← YG 手动乘骑中
长按 Y 1000ms     riding=False   ← 取消乘骑成功
单击 Y 120ms      riding=True    ← 重新乘骑成功
```

**三次状态切换全部符合预期，响应延迟 < 3 秒（含 2 秒窗口生效时间）。**

### 20.5 完整链路（现已全部打通并可自动化）

```
PAD 服务 POST /pad/press {"keys":"y","ms":120|1000}
  ↓ XInput 虚拟手柄事件
  ↓ WeGame pad_map_tool64.dll
  ↓ 键盘事件 R (120ms) / X (1000ms)
  ↓ 游戏 IMC_PlayerAbilityOnPet 映射
  ↓ IA_AbilitySlotPerceptionStart / IA_CanelRideAbility
  ↓ 客户端发 0x0133 ride_move(field 18, bool)
  ↓ 服务端 2 秒窗口判定 (internal/pipeline/ride_state.go)
  ↓ GET /api/script/position → "riding": true/false
```

**这是第一条完整验证的「抓包判断 + 手柄执行」闭环。**

### 20.6 自动化脚本要点

```python
def pad_press(key, ms):
    req = urllib.request.Request("http://127.0.0.1:8765/pad/press",
        data=json.dumps({"keys": key, "ms": ms}).encode(),
        headers={"Content-Type": "application/json"}, method="POST")
    urllib.request.urlopen(req, timeout=ms/1000 + 8)

# 乘骑
pad_press("y", 120)
# 取消乘骑
pad_press("y", 1000)
```

**关键：时长必须区分。** 120ms 被识别为单击，1000ms 被识别为长按。
中间值（如 200-500ms）行为不确定，不要用。


## 21. 手柄按键映射：完整重新解析（2026-12-06）

### 21.1 关键认知：游戏只认键盘，手柄靠 WeGame 转换

`IMC_PlayerAbilityOnPet.json`（乘骑状态映射）里所有 `KeyName` 全是键盘键：

```
R, R, X, LeftShift, RightMouseButton, LeftShift, RightMouseButton,
X, R, SpaceBar, R, R, R, C, SpaceBar, C, C, SpaceBar, LeftShift
```

`grep -c "Gamepad"` = **0**。但全部 111 个 IMC 文件里，有 **10 个**含 Gamepad 定义：

```
IMC_PlayerControll.json      14 条
IMC_MainUIDefault.json       84 条
IMC_MapUI.json               16 条
IMC_VirtualCursor.json        7 条
IMC_Common_Gamepad.json       2 条
IMC_Gamepad_Any.json          4 条
IMC_BagUI / IMC_CommonTips / IMC_GrassBadgeMain / IMC_MainInnerUI
```

**所以游戏原生也读 XInput**，只是大世界的能力键（乘骑/攀爬/冲刺）只在键盘上下文里绑定。
WeGame 做的事：把 XInput 事件转成键盘事件，喂给游戏的键盘映射层。

### 21.2 大世界（IMC_PlayerControll + IMC_PlayerAbilityNormal）

**移动与视角（原生手柄）**：

| 手柄 | 游戏 Action | 说明 |
|---|---|---|
| `Gamepad_Left2D` | `IA_Move` | 左摇杆移动（SwizzleAxis） |
| `Gamepad_Right2D` | `IA_LookAt` | 右摇杆视角 |
| `Gamepad_RightX/Y` | `IA_VirtualCursorLookRight/Up` | 虚拟光标视角 |
| `Gamepad_LeftShoulder` | `IA_AdjustMove` | 松开触发（Negate） |
| `Gamepad_RightShoulder` | `IA_AdjustTurn` | 松开触发 |
| `Gamepad_LeftThumbstick` | `IA_Eject` | L3 按下 |
| `Gamepad_LeftTriggerAxis` | `IA_Move` | LT（Negate + Swizzle） |
| `Gamepad_RightTriggerAxis` | `IA_Move` | RT（Swizzle） |

**能力键（键盘上下文，WeGame 转换）** —— 来自 `IMC_PlayerAbilityNormal` 与 `IMC_PlayerAbilityAll`：

| 键盘键 | 游戏 Action | 触发方式 | 用途 |
|---|---|---|---|
| **R** | `IA_AbilitySlotOnPet` | Released | **乘骑** |
| **X** | `IA_CanelRideAbility` | Released | **取消乘骑** |
| SpaceBar | `IA_AbilitySlotJump` | Pressed | 跳跃 |
| LeftControl | `IA_ChangeWalkRun` | **DoubleClick** | 走/跑切换 |
| LeftShift | `IA_PlayerDashStart_Normal` | Pressed | 冲刺开始 |
| RightMouseButton | `IA_PlayerDashStart_Normal` | Pressed | 冲刺（备用） |
| C | `IA_AbilitySlotCrouch` | Pressed | 蹲伏 |
| C | `IA_AbilitySlotSeed` | Pressed/Released | 种子技能 |
| Z | `IA_AbilitySlotHandHold` | Pressed | 牵手 |
| R | `IA_AbilitySlotOnPetStart` | Pressed | 乘骑（按下瞬间） |
| R | `IA_AbilitySlotOffPetStart` | Pressed | 下乘骑（按下瞬间） |

**爬墙状态（`_Climb` 上下文）**：

| 键盘键 | Action | 用途 |
|---|---|---|
| SpaceBar | `IA_PlayerClimbJumpStart_Climb` | 攀爬跳跃 |
| X | `IA_ExitClimbing_ClimbStart` | 退出攀爬 |

**飞行状态（`_OnPet` / `_Sky` 上下文）**：

| 键盘键 | Action | 用途 |
|---|---|---|
| LeftShift / RightMouseButton | `IA_PetRiddingSkillStart_OnPet` | 坐骑技能 |
| SpaceBar | `IA_SkyPetRiddingSkillStart_OnPet` | 空中坐骑技能 |
| LeftShift | `IA_AbilitySlot_SecondMainStart_Sky` | 空中副武器 |

### 21.3 地图（IMC_MapUI，16 条）

| 输入 | 游戏 Action | 触发 | 说明 |
|---|---|---|---|
| `Gamepad_LeftY` | `IA_VirtualCursorMoveForward` | Negate | 虚拟光标前后 |
| `Gamepad_LeftX` | `IA_VirtualCursorMoveRight` | — | 虚拟光标左右 |
| `Gamepad_FaceButton_Bottom` | `IA_VirtualCursorConfirm` | — | 确认（A） |
| **Up** | `IA_MapMoveUp` | **Pressed** | **向上移图** ★ |
| **Down** | `IA_MapMoveDown` | **Pressed** | **向下移图** ★ |
| **Left** | `IA_MapMoveLeft` | **Pressed** | **向左移图** ★ |
| **Right** | `IA_MapMoveRight` | **Pressed** | **向右移图** ★ |
| Up/Down/Left/Right | `IA_MapMove*Stop` | **Released** | **松开停止** ★ |
| Escape | `IA_CloseMapUI` | Released | 关地图 |
| M | `IA_CloseMapQuick` | Released | 快速关地图 |
| MouseScrollUp/Down | `IA_MapScaleUp/Down` | NRCAdd | 缩放 |

**关键发现：方向键移图是 Pressed/Released 成对绑定**，
所以按住方向键 = 持续移图，松开 = `IA_MapMove*Stop` 停止。

YG 的实测结论：**移图速度固定，与缩放无关**；移动方式是以**游戏窗口中心为锚点**，
方向键把地图沿边缘方向推进一圈，能画出矩形轨迹。

### 21.4 虚拟光标（IMC_VirtualCursor，7 条）

| 输入 | Action |
|---|---|
| `Gamepad_RightX/Y` | `IA_VirtualCursorLookRight/Up` |
| `Gamepad_FaceButton_Bottom` | `IA_VirtualCursorConfirm` / `...Release` |
| `Gamepad_LeftY/X` | `IA_VirtualCursorMoveForward/Right` |
| `Gamepad_FaceButton_Right` | `IA_VirtualCursorEsc` |

### 21.5 通用返回（IMC_Common_Gamepad）

| 输入 | Action | 触发 |
|---|---|---|
| `Gamepad_FaceButton_Right` | `IA_Common_Focus_Back` | Released |
| Escape | `IA_Common_Focus_Back` | Released |

**`Gamepad_FaceButton_Right` = B 键 = 通用返回**（在所有 UI 里都能弹回上一层）。

### 21.6 任意键映射（IMC_Gamepad_Any，4 条）

```
Gamepad_FaceButton_Bottom (A) → IA_Gamepad_Any (Released)
Gamepad_FaceButton_Right  (B) → IA_Gamepad_Any (Released)
Gamepad_FaceButton_Left   (X) → IA_Gamepad_Any (Released)
Gamepad_FaceButton_Top    (Y) → IA_Gamepad_Any (Released)
```

**四个面键都绑定到 `IA_Gamepad_Any`**，用于「按任意键继续」类提示。

### 21.7 触发类型（Triggers）语义

从映射文件里出现的 Trigger 类名归纳：

| Trigger | 语义 | 典型用途 |
|---|---|---|
| `InputTriggerPressed` | 按下瞬间触发一次 | 跳跃、冲刺开始 |
| `InputTriggerReleased` | 松开瞬间触发一次 | 乘骑、取消、返回 |
| `InputTriggerDoubleClick` | 双击 | 走/跑切换（`LeftControl`） |
| `InputTriggerDown` | 按住期间持续 | 移图（与 Stop 配对） |
| `NRCAdd` | 累积（滚动量） | 地图缩放 |

**乘骑的 Y 键之所以区分单击/长按，就是 WeGame 在中间层做的时长判定**：

```
单击 Y (~120ms)  → 键盘 R (Pressed+Released) → IA_AbilitySlotOnPet → 乘骑
长按 Y (~1000ms) → 键盘 X (Pressed+Released) → IA_CanelRideAbility → 取消乘骑
```

### 21.8 WeGame 侧的高级特性（YG 说明）

**以下由 WeGame 映射层实现，不在这 111 个 IMC 文件里**（IMC 是游戏原生映射）：

| 特性 | 说明 |
|---|---|
| **循环组（Cycle Group）** | 一组按键循环切换（如轮盘翻页） |
| **径向菜单（Radial Menu）** | LT 长按唤出 8 项轮盘 |
| **组合键（Chorded）** | 先长按前导键，再按触发键 |
| **摇杆死区** | 0.15（可配） |
| **摇杆灵敏度** | 0.2（可配） |
| **摇杆曲线** | 1（可配） |

**摇杆参数的实际含义**：

```
死区 0.15     → 摇杆偏移量 < 15% 时视为不输入（防漂移）
灵敏度 0.2    → 输入到输出的增益系数（0.2 = 最大速度的 20%）
曲线 1        → 响应曲线形状（1 = 线性；>1 加速曲线，<1 减速曲线）
```

**自动化影响**：本地 pad 服务注入的摇杆值要**先过这三个参数**才等价于真人操作。
例如想让角色以 50% 速度移动，注入值应是 `0.5 / 0.2 = 2.5`（超出满量程，
说明灵敏度 0.2 下 20% 输入就到最大速度）。


## 22. WeGame 手柄映射权威版（来源：`mapping_full.txt`）

**这是真正的第一层映射。** 之前第 21 节只挖了游戏侧 IMC，缺了这一层。

源文件：`D:\Portable\wegame-pad-analysis\mapping_full.txt`（233 行，2026-11 提取）

### 22.1 完整链路（两层映射，任一层错都无效）

```
物理手柄（rkc pad 服务注入的 XInput）
  ↓  【第一层】WeGame 映射 — mapping_full.txt，按 13 个场景切换
键盘/鼠标事件（R / X / Space / M …）
  ↓  【第二层】UE Enhanced Input IMC — 111 个 IMC_*.json，按 UI 上下文切换
InputAction（IA_AbilitySlotOnPet / IA_CanelRideAbility …）
  ↓
游戏动作
```

### 22.2 13 个 WeGame 场景

```
id=0   BigWorld          大世界
id=1   BigWorldHome      家园室内
id=2   Photo             拍照
id=3   PhotoBigWorld     拍照-大世界
id=4   RPAction          互动轮盘
id=5   Map               地图
id=6   HomeDecoration    家园装修
id=7   BattleSkill       战斗-技能
id=8   BattleChange      战斗-换宠
id=9   BattleCapture     战斗-捕捉
id=10  BattleBackpack    战斗-背包
id=11  Dialogue          剧情对话
id=12  PureMouse         纯鼠标
```

### 22.3 大世界（BigWorld）—— 最常用

| 手柄 | 单击 | 长按 |
|---|---|---|
| **South (A)** | **Space**（跳跃/交互/采集） | — |
| **East (B)** | **RButton**（右键） | — |
| **West (X)** | **F**（拾取） | **WheelDown**（滚轮下） |
| **North (Y)** | **R**（乘骑） | **X**（取消乘骑）★ |
| DPadUp | cycle_prev（切换精灵组） | — |
| DPadDown | cycle_next（切换精灵组） | — |
| DPadLeft | Q | — |
| DPadRight | E | — |
| RB | V | — |
| **LT** | — | **radial_menu**（大世界轮盘，8 项） |
| RT | LButton（左键） | — |
| **Start** | **M**（开地图） | **Tab**（背包） |
| Back | Escape | — |
| L3 | G | — |
| R3 | C（蹲伏） | — |

**组合键（ChordedPress，需先长按前导键再按）**：

```
West  (X) → F9
North (Y) → F10
South (A) → F11
East  (B) → F12
```

**摇杆参数**：

```
left_stick : mode=WASD  deadzone=0.15  sens=None  exp=None
right_stick: mode=Mouse deadzone=0.15  sens=0.2   exp=1
```

### 22.4 地图（Map）

| 手柄 | 单击 | 长按 |
|---|---|---|
| South (A) | **LButton**（虚拟光标确认） | — |
| East (B) | Escape（关地图） | — |
| LT | — | **WheelUp**（放大） |
| RT | — | **WheelDown**（缩小） |

**摇杆参数（注意：与其它场景不同）**：

```
left_stick : mode=Mouse  deadzone=0.15  sens=0.2  exp=1
right_stick: mode=Arrows deadzone=0.15  sens=None exp=None   ← 方向键！
```

**关键：地图里右摇杆 = 方向键（`mode=Arrows`）**。
这与 YG 的实测一致：方向键移图，速度固定、与缩放无关，
以游戏窗口中心为锚点沿边缘推进，能画出矩形轨迹。

### 22.5 战斗（BattleSkill / BattleChange / BattleCapture / BattleBackpack）

| 手柄 | 映射 | 用途 |
|---|---|---|
| South (A) | LButton | 确认 |
| East (B) | **Escape** | **逃跑** |
| West (X) | Space | 跳跃/闪避 |
| North (Y) | X | 捕获/更多 |
| DPadUp/Down/Left/Right | 1 / 3 / 4 / 2 | 技能 1-4 |
| LB / RB | cycle_prev / cycle_next | 切换战斗行为 |
| LT / RT | 5 / 6 | 技能 5-6 |
| Start | Tab | 背包 |
| Back | Enter | 确认 |
| L3 | T | 换宠 |
| R3 | Z | — |

```
left_stick : mode=Mouse  deadzone=0.15  sens=0.2  exp=1
right_stick: mode=Scroll deadzone=0.15  sens=0.1  exp=0.5  drive=y
```

### 22.6 循环组（Cycle Group，4 个）

按一次切换下一项：

| 名称 | 项目 |
|---|---|
| 切换精灵 | `1 2 3 4 5 6` |
| 切换战斗行为 | `Q W E R` |
| 切换拍照/大世界模式 | `T Y` |
| 相机模式 | `1 2 3` |

大世界里 DPadUp/Down 绑定的是「切换精灵」这个循环组（`cycle_prev` / `cycle_next`）。

### 22.7 轮盘菜单（Radial Menu，2 个）

**大世界菜单**：`stick=right deadzone=0.4 hold=300ms 项数=8`

| 方向项 | 映射键 |
|---|---|
| 赛季 | F1 |
| 活动 | F2 |
| 手册 | F3 |
| 图鉴 | F4 |
| 任务 | J |
| 精灵 | P |
| 拍照 | I |
| 时装 | K |

**家园菜单**：`stick=right deadzone=0.4 hold=300ms 项数=8`

| 方向项 | 映射键 |
|---|---|
| 家具图鉴 | F7 |
| 摆放家具 | F8 |
| 任务 | J |
| 精灵 | P |
| 背包 | B |
| 好友 | O |
| 拍照 | I |
| 时装 | K |

**唤出方式**：长按 LT（`radial_menu:...` LongPress）。
轮盘内部用**右摇杆**选择（`deadzone=0.4`，比平时大很多），`hold=300ms` 表示停留 300ms 才确认。

### 22.8 摇杆参数详解（YG 指出可配）

| 参数 | 大世界 | 地图 | 战斗 | 说明 |
|---|---|---|---|---|
| 左摇杆模式 | WASD | Mouse | Mouse | 左摇杆干什么 |
| 左摇杆死区 | 0.15 | 0.15 | 0.15 | 偏移 < 此值视为不动 |
| 右摇杆模式 | Mouse | **Arrows** | Scroll | 右摇杆干什么 |
| 右摇杆死区 | 0.15 | 0.15 | 0.15 | 同上 |
| 右摇杆灵敏度 | 0.2 | — | 0.1 | 增益系数 |
| 右摇杆曲线 | 1 | — | 0.5 | 响应曲线 |

**三个参数的实际含义**：

```
deadzone 0.15 → 摇杆偏移量 < 15% 时视为不输入（防漂移）
sens 0.2      → 输入到输出的增益系数（0.2 = 20% 输入就到满速）
exp 1         → 响应曲线指数（1 = 线性；<1 = 前段更灵敏；>1 = 后段加速）
```

**对自动化的影响**：本地 pad 服务注入的摇杆原始值要**先过这三个参数**才等价于真人操作。
例如大世界右摇杆 `sens=0.2`，注入 0.2 就到满量程；而地图右摇杆 `mode=Arrows` 且
`sens=None`（无灵敏度缩放），注入值直接映射到方向键的按下与否。

### 22.9 乘骑的双层映射完整路径

```
pad 服务 POST /pad/press {"keys":"y","ms":120}
  ↓ XInput Gamepad_FaceButton_Top (North/Y)
  ↓ 【WeGame BigWorld】North → R（单击）
  ↓ 键盘事件 R
  ↓ 【IMC_PlayerAbilityNormal】R → IA_AbilitySlotOnPet (Released)
  ↓ 游戏召唤坐骑
  ↓ 客户端发 0x0133 ride_move=true
  ↓ 【服务端】2 秒窗口判定
  ↓ GET /api/script/position → "riding": true
```

取消乘骑：

```
pad 服务 POST /pad/press {"keys":"y","ms":1000}
  ↓ XInput North 长按
  ↓ 【WeGame BigWorld】North → X（LongPress）
  ↓ 键盘事件 X
  ↓ 【IMC_PlayerAbilityOnPet】X → IA_CanelRideAbility (Released)
  ↓ 取消坐骑
```

**注意：R 和 X 的区分完全由 WeGame 的 `North → R / X(LongPress)` 决定，**
游戏侧只看到两个不同的键盘键。

### 22.10 重要：乘骑键随游戏状态变化（来自 INPUT_SYSTEM.md）

| 状态 | IMC | 键 | Trigger |
|---|---|---|---|
| **陆地** | `IMC_PlayerAbilityNormal` | **R** | Released |
| 水中 | `IMC_PlayerAbilityWater` | **E** | Pressed |
| 空中 | `IMC_PlayerAbilityAir` | **E** | Pressed |
| 攀爬 | `IMC_PlayerAbilityClimb` | **E** | Pressed |

**所以水/空/攀爬状态下按 R（手柄 Y）无效，要按 E（手柄 DPadRight）。**

自动化脚本必须先用抓包的 `moveMode` / `riding` 判断当前状态，再决定发哪个键。


## 23. 手柄映射权威来源：实际生效的 config.toml（2026-12-06）

### 23.1 配置文件位置（YG 提供并实测确认）

| 类型 | 路径 | 说明 |
|---|---|---|
| **总开关** | `D:\Software\WeGame\apps\Rail\Config\gamepad_setting.cfg` | 按 wegame_id 记录是否启用 |
| **场景映射表** | `E:\Games\洛克王国：世界(2002304)\rail_files\rail_gamepad_config\<wegame_id>\Xbox\config.toml` | 实际生效的映射 |

**总开关内容**（2026-12-06 02:29）：

```json
[{"mapping_setting":[{"active_device":{"stable_id":"xinput:0","type":"Xbox"},
  "enable_gamepad_mapping":true,"game_id":2002304}],"wegame_id":251955907},
 {"mapping_setting":[{"active_device":{"stable_id":"xinput:0","type":"Xbox"},
  "enable_gamepad_mapping":true,"game_id":2002304}],"wegame_id":2189671243}]
```

两个账号都 `enable_gamepad_mapping: true`，设备 `xinput:0`（Xbox）。

### 23.2 与旧快照 `mapping_full.txt` 的差异（重要）

`mapping_full.txt` 是 2026-11 的提取结果，**漏了两个关键细节**：

**① ChordedPress 的修饰键是 `LB`**

```toml
[[action_sets.buttons]]
source = "West"
[[action_sets.buttons.activators]]
type = "ChordedPress"
action = "F9"
modifiers = [ "LB" ]      ← 必须先按住 LB
```

旧快照只写 `West -> F9(ChordedPress)`，没说修饰键。
正确理解：**按住 LB 再按面键**，而非「长按前导键」。
大世界四个面键：`X→F9`、`Y→F10`、`A→F11`、`B→F12`（均需 LB）。

**② 地图缩放带 turbo（连续触发）**

```toml
[[action_sets.buttons]]
source = "LT"
[[action_sets.buttons.activators]]
type = "LongPress"
turbo = true
turbo_interval = 80       ← 每 80ms 触发一次 WheelUp
action = "WheelUp"
```

**长按 LT 会每 80ms 连续放大地图，不是只放大一档。** RT 同理（WheelDown）。

### 23.3 完整场景列表（10 个生效）

```
大世界       BigWorld
地图         Map
战斗         BattleSkill / BattleChange / BattleCapture / BattleBackpack
家园室内     BigWorldHome
拍照         Photo
拍照-大世界  PhotoBigWorld
互动轮盘     RPAction
家具装修     HomeDecoration
剧情对话     Dialogue
纯鼠标       PureMouse
```

（`game_notify_scene` 里还列了 13 个 id，但实际配置了 action_set 的是 10 个）

### 23.4 大世界（Xbox 大世界）完整映射

| source | activator | action | 说明 |
|---|---|---|---|
| South (A) | RegularPress | Space | 跳跃/交互/采集 |
| East (B) | RegularPress | RButton | 右键 |
| **West (X)** | **RegularPress** | **F** | **拾取** |
| **West (X)** | **LongPress** | **WheelDown** | **滚轮下** |
| **North (Y)** | **RegularPress** | **R** | **乘骑** ★ |
| **North (Y)** | **LongPress** | **X** | **取消乘骑** ★ |
| DPadUp | RegularPress | `cycle_prev:切换精灵` | 循环组上一项 |
| DPadDown | RegularPress | `cycle_next:切换精灵` | 循环组下一项 |
| DPadLeft | RegularPress | Q | 技能 Q |
| DPadRight | RegularPress | E | 技能 E |
| RB | RegularPress | V | — |
| **LT** | **LongPress** | `radial_menu:大世界菜单` | **轮盘（8 项）** |
| RT | RegularPress | LButton | 左键 |
| **Start** | **RegularPress** | **M** | **开地图** |
| **Start** | **LongPress** | **Tab** | **背包** |
| Back | RegularPress | Escape | 返回 |
| L3 | RegularPress | G | — |
| R3 | RegularPress | C | 蹲伏 |
| West (X) | **ChordedPress +LB** | **F9** | 组合键 |
| North (Y) | **ChordedPress +LB** | **F10** | 组合键 |
| South (A) | **ChordedPress +LB** | **F11** | 组合键 |
| East (B) | **ChordedPress +LB** | **F12** | 组合键 |

```toml
[action_sets.left_stick]
mode = "WASD"
deadzone = 0.15

[action_sets.right_stick]
mode = "Mouse"
deadzone = 0.15
sensitivity = 0.2
exponent = 1
```

### 23.5 地图（Xbox 地图）

| source | activator | action | 说明 |
|---|---|---|---|
| South (A) | RegularPress | LButton | 虚拟光标确认 |
| East (B) | RegularPress | Escape | 关地图 |
| **LT** | **LongPress + turbo(80ms)** | **WheelUp** | **连续放大** |
| **RT** | **LongPress + turbo(80ms)** | **WheelDown** | **连续缩小** |

```toml
[action_sets.left_stick]
mode = "Mouse"
deadzone = 0.15
sensitivity = 0.2
exponent = 1

[action_sets.right_stick]
mode = "Arrows"          ← 方向键！这就是移图的来源
deadzone = 0.15
```

**地图右摇杆 = 方向键**，印证 YG 的观察：
- 移图速度固定，与缩放无关
- 以游戏窗口中心为锚点，沿边缘推进，能画出矩形轨迹

### 23.6 战斗（Xbox 战斗）

| source | action | 说明 |
|---|---|---|
| South (A) | LButton | 确认 |
| **East (B)** | **Escape** | **逃跑** |
| West (X) | Space | 跳过/闪避 |
| North (Y) | X | 捕获/更多 |
| DPadUp | 1 | 技能 1 |
| DPadDown | 3 | 技能 3 |
| DPadLeft | 4 | 技能 4 |
| DPadRight | 2 | 技能 2 |
| LB | `cycle_prev:切换战斗行为` | — |
| RB | `cycle_next:切换战斗行为` | — |
| LT | 5 | 技能 5 |
| RT | 6 | 技能 6 |
| Start | Tab | 背包 |
| Back | Enter | 确认 |
| L3 | T | 换宠 |
| R3 | Z | — |

```toml
[action_sets.left_stick]
mode = "Mouse"
deadzone = 0.15
sensitivity = 0.2
exponent = 1

[action_sets.right_stick]
mode = "Scroll"
deadzone = 0.15
sensitivity = 0.1
exponent = 0.5
drive_axis = "y"
```

### 23.7 循环组（4 个，带完整 UUID）

```toml
[[cycle_groups]]
id = "d57b1c50-728f-43f0-9947-89bc04ea0cb3"
name = "切换精灵"
items = [ "1", "2", "3", "4", "5", "6" ]

[[cycle_groups]]
id = "75eb0a45-b2bb-483b-f186-d685d18bd537"
name = "切换战斗行为"
items = [ "Q", "W", "E", "R" ]

[[cycle_groups]]
id = "aa96c696-8acd-4f55-f6da-089acfa329e2"
name = "切换拍照/大世界模式"
items = [ "T", "Y" ]

[[cycle_groups]]
id = "38bac484-03d9-48e1-8dc5-76ad3e0f3936"
name = "相机模式"
items = [ "1", "2", "3" ]
```

### 23.8 径向菜单（2 个，带完整参数）

```toml
[[radial_menus]]
id = "903e3287-1966-4de6-a43f-d59e3706db28"
name = "大世界菜单"
stick = "right"
deadzone = 0.4
hold_time = 300
size = 0.33
position = "center"
opacity = 0.3
```

**大世界菜单 8 项**（右摇杆 `deadzone=0.4`，`hold_time=300ms`）：

| 方向项 | action |
|---|---|
| 赛季 | F1 |
| 活动 | F2 |
| 手册 | F3 |
| 图鉴 | F4 |
| 任务 | J |
| 精灵 | P |
| 拍照 | I |
| 时装 | K |

**家园菜单 8 项**（同样参数）：

| 方向项 | action |
|---|---|
| 家具图鉴 | F7 |
| 摆放家具 | F8 |
| 任务 | J |
| 精灵 | P |
| 背包 | B |
| 好友 | O |
| 拍照 | I |
| 时装 | K |

**注意 `deadzone=0.4`** 比平时的 0.15 大得多——轮盘需要明确的指向，防误触。
`hold_time=300` 表示摇杆停留 300ms 才确认选择。

### 23.9 摇杆参数汇总表

| 场景 | 左摇杆 | 左 dz | 左 sens | 右摇杆 | 右 dz | 右 sens | 右 exp |
|---|---|---|---|---|---|---|---|
| 大世界 | WASD | 0.15 | — | Mouse | 0.15 | 0.2 | 1 |
| **地图** | Mouse | 0.15 | 0.2 | **Arrows** | 0.15 | — | — |
| 战斗 | Mouse | 0.15 | 0.2 | Scroll | 0.15 | 0.1 | 0.5 |
| 剧情对话 | Mouse | 0.15 | 0.2 | Scroll | 0.15 | 0.05 | 0.5 |
| 纯鼠标 | Mouse | 0.15 | 0.2 | Scroll | 0.15 | **0.01** | 0.5 |

**参数含义**：

```
deadzone    → 摇杆偏移 < 此值视为不输入（防漂移）。0.15 是通用值，轮盘 0.4
sensitivity → 输入到输出增益。0.2 = 20% 输入即满量程
exponent    → 响应曲线指数。1=线性；0.5=前段更灵敏（战斗/对话用）
turbo_interval → 长按连续触发间隔（地图缩放 80ms）
```

### 23.10 自动化调用速查

```python
# 大世界
pad_press("y",  120)    # 乘骑      North RegularPress -> R
pad_press("y", 1000)    # 取消乘骑  North LongPress    -> X
pad_press("a",  120)    # 跳跃/交互 South RegularPress -> Space
pad_press("x",  120)    # 拾取      West  RegularPress -> F
pad_press("x", 1000)    # 滚轮下    West  LongPress    -> WheelDown
pad_press("start",120)  # 开地图    Start RegularPress -> M
pad_press("start",1000) # 背包      Start LongPress    -> Tab
pad_press("back", 120)  # 返回      Back  RegularPress -> Escape
pad_press("lt",  1000)  # 轮盘      LT    LongPress    -> radial_menu

# 组合键（先按住 lb，再按面键）
pad_press("lb", 800)    # 需配合 hold + 面键，pad 服务需支持多键

# 地图（需先确认场景为 Map）
pad_press("a",  120)    # 确认 South -> LButton
pad_press("b",  120)    # 关地图 East -> Escape
pad_press("lt", 1000)   # 连续放大 LT LongPress turbo 80ms -> WheelUp
pad_press("rt", 1000)   # 连续缩小 RT LongPress turbo 80ms -> WheelDown
```

**关键约束（must respect）**：

1. **必须先判断场景**——同一手柄键在 10 个场景里含义完全不同
2. **乘骑键随游戏状态变化**（见 22.10）：陆地 R，水中/空中/攀爬 E
3. **地图缩放长按是连续触发**（turbo 80ms），不要用长按做「放大一档」
4. **组合键是「按住 LB + 面键」**，不是长按前导键


## 24. 乘骑字段真相：客户端是事件驱动（受控实验证实）

### 24.1 实验设计

之前误判「`ride_move` 每 1-2ms 高频翻转」，据此设了 2 秒窗口。
为排除「翻转是用户反复操作造成的」这一可能，做了受控实验：

```
T0 02:57:12.836  代码单击 y 120ms → 乘骑
T1 02:57:17.976  开始 30 秒【完全静默】，不碰任何按键
T2 02:57:47.977  静默结束
T3 02:57:47.977  代码长按 y 1000ms → 取消乘骑
T4 02:57:54.003  再静默 10 秒
```

### 24.2 实测结果

静默期 02:57:17.976 ~ 02:57:47.977（35 秒）内，**收到的包只有 4 个**：

```
02:57:13.080  ride=true     ← 乘骑瞬间
02:57:13.085  ride=true
       ...35 秒完全静默...
02:57:48.694  ride=false    ← 取消瞬间
02:57:48.698  ride=false
```

**乘骑期间零包，状态稳定。**

### 24.3 包间隔分布佐证

| 间隔 | 受控实验 | 之前(用户高频操作) |
|---|---|---|
| <5ms（每帧） | 21.2% | 23.4% |
| 5-100ms | 18.4% | 20.5% |
| 100ms-1s | 41.0% | 42.1% |
| 1-10s | 15.0% | 12.3% |
| >10s（静止） | 4.4% | 1.8% |

**两次分布几乎一致** —— 说明 `<5ms` 那部分不是「每帧上报」，
而是**一次操作产生一对包**（`ride=true` 与 `ride=false` 在 5ms 内先后到达）。
用户高频乘骑/取消时，每对包间隔极短，看起来就像「高频翻转」。

### 24.4 结论：窗口从 2 秒降到 200ms

**客户端是事件驱动**：`ride_move` 只在状态变化时上报，静止期间不发包。

```go
// 旧: 2 秒窗口（基于错误的高频翻转假设，给状态切换带来 0~2s 延迟）
const rideWindow = 2 * time.Second

// 新: 200ms（只用于吸收同一操作产生的成对包）
const rideWindow = 200 * time.Millisecond
```

**短窗口的唯一作用**：同一次操作的 `true` 和 `false` 常在 5ms 内先后到达，
若最后一条恰好是 `false`，无窗口会误判。200ms 足以覆盖这个成对间隔，
又与前端默认轮询（500ms）同量级，不引入额外延迟。

### 24.5 历史教训

**最初的错误推断链**：

```
看到 172 个包里 ride 频繁 true/false 交替
  → 假设「客户端每帧上报 ride_move」
  → 假设「单帧采样会误判」
  → 设 2 秒窗口兜底
  ✗ 但真相是：这些翻转全部来自用户的反复操作
```

**正确方法**：受控实验 —— 自己按键、保持静止、观察是否仍有包。
「观察到相关性」不等于「理解了因果」，必须排除操作者行为的干扰。


## 25. 投掷（丢球）链路核查（2026-12-06）

### 25.1 代码已完整实现

| 文件 | 内容 |
|---|---|
| `internal/scene/throw.go` | `OpBeginThrowReq=0x0200` / `OpBeginThrowRsp=0x0201`；`ParseBeginThrowReq` / `ParseBeginThrowRspRetCode` / `ParseBeginThrowRspThrowID` |
| `internal/pipeline/throw.go` | `handleThrow()`：收到 `0x0200` 落库一行，`0x0201` 按 `throw_id` 回填 `ret_code`，并 SSE 广播 |
| `internal/store/throw.go` | `throw_log` 表 + `AppendThrow` / `SetThrowRetCode` / `ListThrows` / `ThrowStats` |
| `internal/store/store.go:294` | 建表 DDL + 索引 |
| `internal/server/api_throws.go` | `GET /api/script/throws?limit=&window=` |
| `internal/pipeline/pipeline.go:263` | dispatch 调用点，**无条件跳过** |

**结论：投掷链路代码完整，无禁用逻辑。**

### 25.2 协议链路（来自 ProtoCMD.lua）

```
512  0x0200  ZONE_SCENE_BEGIN_THROW_REQ          开始投掷（c2s）
513  0x0201  ZONE_SCENE_BEGIN_THROW_RSP          响应（s2c，带 ret_code + throw_id）
514  0x0202  ZONE_SCENE_END_THROW_REQ            结束投掷
515  0x0203  ZONE_SCENE_END_THROW_RSP
518  0x0206  ZONE_SCENE_PROCESS_THROW_REQ        投掷处理（**仅实际捕获时出现**）
519  0x0207  ZONE_SCENE_PROCESS_THROW_RSP
516  0x0204  ZONE_CHANGE_SELECTED_THROW_ITEM_REQ 换球
517  0x0205  ZONE_CHANGE_SELECTED_THROW_ITEM_RSP
6530 0x1982  ZONE_SCENE_THROW_CATCH_FINISH_REQ   捕捉完成
6531 0x1983  ZONE_SCENE_THROW_CATCH_FINISH_RSP
545  0x0221  ZONE_SCENE_RECYCLE_THROW_PET_REQ     收回投出的精灵
```

### 25.3 关键机制：ThrowBuff 是唯一的状态锁（来自 docs/FAST_THROW.md）

`BP_ThrowBallBase_C:Start()` 开头：

```lua
local buffComp = self.caster.buffComponent
if buffComp:HasBuff("ThrowBuff") then
  Base.Finish(self)
  return          -- ★ 直接 return，连 0x0200 都不发
end
```

**这是「投了球但服务端没记录」的根本原因** —— 如果 `ThrowBuff` 还在，
客户端连 `0x0200` 都不会发。

而 `ScenePlayerThrowBuff:OnModeChange()` 只在 `isFast` 时才提前结束：

```lua
if self.isFast then
  self:EndThrow(true)
end
```

实测 `BEGIN -> END` 间隔：

```
BEGIN+0  END+365 ms      <- 第一发（快路径，isFast=true）
BEGIN+0  END+1091 ms     <- 后续各发（1000~1160ms，isFast=false）
```

### 25.4 键位链路（完整验证）

| 动作 | 手柄 | WeGame 转换 | 游戏 IA | IMC 文件 |
|---|---|---|---|---|
| **选球** | DPad → | `E` | `IA_BallSelectStart` | `IMC_MainUIDefault` |
| **投掷** | RT | `LButton` | `IA_ThrowStart` | `IMC_MainUIDefault` |
| **取消投掷** | B (East) | `RButton` | `IA_ThrowCancel` | `IMC_MainUIDefault` |
| **打断动画** | B (East) | `RButton` | `IA_PetRiddingSkillStart_OnPet` | `IMC_PlayerAbilityAll` |

**注意 B 键的双重语义：**
- 乘骑中 → 坐骑技能（跳跃）
- 投掷中 → 取消投掷 / 打断 ThrowBuff

**这正是「快速丢球」的实现方式**：球离手后立刻按 B 打断动画，让 `ThrowBuff` 提前失效，
从而可以 390ms 一发（2.6 发/秒），而不是 1000ms 一发。

### 25.5 实测状态

**已验证**：

- `GET /api/script/throws` 接口正常工作，返回结构化 JSON：
  ```json
  {"stats":{"total":0,"okCount":0,"failCount":0,"byItem":null,
            "gaps":{"count":0,"min":0,"median":0,"max":0,"avg":0,"perMin":0},
            "firstAtMs":0,"lastAtMs":0},"throws":null}
  ```
- `handleThrow` 在 dispatch 中无条件调用（`pipeline.go:263`）
- 无任何禁用投掷的代码

**未验证**（因服务重启打断连接）：

- 实际投掷时 `0x0200` 是否到达服务端
- `throw_log` 是否正确落库
- `ret_code` 是否为 0
- 快速丢球的 `gap_ms` 实测分布

### 25.6 排查记录

**踩过的坑**：

1. 一度以为「代码禁用了 B 键」→ 查遍 `internal/pipeline/` 和 `internal/scene/`，
   只有 PVP 战斗跳过（`IsPVP`），无投掷/技能禁用。**猜测错误。**
2. 查 `/tmp/tl.db` 快照报 `no such table: throw_log` → 因为服务重启后表才建，
   而快照是重启前拉的。**改用 API 验证，接口正常。**
3. dump 只配了 `0x0133`/`0x0159`，看不到投掷包。要抓投掷必须加
   `0x0200,0x0201,0x0202,0x0203,0x0206,0x0207`。


## 26. 投掷捕捉结果：正确数据源是 0x0414 的 throw_catch_notify（2026-12-06）

### 26.1 错误路径（我先走过的弯路）

我曾假设捕捉结果来自以下三处，全部被实测否定：

| 假设 | 实测结果 |
|---|---|
| `0x0206 PROCESS_THROW_REQ` 带目标坐标 | **161 发投掷中 0 次出现** |
| `0x1982` 的 `f3` 是被捕捉精灵 id | 未验证；且 `0x1982` 无成功标志 |
| 编队走 `0x0524/0x0526/0x18ba` | 这些 opcode **从未出现** |

### 26.2 正确数据源（代码里早就有）

`internal/scene/catch.go` 的注释准确记录了真相：

```
两条路各有各的结果通知, 都直接带**实体 actor_id**, 不必靠位置猜:

  战斗外直接丢球: 0x0414/0x0413 的 acts.throw_catch_notify(173, SpaceAct_DeleteThrowNotify)
  要打一场的    : 结果在 0x132c 战斗结算的 monster_info 里
```

**`throw_catch_notify` 结构（field 173）：**

```
{ npc_id(3),                     // 精灵实体 id
  is_catch_success(4),           // ★ 显式成功标志
  npc_catch_infos(11, repeated { // 多个目标
      npc_id(1), is_catch_success(2)
  })
}
```

**为什么不用 `0x0203 END_THROW_RSP` 的 `catch_results`：**

> `catch_results` 里的 `CRT_CATCH_SUCCESS` 恰好是枚举 0，成功时反而不上线，判起来更绕。
> 而 `throw_catch_notify` 从最早的包一路都在，`is_catch_success` 是显式布尔。

**注意：`throw_catch_notify` 对每次投掷物销毁都下发**（扔道具/魔法也发，那时不带 `npc_id`），
且捕捉失败会带 `is_catch_success=false` —— 必须认准「成功」这一位。

### 26.3 现有调用点

`internal/pipeline/wildpets.go:214`：

```go
// (捕捉失败的 act 同样会来, 带 is_catch_success=false, ParseCaughtByThrow 已挡掉。)
for _, id := range scene.ParseCaughtByThrow(body) {
    // 撤掉实时地图上的野生宠物标记
}
```

**只用于地图标记，未接入投掷统计。**

### 26.4 2026-12-06 实测：修好 0x1982 前的 caught 恒 false

**根因**：`0x1982` 的 body 前面有 6 个 `0x00` 填充：

```
原始: 000000000000 08ee13 a082066d 137f4e19 c17473
      [6字节填充]  f1=2542 (varint)
```

`ParseCatchFinishReq` 从第 0 字节解，撞上 `tag=0` 立即 `break` 返回 `false`，
导致 **23 次捕捉完成全部静默丢弃**，`caught` 恒为 `false`。

**修复**：加前导零跳过（与 `0x0133` 移动包同样处理）。

修复后实测：`total=161 ok=146 caught=19`。

**但 `0x1982` 只能告诉「某发捕捉成功了」，不知道捕捉的是哪只精灵** —— 所以仍需 `throw_catch_notify`。

### 26.5 编队数据：早就解析好了

`internal/pet/parse_team.go` 的 `ParseTeams` 用 `wire.Walk` **递归扫描所有包的 body**，
找 `team_type == PTT_BIG_WORLD(1)` 的 `PetTeamInfo`，不依赖任何特定 opcode：

```go
func ParseTeams(body []byte) []TeamEntry {
    wire.Walk(body, func(v []byte) bool {
        var ti pb.PetTeamInfo
        if proto.Unmarshal(v, &ti) != nil { return true }
        if ti.GetTeamType() == PTTBigWorld {
            // 取宠物数最多的候选以排除误解析
        }
    })
    // 队号取 teams[] 数组下标（实测 PetTeam.team_idx 恒 0）
    for ti, t := range best.GetTeams() {
        for pos, pi := range t.GetPetInfos() {
            out = append(out, TeamEntry{Gid: g, TeamIdx: ti, Pos: pos})
        }
    }
}
```

**调用点在 `pipeline/pets.go:127`，无 opcode 限制，每个包都试一次。**

数据落在 `pet_team` 表，接口 `GET /api/teams` 返回 18 个槽位（3 队 × 6 位）。

### 26.6 教训

**改协议解析前必须先 `grep` 代码库。** 本轮三次走弯路：

1. 猜编队包 opcode → `ParseTeams` 早已用 `wire.Walk` 解决
2. 猜 `0x1982` 的 `f3` 是精灵 id → `ParseCaughtByThrow` 早就有 `is_catch_success`
3. 以为 `0x0206` 是命中通道 → 161 发投掷 0 次出现

**先搜 `internal/scene/` 和 `internal/pet/`，再猜协议字段。**


## 27. 飞行状态切换机制（2026-12-06 用户说明 + 实测）

### 27.1 前置条件：出战编队里必须有飞行宠物

**必须先乘骑一只飞行宠物**，否则无法进入飞行状态。

判定方法：`/api/teams` 的 `slots` 里 `gid` 对应的精灵，需查其 `NpcPetBase` 是否具备飞行能力
（游戏内「飞行」标签，具体配置字段待逆向）。

### 27.2 两种切换路径

**路径 A：精灵自带跳跃技能**

```
按跳跃键（A = SpaceBar = IA_AbilitySlotJump）两次 → 进入飞行
```

**路径 B：精灵无跳跃技能**（如 火神、蹦蹦花）

```
1. 按跳跃键 → 无反应
2. 按精灵技能键（B = RButton = IA_PetRiddingSkillStart_OnPet）→ 悬空
3. 悬空达到一定高度后，按跳跃键 → 进入飞行
```

**共同条件：角色必须离地一定高度。** 在地面按跳跃不会切飞行。

### 27.3 自动退出飞行

```
飞行中下降到距地面一定高度 → 自动取消飞行
```

**这意味着飞行是有下限的**，不能贴地飞行。具体高度阈值待测。

### 27.4 实测记录

**2026-12-06 测飞行失败的原因**：

- 当时角色 `riding=True` 但 `moveMode=1`（GROUND_STATIC）
- 用「满推前进 + A 起跳」试图进入飞行，`z` 从 3081 降到 2063（下落 1000cm）
- **`moveMode` 始终为 1，`speedZ` 始终为 0**

**根因分析**：

`/api/script/position` 读的是「最后一次收到的移动包」快照。滑动/飞行期间的包如果没被这个接口反映，
就会一直显示旧值。**要准确判断飞行状态必须用实时 dump 或 SSE，不能轮询快照。**

**另一个可能原因**：当时骑的精灵未必具备飞行能力，或者起跳高度不够。

### 27.5 相关协议

| opcode | 名称 | 飞行相关 |
|---|---|---|
| `0x0133` | `ZONE_SCENE_MOVE_REQ` | `move_mode` 4-7 是飞行四态 |
| `0x0159` | `ZONE_SCENE_SYNC_PLAYER_STATUS_REQ` | `WPST_GLIDING(1)` / `WPST_GLIDING_ASCENDING(9)` |

**`SceneMoveType` 飞行四态：**

```
4  FLY_UP       上升
5  FLY_DOWN     下降
6  FLY_GLIDING  滑翔
7  FLY_STATIC   悬停
```

**`WorldPlayerStatusType` 飞行相关：**

```
0  WPST_RIDING             乘骑
1  WPST_GLIDING            滑翔
9  WPST_GLIDING_ASCENDING  滑翔上升
10 WPST_BALLOON_ASCENDING  气球上升
```

