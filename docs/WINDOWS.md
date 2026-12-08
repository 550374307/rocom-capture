# Windows 版构建与部署

本程序原本只在 Linux(PVE 透明网关)上跑。2026-12-08 起支持 Windows 本机抓包。

## 1. 交叉编译

在 Linux 上即可产出 exe(无需 Windows SDK、无需 cgo):

```bash
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 \
  go build -trimpath -o rocom-capture.exe ./cmd/rocom-capture
```

产物约 92MB,前端资源已 embed(见 `internal/server/web`),不需要额外文件。

**为什么不需要 SDK**:`gopacket/pcap` 在 Windows 上是**纯 syscall 动态加载**
`wpcap.dll`(`pcap_windows.go` 里 `import "C"` 为 0)。实测产出 exe 的 PE 导入表
只有 `kernel32.dll`,没有 `wpcap.dll`。

对照:`pcap_unix.go` 才有 `import "C"`,Linux 侧走 cgo。

## 2. 运行期依赖: Npcap

Windows 上实时抓包需要 [Npcap](https://npcap.com/#download)(免费)。
安装向导里建议勾选:

- `Install Npcap in WinPcap API-compatible Mode` —— 把 `wpcap.dll` 复制到 `System32`,
  gopacket 默认搜索路径即可命中
- `Support loopback traffic` —— 抓本机回环时用

不勾兼容模式也行:gopacket 会主动去 `C:\Windows\System32\Npcap\` 找
(源码 `npcapPath = "\\Npcap"`)。

### 为什么不内置安装包

Npcap 官方许可明确写:

> The free version of Npcap may be used (but **not externally redistributed**) on up to 5 systems
>
> only Npcap OEM provides a **silent installer**

免费版**禁止对外再分发**,静默安装属 OEM 付费功能。所以启动器只做
「检测 → 从官网实时下载 → 启动官方安装向导」,不转发安装包本身。
详见 https://npcap.com/oem/

## 3. 启动器

`scripts/windows/启动.bat`,流程:

1. 查 `System32\Npcap\wpcap.dll` 与 `System32\wpcap.dll`
2. 已装 → 直接进网卡选择
3. 没装 → `choice` 询问是否下载;选 Y 则用 PowerShell 从官网拉取到
   `%TEMP%\rocom-npcap\`,再 `start /wait` 跑官方安装向导(会弹 UAC)
4. `rocom-capture.exe -list-ifaces` 列网卡,回车自动选或手动输
5. `rocom-capture.exe -iface <网卡> -addr :4939 -tls`

## 4. 与 Linux 部署的差别

| 项目 | Linux(透明网关) | Windows(本机) |
| --- | --- | --- |
| 抓包后端 | AF_PACKET(afpacket, cgo) | Npcap(pcap, 纯 syscall) |
| 是否需转发配置 | 需要(`ip_forward`/nftables/rp_filter) | **不需要**,被动监听本机网卡 |
| 单臂 NAT 去重 | 需要(`ignoreSelfIPs`) | **不需要**(游戏同机,无 SNAT 副本) |
| 额外依赖 | 无 | Npcap 驱动 + DLL |

Windows 下游戏与本程序必须**同一台机器**,且选对游戏流量经过的那张网卡
(有代理/VPN 时要选对应的虚拟网卡)。

## 5. 平台拆分

`internal/livecap/` 三个文件,导出签名一致(`Run`/`ListIfaces`),上层零改动:

| 文件 | build tag | 实现 |
| --- | --- | --- |
| `livecap_linux.go` | `linux` | afpacket + 单臂 NAT 去重 |
| `livecap_windows.go` | `windows` | Npcap;链路层类型以 `h.LinkType()` 为准,不硬编码以太网 |
| `livecap_other.go` | `!linux && !windows` | 明确报错,保证可编译 |

## 6. 打包

```bash
mkdir rocom-win
cp rocom-capture.exe scripts/windows/启动.bat scripts/windows/README.txt rocom-win/
# 用任意 zip 工具打包;文件名用 UTF-8(中文名)
```

## 7. 已知限制

- 未在真机 Windows 上实测过抓包(仅验证了交叉编译与 PE 依赖)。
  首次运行若 `-list-ifaces` 为空,检查 Npcap 是否装在非标准路径。
- 端口 `4939` 被占用时改 `-addr`。
- 数据在 exe 同目录的 `rocom.db`(SQLite),删掉即重置。
