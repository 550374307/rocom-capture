# 逆向对照工作法

> 2026-12-06 确立。YG 的原话：「将抓包最好和游戏逆向出的代码进行对照，可以节省时间」。
>
> 本文是这个方法的操作手册。**每次要解新协议、或怀疑某个字段解错时，先来这里**，
> 不要凭样本猜字段号。

---

## 一、为什么必须对照

单看抓包只能反推字段号，而**字段号与声明顺序不一定一致**，靠样本猜会错得很自信。

这次踩的实例：`0x0202 END_THROW_REQ` 的 `field 16`，

- 我按单字节读 tag，看到 `0x80` → 以为 `field=16, type=0`，值是 `1`，
  于是判定它是 `throw_effect = ThrowEffect.CATCH`
- 实际 `0x80 0x01` 是**双字节 tag**（`field=16`），值是随后的 `b28f06 = 100274`，
  它是 `item_conf_id`（球种）

逆向代码直接给出构造语句，根本不用猜：

```lua
endThrowReq.item_conf_id = Session:GetItemID()
endThrowReq.fly_distance = math.round(math.sqrt(Session:GetFlyDistance()))
endThrowReq.throw_effect = _G.ProtoEnum.ThrowEffect.CATCH
```

**先读逆向，再解抓包** —— 顺序反了会浪费大量时间。

---

## 二、资产位置

| 内容 | 路径（PVE 223 上） |
|---|---|
| 解包产物根 | `/root/Downloads/rocom/parsed` |
| Lua 反编译前文件 | `NRC/Content/ScriptC/**/*.luac` |
| 协议定义 | `NRC/Content/ScriptC/Data/PB/all.pb` |
| 协议枚举/Cmd | `ProtoEnum.luac` / `ProtoCMD.luac` / `ProtoMessage.luac` |
| 输入映射 | `NRC/Content/Input/Mappings/` |

反编译器：

```bash
java -jar /opt/unluac/unluac.jar <file.luac>
```

---

## 三、怎么快速定位

### 3.1 按协议名找发送方

```bash
cd /root/Downloads/rocom/parsed
grep -rl "ZONE_SCENE_END_THROW_REQ" --include="*.luac" NRC
```

这一步能把范围从几万个文件缩到几个。**先做这个，再反编译**，
否则会去读一堆无关的 UI 文件。

### 3.2 按字段名反查

字段名直接存在 `all.pb` 里，能拿到声明顺序：

```bash
python3 - <<'EOF'
d = open("/root/Downloads/rocom/parsed/NRC/Content/ScriptC/Data/PB/all.pb","rb").read()
i = d.find(b"EndThrowReq")
seg = d[i:i+700]
txt = "".join(chr(c) if 32 <= c < 127 else "\n" for c in seg)
print([l.strip() for l in txt.split("\n") if len(l.strip()) > 1][:30])
EOF
```

**注意**：这是声明顺序，不等于 wire 上的字段号。仍需实测校验
（见第四节），或者直接读逆向代码里的赋值。

### 3.3 按行为找实现

知道了「命中目标」这件事，搜函数名的动词往往比搜协议名更快：

```bash
grep -rl "is_back_stab\|throw_target_npc_infos" --include="*.luac" NRC
```

---

## 四、对照的三种手段

### 4.1 逆向 → 抓包（验证字段含义）

从 Lua 里读出「这个字段被赋了什么」，再到抓包里找对应值。

实例：`is_back_stab` 由
`SceneUtils.TriggerBackwardCatch(CatchTarget, actDir)` 算出，
所以在抓包里找那个「背刺时值为 1」的字段 —— 定位到 `ThrowTargetNpcInfo.field 9`。

### 4.2 抓包 → 逆向（解释异常值）

样本里出现解释不了的值时，去逆向找它的来源。

实例：`0x0202` 有两种长度（88 / 136）。逆向看到
`for _, Target in ipairs(AllCatchTargets) do ... table.insert(..., targetInfo) end`
—— 空投时列表为空，所以长度短。长度差异就解释清楚了。

### 4.3 跨包交叉校验（最硬的验证）

**同一个值出现在两个包里，必须相等。** 这是不需要读逆向也能用的自检。

实例：`0x0200` 的 `field 4` 与 `0x0202` 的 `field 16` 都是 `item_conf_id`，
同一发球里必须相同。我把它写成了单测断言：

```go
if r.ItemConfID != 100274 {
    t.Errorf("item_conf_id = %d, want 100274", r.ItemConfID)
}
```

这条断言当场揪出了「把 field 16 当成 throw_effect」的错。

---

## 五、这次的完整案例：命中目标到底在哪个包

### 5.1 错误的初始判断

上一版把命中信息（坐标/精灵/背刺）挂在 `0x0206 PROCESS_THROW_REQ` 上。
理由是「球命中精灵时应该有这个包」。

**实际数据**：`has_target=4`，但 `target_x<>0` 是 **0**、`is_back_stab=1` 是 **0**。
即四发记录都标了「有目标」，但坐标和背刺全空。

