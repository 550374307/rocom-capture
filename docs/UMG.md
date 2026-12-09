# UMG 布局提取（权威 UI 坐标）

> 2026-12-09。解决「场景锚点绑定账号」问题的根本方案。
> 完成度：3148 个蓝图 / 55320 个控件全部导出。

## 一、为什么需要这个

历史遗留的场景锚点（`assets/anchors/` 187 个）是从**特定账号的截图**里截的：

```
大世界/a01_46x47.png   = 橙色精灵头像（某个账号队伍里的某只）
大世界/a02_60x40.png   = 白色精灵头像
轮盘/a00_46x47.png     = 同一只橙色精灵
```

换账号、换精灵、换队伍就失效。用户指出：

> 「左上角用户信息的卡片是动态的，每位玩家都不一样」

而 UMG 蓝图里的布局是**游戏代码常量**，与账号无关。

## 二、快速上手

```bash
# 1. 提取（从已解包的 json 里抽布局）
cd /opt/src/rocom-parse
python3 scripts/umg_layout.py

# 输出 /tmp/umg_layout.json（18MB，3148 蓝图 / 55320 控件）
```

数据已入库：

```
navdata/umg_layout.json      18MB   全部 3148 个蓝图
navdata/umg_layout_ui.json   2.5MB  只含 UI 相关 557 个
```

## 三、数据结构

每份蓝图一条记录：

```json
{
  "file": "NRC/Content/.../Res/Ability/UMG_Ability_Main_Slot.json",
  "umg": "UMG_Ability_Main_Slot",
  "root": "WidgetTree.CanvasPanel_4",
  "n_widgets": 6,
  "widgets": [
    {
      "slot": "CanvasPanelSlot_0",
      "content": "WidgetTree.BP_UIIcon",
      "idx": 29,
      "kind": "point",
      "x0": 898, "y0": 478, "x1": 1023, "y1": 603,
      "w": 125, "h": 125,
      "anchor": [0.5, 0.5, 0.5, 0.5],
      "align": [0.5, 0.5]
    }
  ]
}
```

坐标已折算成 **1920x1080 屏幕像素**（可直接与截图对齐）。

## 四、UE UMG 布局语义

`CanvasPanelSlot` 的三个字段：

```
Anchors.Minimum/Maximum   归一化锚点 (0,0)=左上 (1,1)=右下
Offsets.Left/Top/Right/Bottom
  · 点锚点 (min==max): Left/Top=相对锚点偏移, Right/Bottom=宽高
  · 拉伸锚点 (min!=max): Left/Top/Right/Bottom=四边内缩
Alignment                 控件枢轴 (0.5,0.5)=中心
```

折算公式：

```python
# 拉伸
x0 = minX*W + L;  x1 = maxX*W - R
# 点锚点
cx = minX*W + L;  w = R
x0 = cx - w*alignX;  x1 = x0 + w
```

**坑：CUE4Parse 对数值 0 有时输出 `null`**，读取时要当 0 处理。

## 五、实测样例

### 大世界能力槽（`UMG_Ability_Main_Slot`）

```
WidgetTree.BP_UIIcon   x=898 y=478 w=125 h=125  anchor=[0.5,0.5,...]   <- 图标
WidgetTree.Image_Bg    x=896 y=476 w=127 h=127  anchor=[0.5,0.5,...]   <- 背景
WidgetTree.OptFor      x=960 y=540 w=0   h=0    anchor=[0.5,0.5,...]   <- 屏幕正中
WidgetTree.FX_line1    x=862 y=437 w=200 h=200  anchor=[0.5,0.5,...]
```

### 顶部罗盘（`UMG_Compass`，13 控件）

```
RetainerBox_221   x=585 y=0   w=750 h=150  anchor=[0.5,0.0,0.5,0.0]
MapBtn            x=585 y=0   w=750 h=150  anchor=[0.5,0.0,0.5,0.0]
CompassRoot       x=670 y=-3  w=580 h=150  anchor=[0.5,0.0,0.5,0.0]
TaskLayer         x=586 y=0   w=748 h=150  anchor=[0.5,0.0,0.5,0.0]
```

全部锚定顶部居中 —— 这是**所有账号都一样**的固定结构。

## 六、CUE4Parse 构建（踩坑记录）

```
报错: CSC error CS0006: Metadata file
      'obj/Release/net10.0/ref/CUE4Parse.dll' could not be found
```

**根因**：.NET 的引用程序集（`ref/`）默认不生成，而跨项目构建需要它。

**解决**：

```bash
cd /opt/src/C4P
dotnet build CUE4Parse/CUE4Parse.csproj -c Release -p:ProduceReferenceAssembly=true
dotnet build CUE4Parse-Conversion/CUE4Parse-Conversion.csproj -c Release -p:ProduceReferenceAssembly=true

cd /opt/src/rocom-parse
dotnet build scripts/unpack/NrcUnpack.csproj -c Release --no-dependencies
```

关键两点：
1. `-p:ProduceReferenceAssembly=true` —— 生成 `ref/*.dll`
2. `--no-dependencies` —— 避免上层构建触发重新编译下层（会把 ref 清掉）

## 七、磁盘占用

```
原始 pak:      66G
已解包:        14G（ScriptC + 部分美术）
MainUI/Res:    160M（310 个 UMG）
布局清单:      20M
```

**44G 可用空间完全够。** 全量解包 80G 放不下，但也不需要。

## 八、已知限制

1. **不能直接判定「当前是哪个界面」**。布局是静态的，需要配合图像检测或
   场景识别判断控件当前是否可见。

2. **UE 的 visibility / IsEnabled 是运行时状态**，蓝图里只有默认值。

3. **动态内容仍要图像识别**：精灵头像、背包物品、文字内容都是运行时数据。

## 九、后续用法

定点查坐标：

```python
import json
d = json.load(open('navdata/umg_layout.json', encoding='utf-8'))

def find_umg(name):
    return next((r for r in d if name in r['umg']), None)

# 查能力槽位置
r = find_umg('UMG_Ability_Main_Slot')
for w in r['widgets']:
    print(w['content'], w['x0'], w['y0'], w['w'], w['h'])
```

**这才是场景/元素定位的正道** —— 不用再靠截特定账号的图。
