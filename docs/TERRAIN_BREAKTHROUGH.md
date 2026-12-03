# 真实地形数据：突破与接入

> 本文记录一个**重大纠正**：之前判断「解包无地形模型」是**错的**。

## 错误在哪

`scripts/unpack.sh` 的 `defaultExcludes` 里有：

```
NRC/Content/ArtRes/   # 注释写着「三维美术/网格/材质/动画/特效，占 74G/80G」
```

而 **Landscape 高度图正好在** `ArtRes/Level/Game/BigWorld/L_Bigworld_01_Release/Heightmap/` 下面。

加 `--no-exclude` 就全部出来了。**不是数据不存在，是默认排除掉了。**

PAK 本身完好（320 个 pak / 67GB / 1,099,137 个文件），不需要 repak/UnrealPak/FModel，
现有 CUE4Parse（`/opt/src/C4P`，已含 `GAME_RocoKingdomWorld`）直接能读。

## 数据规格

| 项 | 值 |
|---|---|
| 瓦片数 | **380**（x 10–29, y 13–31） |
| 拼接后网格 | **2521 × 2395** |
| 覆盖范围 | **5.042 × 4.79 km** |
| 间距 | 200 cm = **2 m** |
| 格式 | uint16 小端，行主序，`0xFFFF`=nodata |
| 原点 | (256800, 332400) cm |
| 高度公式 | `worldZ_cm = 40000 + (raw - 32768) / 128 * 200` |
| 精度 | 1 raw LSB = **1.5625 cm** |
| 落差 | **577.1 m**（-111.1 ~ 466.0 m） |
| 空洞 | **0**（无 nodata texel） |

## 决定性验证

| 验证项 | 结果 |
|---|---|
| 与 UE `CachedLocalBox` 对比 | **60/60 瓦片，误差 0.0 uu** |
| 跨瓦片接缝 | 127 个采样点差值 **0** |
| 与 36609 个 AREA_CONF 锚点交叉验证 | `\|dz\|` 中位数 **1.06 m** |
| **与玩家实时位置对比** | 玩家 z=23.0m，查询 z=23.0m，**误差 -0.0m** |

最后一条是**运行时实测**，最有说服力。

## 代码接入

`rkcctl/heightfield.py`：

```python
hf = HeightField("data/heightfield.raw", "data/heightfield.json")
hf.height_at(x_cm, y_cm)          # 世界 z（厘米）
hf.height_at_m(x_m, y_m)          # 米
hf.slope(x, y)                    # 坡度 dz/dxy
hf.gradient(x, y)                 # (dz/dx, dz/dy)
hf.profile(x, y, brg, dist)       # 沿方位高程序列
hf.max_drop(x, y, brg, dist)      # 沿方位最大落差
hf.find_landing(x, y, max_dist)   # 最近平坦降落点
```

`probe.py` 的 `probe_path` 现在**优先查高度图**，不再依赖「走过的记忆」。

## 实测预判效果

从玩家位置 (4358m, 6912m, 23.0m) 向 8 方向各探 30m：

| 方向 | 最大落差 | 预判结果 |
|---|---|---|
| 0° | -21.3 m | 10m 处陡坡，**15m 处悬崖 14.9m** |
| 45° | -18.2 m | 25m 处陡坡，**30m 处悬崖 18.0m** |
| 90° | -3.5 m | 安全 |
| 135° | -1.4 m | 安全 |
| 180° | -1.2 m | 安全 |
| 225° | -3.9 m | 30m 处陡坡 |
| 270° | -3.2 m | 安全 |
| 315° | -18.0 m | **20m 处悬崖 16.8m** |

**这是真实地形预判，不是估算。**

## 对安全策略的意义

| 之前的方案 | 现在 |
|---|---|
| 靠轨迹累积，没走过就是空白 | **全覆盖，无需先跑一遍** |
| AREA_CONF 判可走（实测仅 41% 准确） | **真实高度，误差 0** |
| 悬崖检测靠猜 | **精确到 1.56cm** |
| 应急降落点靠试 | **find_landing 直接算** |

## 数据文件

| 文件 | 大小 | 说明 |
|---|---|---|
| `heightfield.raw` | 12.1 MB | 2521×2395 uint16 |
| `heightfield.json` | 470 B | 原点/间距/公式/验证记录 |
| `relief_color_2048.png` | 1.2 MB | 彩色地形图 |
| `hillshade_2048.png` | 2.5 MB | 山体阴影图 |

服务器 `/root/hm/` 保留可复现脚本（decode.py / validate2.py / tiles.pkl）。