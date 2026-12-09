# 草系徽章模式 · 帧结构逆向记录

> 逆向对象：Re洛克工具箱 4.1.0（APK 内置 `assets/web/js/grass-trial.js`，41KB 混淆代码）
> 目的：留存帧级解析规则作为参考资料，后续可选实现。
> 结论先行：**该工具全程只读**——无 AES 加密、无向 8195 端口写包能力，不存在「重发数据包」。

## 0. 为什么值得记录

它用纯旁路方式（钩住解析引擎的 `processFrame`）从**服务器下发的密文帧**里认出三类关键帧：

| 帧 | 用途 | 识别方式 |
| --- | --- | --- |
| 精灵选择帧 | 算出「该从 3 只里挑哪只」 | 候选列表形状校验（序号连续 + 等级区间） |
| 结算帧 | 记录打赢了哪只 | 字段形状指纹（4 个字段的精确数量） |
| 日志进度帧 | 已遇见/未遇见清单 | 三层嵌套 + 章节列表 |

它的**形状校验**（shape check）思路比「按 opcode 硬编码」更抗协议演进，值得借鉴。

## 1. 数据流：解密 → 剥壳 → 分流

```
pcap 帧
  ↓ 判断 GCP 命令字：kind[0]==0x40(k=64) && kind[1]==0x13(19)  ⇒ 0x4013 DATA
  ↓ AES-128-CBC 解密（embedded_iv 或 fixed_iv）
明文
  ↓ 跳过 GCP 应用层头：查找 magic 0x55AA0000（indexOfMagic，前 64 字节内）
  ↓ 从 magic 之后开始 parse
protobuf 顶层
```

关键常量：

| 项 | 值 | 说明 |
| --- | --- | --- |
| DATA 命令字 | `[0x40, 0x13]` | 即 0x4013，与 rocom 的 `gcp.CmdData` 一致 |
| 明文 magic | `55 AA 00 00` | 搜索窗口 `min(len-4, 64)`，与我们 s2c 标记 `0x55aa`（offset 4）吻合 |
| 加密 | AES-128-CBC | 它自带 SBOX/密钥扩展/InvMixColumns 实现 |
| 方向过滤 | `direction === "c2s"` 直接 return | **只处理 s2c** |

> 它不解密就什么都看不到 —— 这也反向印证了它拿到的确实是服务器下发的密文帧。

## 2. protobuf 最小解析器语义

它自带一个极简 wire 解析器，两个原语：

| 原语 | 含义 |
| --- | --- |
| `V(msg, num)` | 取字段 num 的全部 **varint** 值（数组） |
| `M(msg, num)` | 取字段 num 的全部 **length-delimited** 值（数组，未递归解析） |

`parse(bytes)` 把一段字节解成「字段表」，供上面两个原语查询。

注意与我们的差异：**它的 `V` 会收集重复 varint**，正好对应我们在 `battle_attr` 上踩过的坑（repeated varint 非 packed，必须逐个收集而不能当 packed bytes 读）。

## 3. 帧一：精灵选择（tryParseSpawn）

### 3.1 外层定位候选列表

```
listMsg =
  若 M(F, 2) 长度 == 1        → M(F,2)[0]              // 最常见
  否则若 V(F,2) 非空 且 M(F,3) 长度 == 1  → M(F,3)[0]   // 兼容另一形态
```

### 3.2 候选列表内部

```
opts = M(parse(listMsg), 1)      // 字段 1：候选数组
要求 1 <= opts.length <= 8
```

### 3.3 每个候选（opt）的字段与校验

| 字段 | 类型 | 含义 | 校验 |
| --- | --- | --- | --- |
| 1 | varint | **序号** | 必须 `== 数组下标 + 1`，否则整帧判废 |
| 7 | varint | **等级** | 必须 `0 < lv < 200`，否则整帧判废 |
| 2 | varint | 事件 id | 经 `events` 表映射成精灵 id；映射不到则跳过该候选 |

判定逻辑：

```
for (opt, idx) in opts:
    if V(opt,1)[0] !== idx+1: bad = true                      // 序号必须连续
    if !(V(opt,7)[0] > 0 && V(opt,7)[0] < 200): bad = true    // 等级区间
    eid = V(opt, 2)[0]
    id  = events[eid]                                          // 事件 id → 精灵 id
    if id 且 petNames[id] 存在 且 名字不是占位符: 记为（kind=pet, id）
    elif eventNames[eid] 存在:                     记为（kind=event, eid）

若 bad 或 一个候选都没解析出来 ⇒ 整帧丢弃（防误判）
```

**这层「序号连续 + 等级合法 + 名字非占位」三重校验是它准确率的来源** —— 单看字段存在性会误判到别的帧上。

### 3.4 产出

- `picks` = 候选精灵列表（供浮层显示「该选哪只」）
- `nodeLevel` = 本层等级（用于后续结算帧反查日志页）
- `spawned` 追加记录，含 `missingIn`（还没遇见这只的日志页）与 `isNew`

## 4. 帧二：打赢结算（tryParseSettle）

### 4.1 字段形状指纹

这是全文档最值得抄的一段 —— **用字段数量的精确组合当指纹**，比单一字段判据可靠得多：

