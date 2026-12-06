# 回顾（精灵报告 PetReport）

> 2026-12-06 逆向 + 抓包完整破解。
> 功能入口：魔力之源与噜噜对话，选「回顾」。
> 回顾价值 = 服务器下发的 `total_coin`（洛克贝），已抓包验证全部 522 只精灵。

---

## 一、功能是什么

「回顾」是洛克王国:世界的精灵变现机制：每只精灵根据
**天赋 / 勋章 / 异色 / 血脉 / 玻璃形态** 计算一个回顾价值（洛克贝），
在魔力之源的噜噜处一次性领取全部。

游戏内部名称是 **PetReport（精灵报告）**，不是 Recall/Review/追忆。

---

## 二、协议链路

| 顺序 | opcode | 方向 | 名称 | 说明 |
|---|---|---|---|---|
| 1 | `0x0139` | c2s | `ZONE_SCENE_NPC_DIALOG_SELECT_REQ` | 与噜噜对话选「回顾」 |
| 2 | `0x0252` | c2s | `ZONE_GET_PET_REPORT_INFOS_BY_PAGE_REQ` | 请求报告，f1=页码(0 起) |
| 3 | `0x0253` | s2c | `ZONE_GET_PET_REPORT_INFOS_BY_PAGE_RSP` | **每只精灵的报告**（分页） |
| 4 | `0x0254` | c2s | `ZONE_FINISH_PET_REPORT_REQ` | 完成回顾（领洛克贝） |
| 5 | `0x0255` | s2c | `ZONE_FINISH_PET_REPORT_RSP` | **累计可领洛克贝** |

实测：522 只精灵分 3 页下发，每页约 200 只，单页响应 55~89KB。

---

## 三、字段结构

字段号经 `protoc --decode_raw` 解析 `all.pb` 权威校验。

### 3.1 `0x0253` 响应

