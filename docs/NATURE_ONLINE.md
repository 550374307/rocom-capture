# 性格、六维与同世界玩家数据(2026-12-08)

本文记录三项在 Web 侧新增展示的数据来源与判别方法。前两项是「个体属性」的解析口径,
第三项是「同世界其他玩家」能拿到什么。

---

## 1. 性格的固定增减(30 种,与个体无关)

每种性格 **+10% 一维、-10% 另一维**,完全是静态规则。玩家记不住,故前端直接标出来。

**映射来源**:`NATURE_CONF` 的 `positive_effect`/`negative_effect`,取值是 **79–84** 编码:

```
79 = 生命   80 = 物攻   81 = 魔攻   82 = 物防   83 = 魔防   84 = 速度
```

**校验方法**:用 800 只已捕捉宠物的六维实测值反推 —— `PetData.attribute_info.` 某两维的
`±1` 标记(客户端按 `NATURE_CONF` 现算,协议里 `PetAttributeData` **没有** nature 字段)。
正负两侧各命中 5 次、**映射唯一无歧义**,与接口输出逐条比对 30/30 全一致。

| 性格 | +10% | -10% | 性格 | +10% | -10% |
| --- | --- | --- | --- | --- | --- |
| 大胆 | 物攻 | 物防 | 警惕 | 魔防 | 物攻 |
| 固执 | 物攻 | 魔攻 | 温顺 | 魔防 | 物防 |
| 调皮 | 物攻 | 魔防 | 害羞 | 魔防 | 魔攻 |
| 勇敢 | 物攻 | 速度 | 慎重 | 魔防 | 速度 |
| 逞强 | 物攻 | 生命 | 焦虑 | 魔防 | 生命 |
| 稳重 | 物防 | 物攻 | 胆小 | 速度 | 物攻 |
| 天真 | 物防 | 魔攻 | 急躁 | 速度 | 物防 |
| 懒散 | 物防 | 魔防 | 开朗 | 速度 | 魔攻 |
| 悠闲 | 物防 | 速度 | 莽撞 | 速度 | 魔防 |
| 坦率 | 物防 | 生命 | 热情 | 速度 | 生命 |
| 聪明 | 魔攻 | 物攻 | 沉默 | 生命 | 物攻 |
| 专注 | 魔攻 | 物防 | 忧郁 | 生命 | 物防 |
| 偏执 | 魔攻 | 魔防 | 平和 | 生命 | 魔攻 |
| 冷静 | 魔攻 | 速度 | 粗心 | 生命 | 魔防 |
| 理性 | 魔攻 | 生命 | 踏实 | 生命 | 速度 |

**一个配置坑**:`NATURE_CONF` 有 **31 行**,第 31 行又叫「平和」,但 `pos/neg` 与 28 号**互换**
(28: +生命 −魔攻;31: +速度 −生命)。游戏内实际只有 30 种,接口按 1–30 截断并按名去重,
否则「平和」会被 31 号覆盖成错误的增减。

接口:`GET /api/natures` → `{natures:[{id,name,pos,neg,posName,negName}],count}`。

---

## 2. 六维与个体值的展示口径

`PetData.attribute_info` 六维(`hp/attack/spAttack/defense/spDefense/speed`)每维三项:

- `total_race` 种族值
- `talent` / `talent_add_value` 个体值(天分,1–10)
- `base_value` 基础值

`internal/pet.ToPet` 解析成 `Stat{value, talentLv, nature}`,`nature` 是 ±1 的性格增减
(按 `NATURE_CONF` 现算)。前端在捕获事件与对战卡片上按「值 + 个体值 + ▲▼」展示。

**战斗中拿不到**:解 12694 字节的战斗进场 `raw`,全包扫 `PetData.nature` 与
`attribute_info` —— 服务器在战斗侧**不下发性格,也不下发六维**,只有 `total_race` 一类的空壳。

### 性格占位值的判别

文档别处记录过 `npc_base.nature` 恒为 30(占位常量)。既然 30 本身是有效性格(「踏实」),
怎么区分「占位」和「真的踏实」?

**判据不用 id,用配套数据**:真实性格必然配一套完整六维
(`attribute_info` 六维的 `total_race`/`talent`/`base_value` 都有值);
占位常量不带 `attribute_info`。故 `internal/pipeline/battle.go` 的 `natureHasEffect()`
检查六维是否齐全 —— 齐全才认,否则置空标未知。这样无论占位换成几号性格都不会误判。

(原实现是无条件 `pd.Nature = nil`,会误伤真下发的情况,已改。)

---

## 3. 同世界其他玩家(大世界联机)

**结论:在好友世界里同行时,服务器会把对方的完整实体下发到本机** —— 这是客户端画对方角色/
丢球/捕捉动画的刚需,不是观战。

协议:`ActorInfo` 有 4 种 detail 类型,其中 **`avatar(12)` 是其他玩家**,共 44 个字段。
此前只解析 `npc(11)`,从未处理 `avatar`。

能拿到:

| 数据 | 字段 |
| --- | --- |
| 名字/等级/坐标/朝向 | `base(1)`、`move_info(29)` |
| open_id | `avatar_base(47).open_id(1)` |
| 他丢出的精灵 | `throwed_pet_infos(9)` = gid + npcId |
| 他的捕捉记录 | `catch_record_info(37).catch_info(1)` |
| 牵手/同行状态 | `relation_interact(35)`: type/status/uin1p/uin2p |
| 战斗状态 | `inner_battle(33)` |
| 他身边的场景宠 | `scene_pet_info(17).pet_infos(1)` |

**拿不到**:对方的背包/宠物盒/蛋/货币(那些在 `PlayerInfo` 里,只发给本人);也没有聊天文本
(只有 `chat_bubble_info`)。

**踩过的坑**:

- `inner_battle(33).info` 存在 **不等于**在战斗 —— 服务器给所有玩家都发这个空壳。
  判据是 `battle_state != 0` 或带 `side_a_pets`/`side_b_pets`,否则会把全场都标成战斗中。
- `uin` 常常是 0:`ActorInfo_Base.owner_id(6)` 在 AOI 增量更新里经常缺省,
  真实 uin 要从 `relation_interact.uin1p/uin2p` 拿。
- `throwed=0 / catch=0` 很常见:`throwed_pet_infos` 与 `TogetherCatchInfo` 是
  **瞬发事件**,只在那几秒的包里,移动采样里没有。
- 服务器按 AOI 增量下发 avatar(只带变化字段),故必须**按 actorID 合并**,
  不能整体覆盖,否则名字/关系会被空值冲掉(`internal/pipeline/avatars.go`)。
