//go:build !linux && !windows && !android && !ios

// Package livecap 在不支持的平台上只提供离线回放能力(-pcap),
// 实时抓包(-iface)会明确报错而不是编译失败。
package livecap

import (
	"errors"

	"github.com/whoisnian/rocom-parse/capture"
)

// Run 在当前平台不可用。
func Run(e *capture.Engine, iface string) error {
	return errors.New("本平台不支持实时抓包;请用 -pcap 离线回放,或在 Linux/Windows 上运行")
}


// ListIfaces 在当前平台不可用。
func ListIfaces() {
	log.Printf("本平台不支持实时抓包, 请用 -pcap 离线回放")
}
