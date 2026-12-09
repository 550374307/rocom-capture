# 出战精灵识别（当前是第几只）

> 2026-12-09 实测通过。协议只给 gid，槽位靠队伍数组反查。

## 一、接口

```bash
curl "https://192.168.5.222:4939/api/mainpet?account=UID:436266821" -k
```

```json
{"gid": 1, "slot": 1, "head": "HeadIcon/3006.webp"}
```

| 字段 | 含义 |
|---|---|
| `gid` | 精灵唯一 ID |
| `slot` | 队伍槽位下标（0 起）；**-1 = 不在队伍**（数据可能过期）|
| `head` | 头像路径 |

`/api/script/player_state` 里也有同源的 `mainPet` 字段（Web 角色页用它）。

## 二、协议事实

```protobuf
ZoneSelectMainTeamPetReq { int32 gid = 1; }         // 0x18ba, c2s
ZoneSelectMainTeamPetRsp { RetInfo ret_info = 1; }  // 0x18bb, s2c
```

**协议里没有槽位序号，只有 gid。** 序号靠队伍数组反查：

```
/api/teams → slots: [16946, 1, 64, 6, 627, 39167, 17964, ...]
                              ↑ gid 数组
gid → slots.index(gid) → 槽位
```

## 三、解析的关键坑

实测载荷 24 字节：

```
000000000000 08 b28401 153b4b41dcbf6c 74736634670e
^^^^^^^^^^^^ ^^ ^^^^^^ ^^^^^^^^^^^^^^ ^^^^^^^^^^^^
7字节前缀   tag varint  填充/签名     尾部固定6字节
```

**不能从 offset 0 按 protobuf 解析** —— 前 7 字节是 `0x00`，tag=0 是无效字段，
会让 `wire.Walk` 和 `readFieldVarint` 直接错位。

正确做法：扫到 `0x08`（field 1 varint 的 tag）再读 varint，并做值域校验（`0 < gid < 2^31`）。

varint 解码验证：

```
b2 84 01 = 50 | (0x04<<7) | (0x01<<14) = 50 + 512 + 16384 = 16946   ← slots[0]
f3 04    = 0x73 | (0x04<<7)            = 115 + 512       = 627     ← slots[4]
ff b1 02 = 127 | (0x31<<7) | (0x02<<14) = 127 + 6272 + 32768 = 39167 ← slots[5]
```

## 四、切换方式（大世界）

```
DpadUp   → 上一只（WeGame「循环组 -」）
DpadDown → 下一只（WeGame「循环组 +」）
长按 1s  → 打开精灵编队界面
```

WeGame 配置的循环组映射到数字键 `1~6`。

## 五、实测记录（2026-12-09）

```
起点             gid=16946  slot=0
down 1 次        gid=16946  slot=0    ← 无变化（首次按键可能被吞）
down 2 次        gid=1      slot=1    ✓
down 3 次        gid=64     slot=2    ✓
up   1 次        gid=1      slot=1    ✓
```

**每次切换都抓到 `0x18ba`（计数 +1），gid → slot 映射准确。**

队伍 slots：`[16946, 1, 64, 6, 627, 39167]`

## 六、前置条件（重要）

### 1. 不能处于「互访」状态

互访（多人串门）时游戏会显示：

```
互访状态下任务无法进行
点击退出互访
```

**这个状态下切换精灵完全无效，`0x18ba` 不会发出。**

检测方法：截右上角区域（约 `x=1350~1920, y=110~230`），
统计橙色像素（`r>180 & 100<g<180 & b<100`），> 500 说明还在互访。

### 2. 游戏窗口要有焦点

手柄输入通过 ViGEm 注入，需要游戏窗口在前台。`pad.press` 内部会先 `ensure_focus`。

### 3. 角色不能处于战斗/对话等阻断状态

用 `ui_match.classify_ui()` 或 `/scene` 确认在「大世界」。

## 七、关于「两个虚拟手柄」

设备列表里能看到两个活跃节点：

```
USB\VID_045E&PID_028E\01              ← XBOX 360 手柄（input:0，实际生效）
USB\...&IG_00\2&DEE0F28&2&00          ← 另一个 USB 输入设备（input:1）
```

**实测确认这不是两个独立手柄。**

依据：

1. 停掉手柄服务 → 两个节点同时消失；重启 → 两个同时出现
2. 服务源码只创建一个 target：`vigem_target_x360_alloc` + `vigem_target_add`
3. 方向键测试完全按预期顺序切换（down 前进 / up 后退），无错乱或重复

`IG_00` 是 ViGEmBus 驱动的接口 GUID 节点，属于同一设备的不同表示。
**不需要 kill，也不影响输入。**

## 八、代码位置

```
internal/pet/parse_selected_pet.go       解析 0x18ba 取 gid（含单元测试）
internal/store/mainpet.go                存储 + slots 反查
internal/pipeline/pets.go                处理 0x18ba，写库并广播
internal/server/api_pets.go              handleMainPet
web/src/pages/char/Character.jsx         「出战精灵」卡片
```

存储用 `account_state` 表（账号级键值对，后续别的一次性状态可复用）。

## 九、排错

| 现象 | 原因 | 处理 |
|---|---|---|
| `gid=0, slot=-1` | 还没切过精灵 | 按一次 DpadUp/Down |
| 切换后 gid 不变 | 在互访状态 / 窗口失焦 / 战斗界面 | 逐个排查上面三条前置 |
| `/api/debug/packet?op=0x18ba` 为 0 | 同上，或服务刚重启还没包 | 先查一次接口，再操作 |
| slot=-1 但 gid 有值 | gid 不在 slots 里（换了队伍/数据过期）| 切一次精灵刷新 |

## 十、相关

· [PIT_ACCOUNT.md](PIT_ACCOUNT.md) —— `/api/mainpet` **不传 account 会返回别的账号**，
  这是切精灵「按了不生效」的真实原因之一。
