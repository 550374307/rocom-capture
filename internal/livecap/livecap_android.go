//go:build android

// Package livecap 的 Android 实现: 从 VpnService 建立的 tun 文件描述符读原始 IP 包。
//
// 与其它平台的差别:
//   - 没有 AF_PACKET / Npcap 可用, 抓包源是 Android 的 VpnService(tun)。
//     Kotlin 侧(VpnService.Builder.establish)拿到 ParcelFileDescriptor 后,
//     把 fd 通过 JNI 传给本包 —— 读出来的是**裸 IP 包**(没有以太网头)。
//   - 因此链路层类型固定为 LayerTypeIPv4 / LayerTypeIPv6, 不能用以太网。
//     (与 linux 的 TUN/隧道场景同理, 见 livecap_linux.go 的 etherOrRaw)
//   - 不做 ignoreSelfIPs: tun 里只有被路由进来的包, 不会有 SNAT 副本。
//
// 用法(Kotlin 侧):
//
//	val pfd = builder.establish()
//	Native.startCapture(pfd.fd, port)   // 阻塞, 建议放到独立线程
//
// 注意 fd 的所有权: 本包**不** close 它, 由 Kotlin 侧的 ParcelFileDescriptor 负责,
// 否则 VpnService 会因 fd 失效而崩。
package livecap

import (
	"fmt"
	"log"
	"os"
	"syscall"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/whoisnian/rocom-parse/capture"
)

// AndroidVPNFDKey 是 Kotlin 侧传 fd 的入口参数名(供 JNI 包装层引用, 避免拼错)。
const AndroidVPNFDKey = "rocom_vpn_fd"

// RunFromFD 从已建立的 tun 文件描述符读包并喂给 e。阻塞运行。
//
// fd 必须是 VpnService.Builder.establish() 返回的那个; 本函数只读不写、不关闭。
// 返回错误通常表示 fd 无效或已被关闭。
func RunFromFD(e *capture.Engine, fd int) error {
	if fd < 0 {
		return fmt.Errorf("livecap: 无效的 tun fd %d", fd)
	}
	// 用 os.NewFile 包一层, 避免裸 syscall.Read 的缓冲管理; 关闭权仍归调用方,
	// 这里只取 Read, 不 Close(os.File 的 finalizer 会关掉它, 所以用 dup 出来的副本)。
	dupFD, err := syscall.Dup(fd)
	if err != nil {
		return fmt.Errorf("livecap: dup tun fd 失败: %w", err)
	}
	f := os.NewFile(uintptr(dupFD), "tun")
	if f == nil {
		syscall.Close(dupFD)
		return fmt.Errorf("livecap: 包装 tun fd 失败")
	}
	defer f.Close() // 只关 dup 出来的副本, 原 fd 仍归 Kotlin 侧

	// tun 读出的是裸 IP 包。先按版本号探一次, 决定链路层类型。
	lt, err := probeLinkType(f)
	if err != nil {
		return err
	}
	log.Printf("抓包链路层: %v (Android VpnService tun)", lt)

	src := gopacket.NewPacketSource(newFDReader(f), lt)
	src.NoCopy = true
	e.Process(src)
	return nil
}

// probeLinkType 读第一个包的首字节判断 IP 版本, 并把该包留待后续读取。
//
// 首字节高 4 位即 IP 版本: 4 -> IPv4, 6 -> IPv6。
// 探测到的包会缓存起来, 不会丢。
func probeLinkType(f *os.File) (gopacket.LayerType, error) {
	buf := make([]byte, 65535)
	n, err := f.Read(buf)
	if err != nil {
		return 0, fmt.Errorf("livecap: 读 tun 首包失败: %w", err)
	}
	if n < 1 {
		return 0, fmt.Errorf("livecap: tun 首包为空")
	}
	// 把首包塞回缓冲区, 供 newFDReader 首先吐出。
	pending = append(pending[:0], buf[:n]...)
	switch buf[0] >> 4 {
	case 4:
		return layers.LayerTypeIPv4, nil
	case 6:
		return layers.LayerTypeIPv6, nil
	default:
		return 0, fmt.Errorf("livecap: 无法识别的 IP 版本 (首字节 0x%02x)", buf[0])
	}
}

// pending 缓存探测阶段读到的那一个包。仅由 RunFromFD 的调用序列使用,
// 单次抓包只有一个 goroutine 访问, 无需加锁。
var pending []byte

// fdReader 把 os.File 的字节流切成一个个 IP 包交给 gopacket。
//
// gopacket 的 PacketDataSource 需要 ReadPacketData() 返回**恰好一个包**的字节,
// 而 tun fd 的 read 返回的是变长数据块(可能半个包, 也可能多个包)。
// 这里按 IP 头里的总长度字段切分, 不足则继续读。
type fdReader struct {
	f     *os.File
	buf   []byte // 已读入但未消费
	first bool   // 是否还要先吐出探测阶段缓存的那个包
}

func newFDReader(f *os.File) *fdReader {
	return &fdReader{f: f, first: true}
}

// ReadPacketData 实现 gopacket.PacketDataSource, 返回下一个完整 IP 包的字节。
func (r *fdReader) ReadPacketData() ([]byte, gopacket.CaptureInfo, error) {
	if r.first && len(pending) > 0 {
		r.first = false
		p := pending
		pending = nil
		return p, gopacket.CaptureInfo{CaptureLength: len(p), Length: len(p)}, nil
	}
	for {
		// 先尝试从已缓存数据里切出一个完整包
		if n, ok := packetLen(r.buf); ok && len(r.buf) >= n {
			p := r.buf[:n]
			r.buf = r.buf[n:]
			return p, gopacket.CaptureInfo{CaptureLength: n, Length: n}, nil
		}
		// 数据不够, 再读一块
		tmp := make([]byte, 65535)
		m, err := r.f.Read(tmp)
		if err != nil {
			return nil, gopacket.CaptureInfo{}, err
		}
		r.buf = append(r.buf, tmp[:m]...)
	}
}

// packetLen 从 IP 头算出一个包的总长; 头部还不完整时返回 ok=false。
func packetLen(b []byte) (int, bool) {
	if len(b) < 1 {
		return 0, false
	}
	switch b[0] >> 4 {
	case 4:
		// IPv4: 首部 20 字节起, [2:4] 是总长度(BE)
		if len(b) < 4 {
			return 0, false
		}
		total := int(b[2])<<8 | int(b[3])
		if total < 20 {
			return 0, false
		}
		return total, true
	case 6:
		// IPv6: 固定首部 40 字节, [4:6] 是 payload length(BE), 总长 = 40 + payload
		if len(b) < 6 {
			return 0, false
		}
		payload := int(b[4])<<8 | int(b[5])
		return 40 + payload, true
	default:
		return 0, false
	}
}

// Run 在 Android 上不适用: 抓包源由 VpnService 建立, 没有可选网卡。
//
// 保留此函数只为让其它子命令(cmd/*)在 android 目标下仍能编译;
// 真正抓包走 RunFromFD。
func Run(e *capture.Engine, iface string) error {
	return fmt.Errorf("livecap: Android 上不能用 -iface 抓包, 请通过 VpnService 传入 tun fd 后调用 RunFromFD")
}

// ListIfaces 在 Android 上没有网卡可选(tun 由 VpnService 建立), 只做提示。
func ListIfaces() {
	log.Print("Android 上无需选择网卡: 抓包源是 VpnService 建立的 tun 设备")
}