\`\`\`
ZoneGetPetReportInfosByPageRsp:
  ret_info(1)  total_page(2)  req_page(3)
  pet_report_infos(4, repeated PetReportInfo)   ← 实测字段 4
\`\`\`

### 3.2 PetReportInfo（每只精灵）

\`\`\`
pet_brief(1)      PetBriefInfo    精灵概要
report_infos(2)   repeated        报告条目（倍率构成）
final_ratio(3)    uint32          最终倍率（1/10000 单位）
base_coin(4)      uint32          基础洛克贝
total_coin(5)     uint32          回顾价值（洛克贝）★
\`\`\`

### 3.3 ReportInfo（报告条目）

\`\`\`
id(1)         uint32             REPORT_COIN_RATIO_CONF 的 id
rcr(2)        ReportCoinRatio    枚举（天赋/勋章/异色/玻璃/血脉）
rcr_param(3)  uint32             参数（天赋档位/奖牌 id）
ratio(4)      uint32             本条倍率（1/10000 单位）
\`\`\`

### 3.4 `0x0255` 完成响应

\`\`\`
ZoneFinishPetReportRsp:
  ret_info(1)
  submit_pet_reward(2)  uint32   累计可领洛克贝总额
\`\`\`

实测：522 只精灵回顾总额 = **10,333,200 洛克贝**（1033 万）。

---

## 四、回顾价值算法

### 4.1 核心公式（522 只样本 100% 验证）

\`\`\`
final_ratio = ∏(每条 report.ratio) ÷ 10000^(n-1)
total_coin  = base_coin × final_ratio ÷ 10000
\`\`\`

即：**每条报告是一个倍率，全部相乘**得到最终倍率。

### 4.2 倍率构成（REPORT_COIN_RATIO_CONF，23 条）

| rcr 枚举 | 含义 | 档位 → 倍率 |
|---|---|---|
| 1 TALENTRANK | 天赋 | 一般般1× / 还不错2× / 相当好3× / 了不起5× |
| 2 MEDAL | 勋章 | 12 种奖牌各 2×（魔法纹章/轻风之息/王国颂歌/晨光破晓/灼日凌空/暮色衔山/星月交辉/大块头/小不点/粗嗓门/婉转声/完美无瑕） |
| 3 MUTATION | 异色 | 异色 5×，噩梦污染可能更高 |
| 4 GLASS_COMMON | 玻璃普通 | 炫彩 1.5× |
| 5 GLASS_HIDDEN | 玻璃隐藏 | 稀有炫彩 |
| 6 BLOOD | 血脉 | 奇异 5× |

实测抓包中的 rcr 分布（522 只）：
- rcr=1 天赋：param 1~4 → 10000/20000/30000/50000（1×/2×/3×/5×）
- rcr=2 勋章：20000（2×）或 30000（3×）
- rcr=3 异色：50000（5×）或 100000（10×，param=1 特殊）
- rcr=6 血脉：50000（5×）

### 4.3 base_coin（PET_REPORT_SCORE_CONF，9 条）

评分表驱动，point 有 150/240/245/320/335/400 六档。
ratio 字段：perfect 12000 / amazing 11000 / good 10000 / normal 9000 /
differentblood 10000 / bossblood 37000(王血!) / glass 15000 / shining 15000 / chaos_two 10000。

**base_coin 最终值直接下发在包里**，不依赖本地配置表。
实测分布：4500（454 只）/ 2400 / 6000 / 4200 / 1200 / 1800 / 3000 / 2100。

### 4.4 上限配置（GLOBAL_CONFIG）

\`\`\`
report_mail_singel_coin_max: 100000   单只上限 10 万
report_coin_split_mail: 80040          超限分邮件
\`\`\`

---

## 五、验证记录

### 5.1 公式验证

用 dump 里 522 只精灵的真实数据验证
`final_ratio = ∏ratio ÷ 10000^(n-1)`：**522/522 吻合，0 只偏差**。

### 5.2 样例（异色小翼龙相关）

\`\`\`
gid=48131 conf=3816001:
  报告 1: id=10010 rcr=2(勋章) param=1030 ratio=20000 (2×)
  报告 2: id=3     rcr=1(天赋) param=3    ratio=30000 (3×)
  final_ratio = 20000×30000/10000 = 60000 (6×)
  base_coin=1800  total_coin=10800 洛克贝
\`\`\`

### 5.3 倍率档位分布（522 只）

1× 126 / 2× 120 / 3× 94 / 4× 18 / 5× 86 / 6× 24 / 10× 18 /
15× 5 / 25× 16 / 50× 5 只。

---

## 六、逆向定位过程

1. `SELECT_CONF.json` 本地化表：选项 1716/1718 =「回顾」
2. `ProtoCMD.luac`：`ZONE_GET_PET_REPORT_INFOS_BY_PAGE_REQ=594`（0x0252）
3. `all.pb` + `protoc --decode_raw`：字段号权威校验
4. `ProtoEnum.luac`：`ReportCoinRatio` 六种枚举
5. 配置表：`REPORT_COIN_RATIO_CONF`（倍率表）、`PET_REPORT_SCORE_CONF`（评分表）
6. UI 代码 `UMG_PetReport_C.luac`：确认客户端只做展示
   \`singleInfo.final_ratio = data.final_ratio / 10000\`
   \`singleInfo.total_coin = data.total_coin\`

**结论：回顾价值由服务器算好下发，客户端与抓包侧都无需自行计算。**
如需估算未回顾精灵的价值，可用本表按天赋/勋章/异色/血脉逐条相乘。

---

## 七、代码实现

| 文件 | 职责 |
|---|---|
| `internal/scene/report.go` | 协议解析（ParsePetReportRsp / ParseFinishPetReportRsp） |
| `internal/store/report.go` | pet_report 表读写与统计 |
| `internal/pipeline/report.go` | 抓包接入（handleReport） |
| `internal/server/api_report.go` | GET /api/script/reports |

接口：

\`\`\`
GET /api/script/reports?account=UID:xxx
→ { stats: {total, totalCoin, maxCoin, byRatio[]}, reports: [...] }
\`\`\`

建表（已并入 store.go schema）：

\`\`\`sql
CREATE TABLE pet_report(
  account TEXT NOT NULL, gid INTEGER, conf_id INTEGER,
  reports TEXT,  -- JSON: [{id,rcr,param,ratio}]
  ratio INTEGER, base_coin INTEGER, total_coin INTEGER,
  updated_at INTEGER, PRIMARY KEY(account, gid)
);
\`\`\`

---

## 八、待办

- [ ] Web 端展示回顾卡片（价值排序 / 倍率分组 / 单只详情）
- [ ] 用倍率表估算「未回顾精灵」的价值（服务器已给全部 522 只，此项可选）
- [ ] 生产部署后验证实时抓包入库
- [ ] 代码提交（等另一个会话的相机改动先提交）
