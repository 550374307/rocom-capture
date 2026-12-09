# UI 认知模型（界面 - 操作 - 转移）

> 2026-12-09。用户要求：
>
> 「能通过逆向UI间的连接关系，来形成你对进行什么操作后能到什么UI
>   有个你自己的认知，形成你自己的数据库、认知模型吗」

## 一、三层数据

```
nodes[]  界面节点  {id, name, aliases, spec, evidence}
edges[]  转移边    {from, to, trigger, source, confidence, note}
graph    持久化    navdata/ui_graph.json
```

**每条边都带证据等级**，不猜：

| source | 含义 | confidence |
|---|---|---|
| `measured` | 实机验证过 | 1.0 |
| `reverse` | 从逆向数据推导 | 0.6~0.9 |
| `doc` | 文档记载，未验证 | 0.5 |

## 二、数据源

```
F:/Portable/ui_assets_work/ui_specs/*.json   12 界面 121 元素（精确 box）
/f/child-session-client/assets/scenes.json   19 场景 ID
navdata/keybinding_resolved.json             63 键位（权威）
navdata/umg_layout.json                      3148 蓝图（控件树）
UMG_LobbyMain_C.lua                          on_clicked 回调
```

## 三、核心映射（来自 keybinding_resolved.json）

```
id=23  打开菜单界面/退出    Escape
id=25  进入拍照模式        I
id=26  打开地图界面        M
id=27  打开精灵界面        P
id=28  打开任务界面        J
id=29  打开背包界面        B
id=32  打开赛季界面        F1
id=35  打开图鉴界面        F4
```

这正好对应大世界右上角那排键帽 `F1 F2 F3 F4 J P`。

## 四、大世界的出边（13 条）

### 实机验证（confidence 1.0）

```
start(120ms) -> 地图      短按，验证了 240ms 修复
start(700ms) -> 大世界    长按不开界面
back(150ms)  -> 主页/轮盘  这是开轮盘的键
y(150ms)     -> 大世界    y=R 是骑乘，不换界面
x(150ms)     -> 大世界    x=F 是交互，不换界面
```

### 逆向推导（confidence 0.9，待验证）

```
escape -> 主页     m -> 地图     p -> 精灵
j      -> 任务     b -> 背包     f1 -> 赛季手册
f4     -> 图鉴     i -> 拍照
```

**注意**：这些是**键盘键**。手柄映射见下方。

## 五、手柄 -> 键盘的实测映射

```
start       -> M（短按）/ Tab（长按）
back        -> 轮盘菜单（不是 Escape！）
b           -> 关闭（地图 / 轮盘 都用它）
y           -> R（骑乘）
x           -> F（交互）
```

**踩过的坑**：
- `back` 关地图**无效**，必须用 `b`
- `back` 开轮盘，但不是 Escape 的语义
- `start` 按 200~320ms 会触发长按 Tab（战斗中=战报）

## 六、轮盘菜单的点击边

```
主页 --点击[任务]-->      任务
主页 --点击[地图]-->      地图
主页 --点击[图鉴]-->      图鉴
主页 --点击[精灵]-->      精灵
主页 --点击[背包]-->      背包
主页 --点击[S5赛季]-->    赛季手册
主页 --点击[关闭]-->      大世界
```

元素坐标来自 `ui_specs/主页.json`，实测匹配分：

```
静态竖排（最可靠）:  好友 0.9985  邮箱 0.9983  S5赛季 0.9863
                     商城 0.9849  音乐 0.9839  教学 0.9832
右侧轮盘（有动画）:  魔法师手册 0.8756  地图 0.8255
                     任务 0.8122    精灵 0.7555
关闭按钮:            0.9966
```

## 七、坐标偏移（重要的坑）

`ui_assets_work` 的源截图与本机游戏窗口有**固定偏移**：

```
SPEC_DX = +3
SPEC_DY = -39
```

用 16 个元素全图匹配反推得出：左侧竖排 9 个元素 dy 恒定 -38~-40。
原图顶部多约 39px（窗口标题栏）。

**不应用这个偏移，限定区域搜索会失败**（分数从 0.9966 掉到 0.3457）。

## 八、性能优化

```
优化前: best_match 270ms（全图滑动窗口）
优化后: best_match  19ms（限定 box+pad 区域）
match_spec[主页] 16 元素: 127ms

加速 14 倍，分数不变（0.9966）。
```

关键：**已知界面 + 已知元素位置时，不需要全图搜索**。

## 九、用法

```python
from rkc_auto.nav.ui_graph import UIGraph
from rkc_auto.nav import ui_match as UM

g = UIGraph('navdata/ui_graph.json')

# 查某界面能去哪
for e in g.out_edges('ui:大世界', min_conf=0.9):
    print(e['trigger'], '->', e['to'])

# 找路径
path = g.find_path('ui:大世界', 'ui:背包', min_conf=0.9)

# 判断当前在哪个界面
ok, score = UM.is_lobby_menu(shot)
```

## 十、已知限制

1. **`/scene` 接口不可靠**。实测同一画面它报「剧情对话」/「战斗界面-技能」，
   而 ui_match 判据全对。**优先用 ui_match。**
2. **右侧轮盘图标有呼吸动画**，阈值要放宽到 0.70。
3. **只覆盖 12 个界面**（ui_specs 里有的）。
4. **手柄键映射不完整**：UI 键（J/P/F1/F4/I）未测到手柄对应。
5. **点击边未实机验证**（confidence 0.6），需要逐个点击确认。