### 5.2 逆向给出的答案

```bash
grep -rl "PROCESS_THROW\|ProcessThrow" --include="*.luac" NRC
# → 只有 ThrowLightBallSession（魔法星光球）等少数文件
```

`ThrowLightBallSession.luac`：

```lua
local TargetNpcInfos = self:CheckRevealNpc(Range)
if not table.isNil(TargetNpcInfos) then
  Req.throw_target_npc_infos = TargetNpcInfos
  SendWithHandler(ZONE_SCENE_PROCESS_THROW_REQ, ...)
```

**`0x0206` 是「星光球飞行中揭示周围 NPC」，与丢球不是一条链路。**

真正的命中数据在 `CatchPetComponent:StartCatchPetInner()`：

```lua
local endThrowReq = ProtoMessage:newZoneSceneEndThrowReq()
endThrowReq.throw_id = Session:GetThrowID()
endThrowReq.fly_distance = round(sqrt(Session:GetFlyDistance()))
endThrowReq.item_conf_id = Session:GetItemID()
for _, Target in ipairs(AllCatchTargets) do
  targetInfo.npc_id = Target.serverData.base.actor_id
  targetInfo.npc_conf_id = Target.config.id
  targetInfo.is_back_stab = is_back_stab
  targetInfo.env_type = ...
  targetInfo.movement_mode = ...
  table.insert(endThrowReq.throw_target_npc_infos, targetInfo)
end
SendWithHandler(ZONE_SCENE_END_THROW_REQ, endThrowReq, ...)
```

### 5.3 定位字段号

用 136 字节样本（带 1 个目标）反推，再用 88 字节样本（空投）对照：

| 字段 | 含义 | 实测值 | 备注 |
|---|---|---|---|
| 1 | `throw_type` | 1 | |
| 2 | `gid` | 741 | |
| 3 | `throw_id` | 0/1/2 | 空投时也会出现 |
| 4 | `throw_target_npc_infos` | 35 字节/项 | 仅 len=136 有 |
| 7 | `fly_distance` | 523~1706 | 仅 len=136 有 |
| 16 | `item_conf_id` | 100274 | **双字节 tag** |

`ThrowTargetNpcInfo` 内层：

| 字段 | 含义 | 实测 |
|---|---|---|
| 1 | `npc_id` | 9252649407629889117 |
| 2 | `npc_conf_id` | 10843 |
| 4 | `option_id` | 1 |
| 5 | `npc_ai_status` | 0 |
| 9 | `is_back_stab` | 1（背刺） |
| 12 | `npc_logic_id` | 1 |
| 13 | `npc_refresh_type` | 1 |

### 5.4 长度判形态

| 长度 | 含义 |
|---|---|
| 88 | 空投（无 `throw_target_npc_infos`） |
| 136 | 带 1 个目标 |

---

## 六、踩过的坑

### 坑 1：单字节读 tag

`0x80 0x01` 是双字节 tag（`field=16`）。手写 Python 解析时按
`tag = body[i]` 读，会把它当成 `field=16, type=0`，然后拿下一个字节当值，
结果是 `1` —— 看起来完全像一个布尔量，非常具有欺骗性。

**务必用 `protowire.ConsumeTag`**（Go）或等价的 varint tag 解析，
不要自己按单字节切。

### 坑 2：抓包 dump 是异步追加的

`grep` 一个正在写入的 dump 文件，同一轮里前后两次 grep 可能拿到不同的最后一行。
排查时曾因此得到「field 16 = 1」和「field 16 = 100274」两个矛盾结论。

**取样本要一次性取完并存下来**，不要在排查过程中反复 tail。

### 坑 3：日志没打出来不等于代码没执行

`journalctl` 的 `--since` 与 grep 组合容易漏。诊断日志明明加了却没看到，
一度以为分支没走到。后来放宽时间窗口才看到。

排查「代码有没有执行」优先用**数据落库结果**，而不是日志。

### 坑 4：把「罕见」当成「偶发」

提交说明里写「`0x0206` 确实存在但罕见，常规投掷不走它」——
方向对了，但据此把命中数据挂在它上面。

「罕见」和「属于另一条链路」是两回事。发现某个包频率极低时，
应该去查**它的发送方是谁**，而不是假设「下次会来」。

---

## 七、流程清单

解一个新协议时按这个顺序：

1. `grep -rl <协议名> --include="*.luac"` 找发送方文件
2. 反编译该文件，读构造请求的那段代码（找 `newXxxReq` 或 `SendWithHandler`）
3. 抄下每个字段的赋值来源，写进代码注释
4. 抓一个真实样本，验证字段号（注意双字节 tag）
5. 写单测，用**真实样本字节**而不是构造的假数据
6. 加一条**跨包交叉校验**断言（同一值在两个包里必须相等）
7. 部署后看落库数据是否非空 —— 空值说明字段解错了
