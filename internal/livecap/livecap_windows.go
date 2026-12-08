//go:build windows

// Package livecap 的 Windows 实现:用 Npcap(WinPcap API)被动抓包。
//
// 与 Linux 的差别:
//   - Linux 走 AF_PACKET(cgo,内核接口);Windows 走 Npcap 的 wpcap.dll,
//     gopacket/pcap 在 Windows 上是**纯 syscall 动态加载**(import "C" 为 0),
//     所以交叉编译不需要任何 SDK,只有运行期需要 Npcap。
//   - Windows 没有单臂 NAT 场景(游戏与本程序同机),故不做 ignoreSelfIPs。
package livecap

import (
	"fmt"
	"log"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
	"github.com/google/gopacket/pcap"
	"github.com/whoisnian/rocom-parse/capture"
)

// Run 在指定网卡上被动抓包并喂给 e。阻塞运行。
//
// iface 可以是 Npcap 的设备名(如 DeviceNPF_{GUID})或 IP 对应的名字;
// 也接受「自动」/空串,表示挑第一个有 IPv4 地址且非回环的网卡。
func Run(e *capture.Engine, iface string) error {
	dev, err := resolveDevice(iface)
	if err != nil {
		return err
	}
	log.Printf("抓包网卡: %s", dev)

	// snaplen 65536 覆盖最大 IP 包;promisc=false 只要本机流量(游戏与本程序同机);
	// timeout 影响读超时,给 1s 让上层能及时响应退出。
	h, err := pcap.OpenLive(dev, 65536, false, time.Second)
	if err != nil {
		return fmt.Errorf("打开网卡失败(Npcap 是否已安装?): %w", err)
	}
	defer h.Close()

	lt := linkTypeOf(h)
	log.Printf("抓包链路层: %v", lt)
	src := gopacket.NewPacketSource(h, lt)
	src.NoCopy = true
	e.Process(src)
	return nil
}

// resolveDevice 把用户给的网卡名/IP 解析成 Npcap 设备名;空则自动挑一个。
func resolveDevice(iface string) (string, error) {
	devs, err := pcap.FindAllDevs()
	if err != nil {
		return "", fmt.Errorf("枚举网卡失败(Npcap 是否已安装?): %w", err)
	}
	if len(devs) == 0 {
		return "", fmt.Errorf("没有可用网卡(Npcap 是否已安装?)")
	}
	// 空 / auto:挑第一个有 IPv4 且非回环的
	if iface == "" || iface == "auto" {
		for _, d := range devs {
			for _, a := range d.Addresses {
				if a.IP.To4() != nil && !a.IP.IsLoopback() {
					return d.Name, nil
				}
			}
		}
		return devs[0].Name, nil
	}
	// 精确匹配设备名
	for _, d := range devs {
		if d.Name == iface {
			return d.Name, nil
		}
	}
	// 按描述或 IP 模糊匹配
	for _, d := range devs {
		if d.Description == iface {
			return d.Name, nil
		}
		for _, a := range d.Addresses {
			if a.IP.String() == iface {
				return d.Name, nil
			}
		}
	}
	return "", fmt.Errorf("找不到网卡 %q;可用网卡: %s", iface, deviceList(devs))
}

// deviceList 拼一份可读的网卡清单,便于报错时提示。
func deviceList(devs []pcap.Interface) string {
	s := ""
	for _, d := range devs {
		if s != "" {
			s += "; "
		}
		s += d.Name
		if d.Description != "" {
			s += "(" + d.Description + ")"
		}
	}
	return s
}

// linkTypeOf 读抓包句柄的链路层类型。
//
// Npcap 在以太网卡上给 Ethernet,在回环/某些虚拟网卡上给 Null/Loopback 或 Raw,
// 硬编码会解析错,所以以句柄报告为准。
func linkTypeOf(h *pcap.Handle) gopacket.Decoder {
	switch h.LinkType() {
	case layers.LinkTypeEthernet:
		return layers.LayerTypeEthernet
	case layers.LinkTypeNull:
		return layers.LayerTypeLoopback
	case layers.LinkTypeRaw:
		return layers.LayerTypeIPv4
	default:
		// 其余情况交给 gopacket 按链路类型自动选
		if d, ok := gopacket.DecodersByLayerName[h.LinkType().String()]; ok {
			return d
		}
		return layers.LayerTypeEthernet
	}
}


// ListIfaces 列出 Npcap 可见的网卡(供启动器选择)。
func ListIfaces() {
	devs, err := pcap.FindAllDevs()
	if err != nil {
		log.Printf("枚举网卡失败(Npcap 是否已安装?): %v", err)
		return
	}
	if len(devs) == 0 {
		log.Printf("没有可用网卡(Npcap 是否已安装?)")
		return
	}
	log.Printf("可用网卡:")
	for i, d := range devs {
		ips := ""
		for _, a := range d.Addresses {
			if a.IP.To4() != nil {
				if ips != "" {
					ips += ","
				}
				ips += a.IP.String()
			}
		}
		desc := d.Description
		if desc == "" {
			desc = "(无描述)"
		}
		log.Printf("  %2d. %s", i+1, desc)
		log.Printf("      设备名: %s", d.Name)
		if ips != "" {
			log.Printf("      IPv4:   %s", ips)
		}
	}
}
