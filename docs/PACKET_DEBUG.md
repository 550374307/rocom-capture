# 协议调试接口（通用 opcode 包转储）

> **写逆向/查协议字段时，第一个该用的工具。**
> 比解析 pcap 简单得多 —— 服务内部已经解密，这里直接给明文载荷。

## 一、三行上手

```bash
# 看某 opcode 最近 5 条报文（已解密，hex）
curl "https://192.168.5.222:4939/api/debug/packet?op=0x18ba&n=5" -k
```

```json
{
  "op": "0x18ba",
  "count": 5,
  "buf": 26,
  "items": [
    {"atMs": 1796817785807, "dir": "c2s", "len": 24,
     "hex": "00000000000008b2840107153b4b41dcbf6c74736634670e"}
  ]
}
```

## 二、参数

| 参数 | 说明 | 默认 |
|---|---|---|
| `op` | opcode，十六进制（可带 `0x`）**必填** | — |
| `n` | 返回最近 N 条 | 5（最大 50）|
| `dir` | `c2s` / `s2c` / `both` | `both` |

## 三、为什么用它而不是 pcap

| 方式 | 复杂度 | 时效 |
|---|---|---|
| **本接口** | 一条 curl | 实时（内存环形缓冲 512 条）|
| 解析 pcap | 要处理 pcap 格式 + TCP 流重组 + 密钥 | 服务重启前的数据 |

pcap 里**载荷是加密的**（`keys: null` 的 sidecar 只能靠 `/opt/rocom/keys/global.json`
的密钥回放），而本接口直接读服务内存里**已解密的 AppBody**。

## 四、配套：查 opcode 名字

有了 opcode 但不知道是什么消息：

```bash
# 在 223 上（有完整 pbdesc）
cd /opt/src/rocom-parse
python3 -c "
import json
D='build/pbdesc/'
on=json.load(open(D+'opname.json'))
om=json.load(open(D+'opmsg.json'))
op='0x18ba'
print(on.get(op) or on.get(str(int(op,16))))
print(om.get(op) or om.get(str(int(op,16))))
"
```

输出：
```
ZONE_SELECT_MAIN_TEAM_PET_REQ
.Next.ZoneSelectMainTeamPetReq
```

**查字段定义**：`/tmp/pbdq <proto.desc.gz> <MessageName>`

```bash
/tmp/pbdq build/pbdesc/proto.desc.gz ZoneSelectMainTeamPetReq
# === Next.ZoneSelectMainTeamPetReq ===
# ZoneSelectMainTeamPetReq (1 字段)
#   f1    gid    int32
```

## 五、典型工作流

```
1. 复现操作（切精灵 / 丢球 / 开地图...）
2. GET /api/debug/opcodes           → 前后对比，找出变化的 opcode
3. GET /api/debug/packet?op=0x????  → 拿原始载荷
4. python3 pbdq / opname            → 查消息名与字段
5. 按字段偏移解析 hex
```

### 实例：找出「切换出战精灵」

```bash
# 1. 基线
curl -s ".../api/debug/opcodes" -k > /tmp/a.json
# 2. 切一次精灵
# 3. 差集
curl -s ".../api/debug/opcodes" -k > /tmp/b.json
# 比对发现 0x18ba c2s +1

# 4. 拿载荷
curl -s ".../api/debug/packet?op=0x18ba&n=1" -k
# {"hex":"00000000000008b2840107153b4b41dcbf6c74736634670e", ...}
```

解析：
```
000000000000 08 b28401 153b4b41dcbf6c 74736634670e
^^^^^^^^^^^^ ^^ ^^^^^^ ^^^^^^^^^^^^^^ ^^^^^^^^^^^^
7字节前缀   tag varint  填充/签名     尾部固定6字节

b2 84 01 = 50 | (4<<7) | (1<<14) = 16946
```

## 六、已知坑

### 1. 载荷可能带非 protobuf 前缀

`0x18ba` 前 7 字节是 `0x00` 填充。**不能从 offset 0 按 protobuf 解析** ——
tag=0 是无效字段，会让 `wire.Walk` 和 `readFieldVarint` 直接错位。
正确做法：扫到 `0x08`（field 1 varint 的 tag）再读 varint，并做值域校验。

### 2. 缓冲是环形的

`buf` 字段是**当前缓冲总数**（上限 512）。`count` 是本次命中数。
刚重启时 `buf=0`，要等有包流进来。

### 3. 必须先登记 opcode

接口内部只在**第一次查询某个 opcode 时**才登记它（`WatchOpcode`）。
所以第一次查询之前发生的包是拿不到的 —— 要**先查一次再复现操作**。

## 七、相关文件

```
internal/server/api_packet.go    接口实现（内存环形缓冲）
internal/pipeline/pipeline.go    server.NotePacket(m) 每包调用
internal/pipeline/dump.go        另一套：写文件，需 ROCOM_DUMP_OPS 环境变量
```

## 八、与 dump.go 的区别

| | `/api/debug/packet` | `ROCOM_DUMP_OPS` |
|---|---|---|
| 输出 | HTTP JSON | 追加写文件 |
| 生效 | 随时（首次查询时登记）| 需重启服务 |
| 容量 | 最近 512 条 | 全量 |
| 用途 | 快速查字段 | 长时间全量抓取 |
