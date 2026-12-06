# 投掷（丢球）统计

> 2026-12-06。从抓包到 Web 展示的完整链路。
> 知识本体在 `rkcctl/knowledge.py` 的 `Throw` 类与本文，代码在
> `internal/scene/throw.go`、`internal/store/throw.go`、`internal/pipeline/throw.go`。

---

## 一、统计哪些包

| opcode | 方向 | 长度 | 含义 | 用来算什么 |
|---|---|---|---|---|
| `0x0200` | c2s | 40 | `ZONE_SCENE_BEGIN_THROW_REQ` | **每一发球的起点**，落一行记录 |
| `0x0201` | s2c | 22 | `ZONE_SCENE_BEGIN_THROW_RSP` | `ret_code` 回填成功/失败 |
| `0x0202` | c2s | 88 | `ZONE_SCENE_END_THROW_REQ` | 结束动作（暂未用） |
| `0x0203` | s2c | 22 | `ZONE_SCENE_END_THROW_RSP` | 同上 |
| `0x0204` | c2s | 24 | `ZONE_CHANGE_SELECTED_THROW_ITEM_REQ` | 选球（暂未入库） |
| `0x0205` | s2c | 22 | `ZONE_CHANGE_SELECTED_THROW_ITEM_RSP` | 同上 |
| `0x0206` | c2s | — | `ZONE_SCENE_PROCESS_THROW_REQ` | **捕获结算**；没命中时不出现 |

**为什么不统计 `0x0206`**：实测没捕获到精灵时它完全不出现（球会回到身上），
出现时才代表真的在结算捕获。后续做命中率统计要用它。

---

## 二、`0x0200` 的字段（`inventory/store.BeginThrowReq`）

字段号来自 `all.pb` 的 `ZoneSceneBeginThrowReq` 声明顺序，已用实测包校验：

| 字段 | 名称 | 实测值 | 说明 |
|---|---|---|---|
| 1 | `throw_type` | 1 | 投掷类型 |
| 2 | `gid` | 741 | 投掷物实例 |
| 3 | `throw_id` | 1679→2464 递增 | **同会话单调递增**，用来与响应配对 |
| 4 | `item_conf_id` | 100274 | **球种**（`BAG_ITEM_CONF` 的 id，100274=调温球） |
| 5 | `change_team` | 空 | 队伍变更 |
| 6 | `throw_action_type` | — | 动作类型 |
| 7 | `charge_stage` | 0 | 蓄力段 |

**两个必须注意的点**：

1. **客户端不按字段号升序序列化**。实测顺序是 `7,4,5,2,1,3`，
   所以解析必须是顺序无关的 tag 循环，不能假定顺序。
2. **`0x0200` 有 6 字节子头**（`00000000xxxx`），`0x0201` **没有**。
   写解析时容易顺手套用 c2s 的偏移，结果解不出来（踩过一次）。

---

## 三、`0x0201` 的结构

    0a 02 08 00    10 dd 0f    ...
    field1(len2){field1=0}  field2=varint
    ret_info{ret_code}      throw_id

- `ret_code=0` = 成功
- `field2` 是 `throw_id`，与对应请求的 field 3 一致，用它对上刚落的行

---

## 四、选球包 `0x0204` 的特殊之处

    000000001abe  0a06080210b28401  1025  0932  747366346708
    子头 6B       field1(内嵌)      field2 trailer tsf4g

- 内层 `field1=2`（类型），`field2=16946`
- `field2=37` 是**剩余数量**

**16946 不是 `BAG_ITEM_CONF` 的 id！** 投掷物 id 与物品配置 id 是两个命名空间：

    100274 = BAG_ITEM_CONF 的物品 id（调温球）
    16946  = 投掷物 id（选球包里的）

入库时统一用 `item_conf_id`（100274），名字从 `BAG_ITEM_CONF` 查。

---

## 五、数据库 `throw_log`

每发球一行：

```sql
CREATE TABLE throw_log(
  seq INTEGER PRIMARY KEY AUTOINCREMENT,
  account TEXT NOT NULL,
  throw_id INTEGER, item_conf_id INTEGER, item_name TEXT NOT NULL DEFAULT '',
  gid INTEGER, throw_type INTEGER,
  ret_code INTEGER DEFAULT -1, ok INTEGER DEFAULT 0,
  gap_ms INTEGER DEFAULT 0, at_ms INTEGER,
  created_at INTEGER
);
```

- `gap_ms` = **距上一发的间隔**，用 `at_ms`（服务器时刻）算。
  不用本机时钟：后者会被落库延迟污染，频率会算歪。
- `ret_code = -1` 表示没等到 `0x0201`（丢包或解析失败），不算成功。

---

## 六、接口

```
GET /api/script/throws?account=UID:xxx&limit=100&window=0
```

- `limit`：最近多少条明细（默认 100，最大 500）
- `window`：统计窗口条数（0 = 全部）

返回：

```json
{
  "stats": {
    "total": 59, "okCount": 47, "failCount": 12,
    "byItem": [{"itemConfId": 100274, "itemName": "调温球", "count": 54}],
    "gaps": {"count": 45, "min": 526, "median": 1707, "max": 341668,
             "avg": 20783, "perMin": 2.89},
    "firstAtMs": 1796527718033, "lastAtMs": 1796528653309
  },
  "throws": [{"throwId": 2464, "itemConfId": 100274, "itemName": "调温球",
              "ok": true, "gapMs": 6904, "atMs": 1796528653309}]
}
```

---

## 七、Web 展示

角色页（`#/char`）新增「投掷」卡片：

- 总数、成功/失败、成功率
- **节奏**：中位间隔 + 每秒发数 + 区间
- **球种分布**：按 `item_conf_id` 分组，显示名字和次数
- **最近 12 发明细**：成功状态圆点 + 球名 + 间隔 + `throw_id`

每 3 秒轮询一次（数据量小，不上 SSE）。

---

## 八、踩过的两个坑

### 坑 1：`INSERT` 漏列导致名字永远为空

`AppendThrow` 的 `INSERT` 列清单里漏了 `item_name`，参数也没传它。
表现为：诊断日志显示 `BagItem(100274)` 查到了「调温球」，但库里全是空串。

**排查手法**：先怀疑查询（查了 gamedata 的 json、跑了单测、加了运行时日志），
全都没问题后才去看写入 SQL —— 结果列清单里根本没有那一列。

### 坑 2：`item_name` 是 NULL 时 Scan 静默丢行

`ListThrows` 里 `rows.Scan(&t.ItemName)` 直接把 `NULL` 扫进 `string` 会报错，
而循环里是 `continue` —— 结果是**接口永远返回 0 行、不报错**。

其它表的接口都正常，只有这个空，误导了很久。
修法：`sql.NullString` + 建表用 `NOT NULL DEFAULT ''`。

**教训**：扫描错误用 `continue` 静默跳过，会把「查不到数据」伪装成「没有数据」。
