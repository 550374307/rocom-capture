# Android 支持

> 目标：覆盖 **Android 9 – 17**，用 VpnService 建立本地 VPN 接管游戏流量后抓包。
> 思路与手机版 Tailscale 相同（建 tun 设备 + 用户态转发）。

## 一、为什么可行（关键事实，均已实测）

| 事实 | 验证方式 | 结论 |
| --- | --- | --- |
| 项目本身**零 cgo** | `grep -rln 'import "C"' internal/` 只命中注释 | 交叉编译**不需要 NDK/SDK** |
| `gopacket/reassembly`、`layers` 纯 Go | 逐包检查 `import "C"` | 可直接编到 android/arm64 |
| 核心模块可编 | `CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build ./capture/` | **退出码 0** |
| `syscall.Dup/Close` | dup(2) 自 API 1 起即有 | **Android 9–17 全支持** |

## 二、必须修正的 build tag（踩过的坑）

**`GOOS=android` 时 `linux` 标签同时成立。**

实测：在 android 目标下引用标了 `//go:build linux` 的符号**成功**，
引用标了 `//go:build !linux && !windows` 的符号**失败**。

后果：原有 `livecap_linux.go`（依赖 `gopacket/afpacket` = cgo）会被带入 Android 编译，
**不改就编不过**。

修正：

| 文件 | 原 tag | 新 tag |
| --- | --- | --- |
| `livecap_linux.go` | `linux` | `linux && !android` |
| `livecap_other.go` | `!linux && !windows` | `!linux && !windows && !android && !ios` |
| `livecap_android.go` | — | `android` |
| `livecap_windows.go` | `windows` | 不变（windows 与 android 互斥） |

## 三、参考实现的解包结论

参考 `Re洛克工具箱4.1.0.apk`（4.1 MB）的解包结果：

| 项 | 观测 |
| --- | --- |
| `lib/` 目录 | **不存在** → 无原生库，纯 Kotlin |
| 抓包类 | `com.roco.capture.CaptureVpnService`（VpnService）<br>`TunForwarder$TcpConn`（用户态 TCP 转发）<br>`Packets.kt`（拆包） |
| 清单权限 | `BIND_VPN_SERVICE`、`FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_SPECIAL_USE`、`INTERNET`、`POST_NOTIFICATIONS`、`DUMP` |
| UI | `assets/web`（2.8 MB：index/about/result.html + js/css/data） |
| 原生↔网页桥 | `window.__rocoVpnResult` |

**我们不必照抄 Kotlin**：核心 `capture.Engine` 是纯 Go，可直接复用。

## 四、我们的 Android 实现

文件：`internal/livecap/livecap_android.go`

```go
// Kotlin 侧: VpnService.Builder.establish() 拿到 ParcelFileDescriptor
RunFromFD(e *capture.Engine, fd int) error   // 阻塞, 建议独立线程
```

要点：

1. **fd 所有权**：先用 `syscall.Dup` 复制一份再包成 `os.File`，
   只关副本 —— 原 fd 仍归 Kotlin 的 `ParcelFileDescriptor`，否则 VpnService 会崩。
2. **链路层探测**：tun 读出来是**裸 IP 包**（无以太网头）。
   `probeLinkType` 读首包高 4 位判断 IPv4(4)/IPv6(6)，
   **探测到的那一包会缓存**（`pending`），不会丢。
3. **切包**：gopacket 的 `PacketDataSource` 要求一次返回**恰好一个包**，
   而 tun 的 read 是变长块（可能半包，也可能粘包）。
   `fdReader.ReadPacketData` 按 IP 头总长度字段切分：
   - IPv4：`[2:4]` 总长（BE）
   - IPv6：`40 + [4:6] payload length`
4. **不做 ignoreSelfIPs**：tun 里只有被路由进来的包，不会有 SNAT 副本。
5. `Run(iface)` 保留为占位（返回错误），只为让 `cmd/*` 在 android 下仍能编译。

## 五、GitHub Actions

`.github/workflows/build.yml`：

| Job | 目标 | cgo | 说明 |
| --- | --- | --- | --- |
| `android` | android/arm64 | **0** | 先单独编 `livecap`（确保抓包源没退化成 cgo），再编全部 |
| `desktop` | linux/amd64 | 1 | afpacket 需要 |
| `desktop` | linux/arm64 | 1 | 需 `gcc-aarch64-linux-gnu` |
| `desktop` | windows/amd64 | 0 | Npcap 纯 syscall |
| `release` | — | — | 打 `v*` tag 时挂 Release |

## 六、还差的部分（未做，需要真机）

- [ ] **JNI 桥**：Kotlin 侧把 fd 传给 Go。
      两条路：`gomobile`（需 cgo/NDK）或 `syscall` 直读（保持零 cgo，推荐）。
- [ ] **VpnService 配置**：`Builder` 的 `addAddress`/`addRoute`/`setSession`，
      以及 `addAllowedApplication` 只接管游戏包（避免影响其它 App）。
- [ ] **前台服务 + 通知**：Android 8+ 长跑 VPN 必须前台服务，否则被系统杀。
- [ ] **WebView 壳**：加载 `assets/web`；Go 起的 HTTP server 绑 `127.0.0.1`。
- [ ] **Gradle 打包 + 签名**。
- [ ] **真机验证**：抓包是否真能收到游戏包（最大不确定性）。

## 七、分段风险

| 阶段 | 内容 | 风险 |
| --- | --- | --- |
| 1 | build tag 修正 + 编译通过 | ✅ 已完成 |
| 2 | GitHub Actions | ✅ 已完成 |
| 3 | fd → gopacket 喂包层 | ✅ 已写（**未经真机验证**） |
| 4 | JNI + VpnService 壳 | ⬜ 待做，需 Kotlin/NDK |
| 5 | 真机联调 | ⬜ 待做，需设备 |
