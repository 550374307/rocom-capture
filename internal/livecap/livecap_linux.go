//go:build linux && !android

// Package livecap 是实时抓包源:在指定网卡上用 AF_PACKET(cgo,无需 libpcap)读包,
// 交给 rocom-parse 的 capture.Engine 重组/解密。离线回放不经这里(Engine.RunOfflineFiles)。
package livecap

import (
	"log"
	"net"
	"net/netip"
	"time"

	"github.com/google/gopacket"
	"github.com/google/gopacket/afpacket"
	"github.com/google/gopacket/layers"
	"github.com/whoisnian/rocom-parse/capture"
)

// Run 在指定网卡上被动抓包并喂给 e。阻塞运行。
func Run(e *capture.Engine, iface string) error {
	// 单臂网关去重:抓包网卡在做 SNAT 转发时,会把游戏流的一个副本(源改为本机 IP)
	// 再次从同一网卡发出并被捕获。登记本机 IP 到忽略集,只保留 NAT 前的真实客户端会话。
	ignoreSelfIPs(e, iface)

	tp, err := afpacket.NewTPacket(
		afpacket.OptInterface(iface),
		afpacket.OptPollTimeout(time.Second),
	)
	if err != nil {
		return err
	}
	defer tp.Close()
	// 链路层类型:以太网网卡(eth0)是 L2 帧;TUN/隧道设备(tailscale0/wg0 等)是 RAW IP,
	// 没有以太网头——硬编码 LayerTypeEthernet 会把 IP 首字节当 MAC 解析,全部包被丢弃。
	lt := etherOrRaw(iface)
	log.Printf("抓包链路层: %v (网卡 %s)", lt, iface)
	src := gopacket.NewPacketSource(tp, lt)
	src.NoCopy = true
	e.Process(src)
	return nil
}

// etherOrRaw 按接口形态返回 gopacket 的链路层解码类型。
func etherOrRaw(iface string) gopacket.Decoder {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return layers.LayerTypeEthernet // 查不到就按以太网,保证旧行为不回归
	}
	// TUN/tailscale 设备没有 MAC(HardwareAddr 为空),是 RAW IP;
	// 以太网卡必有 6 字节 MAC。RAW IP 的 gopacket 解码入口是 LinkTypeRaw(101)。
	if len(ifi.HardwareAddr) == 0 {
		return layers.LinkTypeRaw
	}
	return layers.LayerTypeEthernet
}

// ignoreSelfIPs 把网卡自身的单播 IP 登记进忽略集(单臂 NAT 去重,见 Run)。
func ignoreSelfIPs(e *capture.Engine, iface string) {
	ifi, err := net.InterfaceByName(iface)
	if err != nil {
		return
	}
	addrs, err := ifi.Addrs()
	if err != nil {
		return
	}
	var ips []netip.Addr
	for _, a := range addrs {
		var raw net.IP
		switch v := a.(type) {
		case *net.IPNet:
			raw = v.IP
		case *net.IPAddr:
			raw = v.IP
		}
		if ip, ok := netip.AddrFromSlice(raw); ok && !ip.IsLoopback() {
			ip = ip.Unmap()
			e.AddSkipIP(ip)
			ips = append(ips, ip)
		}
	}
	if len(ips) > 0 {
		log.Printf("单臂网关去重: 忽略本机 %s 的 IP %v", iface, ips)
	}
}


// ListIfaces 列出可用网卡(Linux 用 net.Interfaces)。
func ListIfaces() {
	ifaces, err := net.Interfaces()
	if err != nil {
		log.Printf("枚举网卡失败: %v", err)
		return
	}
	log.Printf("可用网卡:")
	for i, f := range ifaces {
		addrs, _ := f.Addrs()
		s := ""
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				if s != "" {
					s += ","
				}
				s += ipn.IP.String()
			}
		}
		log.Printf("  %2d. %-20s %s", i+1, f.Name, s)
	}
}