| 字段 | 类型 | 要求 |
| --- | --- | --- |
| 3 | varint | 精灵 id，必须匹配 `^(3|5)\d{3}$` 且 `> 3000`（4 位数，3 或 5 开头） |
| 9 | length-delimited | **至少 10 项** |
| 19 | varint | **恰好 10 项** |
| 4 | length-delimited | **恰好 1 项** |
| 8 | length-delimited | **恰好 1 项** |

只有全部满足才认，否则丢弃。同一条连接里同形状的帧极少，误判率很低。

### 4.2 产出

```
defeated[name] = { id, logId, ts }
logId = logOfLevel(nodeLevel)     // 用本层等级反查所属日志页
```

## 5. 帧三：日志进度（tryParseLog）

### 5.1 三层嵌套定位

```
F       = parse(pay)
f2      = M(F, 2)                 要求非空
inner   = parse(f2[0])
inner2  = M(inner, 2)             要求非空
root    = parse(inner2[0])
chaps   = M(root, 4).map(parse)   要求非空   ← 章节列表
```

即路径：`pay.f2[0].f2[0].f4[]`

### 5.2 每个章节（chaps[]）的字段

| 字段 | 类型 | 含义 |
| --- | --- | --- |
| 1 | varint | 日志页 id（`logId`），对应 `regionNames` |
| 6 | varint | 该页精灵总数 |
| 3 | varint（重复） | **已遇见的精灵 id 列表** |

```
encountered = set(V(chap, 3))     // 去重
count       = encountered.size
```

### 5.3 日志页 id 命名

`regionNames` 只给了 3 个：`100/101/102 → 记忆中的索米亚 / 巨石阵 / 普拉塔草原`。
落在表外的页 id 显示为「日志页 N」—— 说明该表**不完整**，是作者按需补的。

## 6. 内置数据表（data/grass-trial.js）

`R.GRASS_TRIAL` 顶层六个键：

| 键 | 结构 | 说明 |
| --- | --- | --- |
| `regionNames` | `{logId: 名称}` | 日志页 id → 地名，只收录 3 个 |
| `petNames` | `{petId: 名称}` | 精灵 id → 中文名，从 3001 起密集 |
| `iconIds` | `{petId: iconId}` | 头像资源 id |
| `events` | `{eventId: petId}` | **事件 id → 精灵 id**（选择帧里 field 2 就是事件 id） |
| `eventNames` | `{eventId: 名称}` | 非精灵类事件的名字 |
| `levelLog` | `{level: logId}` | 等级 → 所属日志页（结算帧反查用） |

**注意 `events` 这层间接映射**：选择帧 field 2 不是精灵 id 而是事件 id，必须查 `events` 才能得到精灵 id —— 这是理解该帧的关键。

## 7. 与我们现有实现的对照

| 能力 | Re洛克工具箱 | 我们（rocom-capture） |
| --- | --- | --- |
| 解密 | 自带 AES 实现 | `rocom-parse/gcp.DecryptData` |
| 明文定位 | 搜 magic `55AA0000` | `s2cMarker` 固定在 offset 4 |
| protobuf | 极简 wire 解析 | `protowire` + 生成码 |
| 帧识别 | opcode + 形状指纹 | 主要靠 opcode |
| 数据留存 | 内存 + localStorage | **SQLite 持久化**（`battle_round` 存原始帧） |
| 回看历史 | 不支持 | 可从库里重放解析 |

**我们的优势**：`battle_round` 已保存原始帧，任何新解析规则都可以历史重放；它只能看活体连接。

**可借鉴的两点**：
1. **形状指纹**（settle 帧那四个字段的精确计数）可作为我们识别未文档化战斗帧的辅助手段。
2. **事件 id → 精灵 id 的间接映射**（`events` 表），如果我们要解析选择帧，这层必须补上。

## 8. 未解事项

以下没能从混淆代码里提取到确定语义，需实包验证：

- 选择帧 `listMsg` 的两种形态（`M(F,2)` 单条 vs `V(F,2)` + `M(F,3)`）分别对应哪两种玩法场景。
- 结算帧 field 9（≥10 项）与 field 19（恰好 10 项）的字段名与内容含义。
- `levelLog` 的完整映射（代码里只见到按 `nodeLevel` 反查，表数据未导出）。
- 这三类帧对应的**具体 opcode**：它完全按形状识别、不落地 opcode，需我们抓包比对才能确定。

## 9. 取证说明

- 源码位置：`assets/web/js/grass-trial.js`（逻辑）、`assets/web/data/grass-trial.js`（数据表）
- 发包能力核查：全文件搜 `sendPacket|writePacket|injectPacket|buildFrame|encrypt*|sendToServer` → 零命中；
  `classes.dex` 搜 AES **加密** → 零命中；`cap-bridge.exe` 搜 `WinDivertSend|pcap_sendpacket` → 零命中。
- 抓包方式：Android `VpnService` 写 `/pcap.bin`；PC 端 Npcap/WinDivert 只读。
- 这套工具的核心竞品能力是**安卓悬浮窗提示**（`RocoNative.overlayShow/overlayUpdate`），把「该选哪只」盖在游戏画面上。
