# 魔力值(角色血量)—— 协议与摔死判定

> 2026-12-09。用户实测校准：用户配合飞高摔死 + 魔力之源回复。
> 代码：`internal/scene/subrolehp.go`、`internal/scene/deathtracker.go`。

---

## 一、这是什么

洛克角色的血量叫**魔力值**，用洛克贝和材料升级，最高 **6 颗心**。

| 行为 | 效果 |
|------|------|
| **魔力之花** | 恢复 **1 点** |
| **魔力之源** | **回满** |
| 高空摔落 | 按高度扣血，**扣 6 点 = 摔死** |

## 二、协议

```
ZONE_SUB_ROLE_HP_REQ  = 520  = 0x0208   客户端上报魔力值变化
ZONE_SUB_ROLE_HP_RSP  = 521  = 0x0209   服务器确认（只有 ret_info）
ZONE_SCENE_REVIVE_TELEPORT_NOTIFY = 1045 = 0x0415   复活传送
ZONE_CONFIRM_REVIVE_REQ  = 450 = 0x01c2   确认复活请求
ZONE_CONFIRM_REVIVE_RSP  = 451 = 0x01c3   确认复活响应
```

### ZoneSubRoleHpReq 字段

```
f1 sub_val          变化量（int64）
f2 sub_reason       原因枚举（实测恒为 1）
f3 has_half_injure  半伤标志
```

原始字节示例（00:45:01 摔死那条）：

```
完整: 00000000097a 0806 1001 ddd7888c6986c43b 74736634670e
      └─包头6B──┘ f1=6 f2=1 └── 随机/校验 ──┘
```

## 三、实测规律（50 条 0x0208 + 9 条 0x0415）

| sub_val | 条数 | 含义 |
|---------|------|------|
| **0** | 23 | 心跳/无变化（half=1）|
| **1** | 13 | 小额扣血（落地轻伤）|
| **3/4/5** | 6 | 中等扣血 |
| **6** | 6 | **摔死**（全部伴随 0x0415）|
| 316089 | 1 | 异常值（登录/重连，忽略）|

### 决定性判据

```
有复活包（8 条）：sub_val=6 出现 6 次
无复活包（42 条）：sub_val 全是 0/1/3/4/5
```

**`sub_val=6` 且 3 秒内有 `0x0415` = 摔死**，实测 6/6 命中。

### 时间对应实例

```
00:39:44  0x0208 扣6点  →  00:39:44  0x0415 复活传送
00:43:28  0x0208 扣6点  →  00:43:28  0x0415
00:44:17  0x0208 扣6点  →  00:44:17  0x0415
00:45:01  0x0208 扣6点  →  00:45:01  0x0415  ← 用户飞高摔死
```

两次包**总是同时出现**，间隔 < 1 秒。

## 四、重要限制

### 协议只报变化量，不含当前血量

`0x0209` 响应只有 `ret_info`（`f1={f1:0}` 表示成功），**不回传数值**。

要算当前值必须：

1. 找一个已知基准（如「刚在魔力之源回满」）
2. 之后累加每一条 `0x0208`

### 无法从符号区分扣血/恢复

实测所有 `sub_val` 都是正数。恢复只能靠两个**外部事件**识别：

- 魔力之花 → +1
- 魔力之源 → 回满

## 五、代码

`internal/scene/subrolehp.go`：

```go
ParseSubRoleHpReq(body) (SubRoleHp, bool)
(h SubRoleHp) IsHeartbeat() bool   // sub_val == 0
(h SubRoleHp) IsDeath() bool       // sub_val == 6
```

`internal/scene/deathtracker.go`：

```go
NewDeathTracker() *DeathTracker
(t *DeathTracker) OnHpChange(hp, nowMs) bool      // 报疑似
(t *DeathTracker) OnReviveTeleport(nowMs) bool    // 确认摔死
(t *DeathTracker) DeathCount() int

NewHpAccumulator(max) *HpAccumulator
(a *HpAccumulator) MarkFull()                     // 魔力之源回满
(a *HpAccumulator) Apply(hp) int64                // 累加变化
(a *HpAccumulator) Current() int64
(a *HpAccumulator) Hearts() float64               // 折算心数
```

单测 7 项全过：`go test ./internal/scene/ -run "TestSubRoleHp|TestDeath|TestHpAcc"`

## 六、掉落伤害实测

| 落差 | 扣血 |
|------|------|
| 9.7m | 0（未触发）|
| 9.9m | 0（未触发）|
| 更高 | 1（轻伤）|
| 摔死 | 6 |

**约 10m 以内的落地不扣魔力值**。

`SAFE_CANCEL_HEIGHT_CM = 1500`（15m）目前是保守值，真实摔伤阈值在 10~15m 之间，
需受控实验定位。

## 七、界面

魔力耗尽弹窗已存档：`D:/Portable/rkc_ctl/ui_魔力耗尽.png`（1580 KB，1923×1125）

```
文案: Pal魔力耗尽了…即将返回最近的安全区域
      点击即刻前往
暗示: 这不是「死亡」而是「强制传送回安全区」
```

后续做图色判断时可用这张图做模板匹配基准。