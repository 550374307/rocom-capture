# 洛克王国 pak 解包完全指南（逆向流程沉淀）

> 目的：下次要重新解包游戏资源时，直接照本指南走，不用再找半天。
> 最后验证：2026-12-06，全部步骤在 192.168.5.223 上实测通过。

## 一、AES 主密钥（最关键的一步）

**pak 是 AES-256 加密的**，密钥不在 exe 里明文，来源是：

```
/opt/src/rocom-parse/scripts/unpack.sh 内置:
DEFAULT_AES=0x34254D23E47299B3B7F6C4CFDE9BD0688703446D9D8F37B2EBDDDE5B06ED5ADF
```

同一把 key 也配置在 Windows FModel 的 AppSettings.json → AesKeys 里。
换游戏版本若解包失败，先用这把试；不行再去 FModel 社区 key 池找新版。

## 二、解包工具链（不要用 repak！）

**repak（Rust）编译过但不可用** —— 本游戏 pak 是魔改版：

- footer magic 是自定义的 `e1126f5a`（标准 UE 是 `5a6f12e1`）
- pak 条目加密策略有非官方修改（Flags 高 6 位存策略）
- repak 报 `version unsupported or is encrypted` 就是这个原因

**正确工具**：CUE4Parse 的 whoisnian/rocom 分支（C#），位于：

```
/opt/src/C4P/CUE4Parse          # 仓库本体, git branch = rocom
/opt/src/rocom-parse/scripts/unpack/   # NrcUnpack C# 工具
/opt/src/rocom-parse/scripts/unpack.sh # 封装脚本
```

## 三、环境要求

```
dotnet SDK 10+     # 223 已装 10.0.404 (/usr/bin/dotnet)
java 21 + unluac   # 223 已装: /opt/unluac/unluac.jar (反编译 luac 用)
python3 + pycryptodome(模块名 Cryptodome)  # apt 装 python3-pycryptodome
```

## 四、目录结构（223 上）

```
/root/Downloads/rocom/Paks/     # 游戏原始 pak(320 个分片, 从 Windows E:/Games 复制)
/root/Downloads/rocom/parsed/   # 解包产物(虚拟路径镜像)
/opt/src/C4P/CUE4Parse          # CUE4Parse rocom 分支
```

**注意 CUE4Parse 目录布局坑**：脚本要求 `$CUE4PARSE_DIR/CUE4Parse/CUE4Parse.csproj` 存在，
而实际布局是 `/opt/src/C4P/CUE4Parse/CUE4Parse.csproj`（少一层）。
解决办法是软链：

```bash
ln -sfn /opt/src/C4P /root/Git/CUE4Parse
# 验证: test -f /root/Git/CUE4Parse/CUE4Parse/CUE4Parse.csproj && echo OK
```

## 五、标准解包流程

```bash
# 1. 全量解包(排除美术/音频等 74G 运行时资源)
cd /opt/src/rocom-parse
bash scripts/unpack.sh

# 2. 只解某个前缀(快, 增量)
bash scripts/unpack.sh --filter NRC/Content/ScriptC

# 3. 解包后自动跑:
#    a) bin2json.py: .bytes -> .json (Bin 配置表转可读 JSON)
#    b) decompile_luac.sh: .luac -> .lua (unluac 反编译)
#    若提示 unluac 未找到, 手动: java -jar /opt/unluac/unluac.jar xxx.luac > xxx.lua
```

## 六、关键数据文件位置（解包后）

```
parsed/NRC/Content/ScriptC/Data/Bin/BinDataCompressed/
  BALL_ACT.json           # 30 球种弹道参数(Strength/Gravity/Bounciness/Friction)
  BALL_CONF.json          # 球种基础配置(捕捉率/图标/solid_ball_act)
  SCENE_ABILITY_THROW_CONF.json  # 投掷 pitch/yaw 限制
  THROW_FUNC_CONF.json    # 投掷函数
  NPC_GLOBAL_CONFIG.json  # 有效捕捉半径等全局参数

parsed/NRC/Content/ScriptC/NewRoco/Modules/Core/NPC/PetBall/
  BP_NPCItemBase_C.lua    # 球实体: 弹跳/摩擦/重力/捕捉判定 全部逻辑

parsed/NRC/Content/ScriptC/NewRoco/Modules/Core/Scene/Ability/ThrowBall/
  BP_ThrowBallBase_C.lua  # 投掷能力基类(ThrowBuff 检查)
  BP_AimThrowBall_C.lua   # 瞄准球
  ...9 个 BP
```

## 七、本游戏 pak 的魔改点（给后来者）

1. footer magic: `e1126f5a`（字节序 5a 6f 12 e1 的小端读法）
2. FPakInfo.HasEncryptionStrategy + FPakEntry.Flags 高 6 位存加密策略
   —— 缺这两修复时 ver11 大条目(>=1024块)损坏
3. 索引 AES-256 加密（CBC? 实测 ECB 可解）

## 八、教训（本次踩过的坑）

- repak 编译成功不代表能用：先确认 magic，魔改版直接放弃
- Cargo.lock 的 libloading 0.9 需要 rustc 1.88：apt 的 1.85 编不过，
  要 rustup 装 stable（但 223 出网 DNS 偶发失败，重试即可）
- /tmp 是 tmpfs 只有 3.9G：rustup 下载前先清 /tmp/go-link-* /tmp/go-build*
- CUE4Parse 目录层级：脚本要两层嵌套，实际仓库一层，用软链 `ln -sfn /opt/src/C4P /root/Git/CUE4Parse`
- 构建报 CS0006 Metadata 找不到：清 obj/bin 缓存重跑
- python3-pycryptodome 的模块名是 `Cryptodome` 不是 `Crypto`（Debian 打包）
