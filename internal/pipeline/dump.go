package pipeline

import (
	"encoding/hex"
	"os"
	"sync"
	"time"

	"github.com/whoisnian/rocom-parse/capture"
)

// 抓包原始字节记录（临时诊断用）。
//
// 用环境变量 ROCOM_DUMP_OPS=0x01df,0x01d7 指定要转储的 opcode，
// 命中时把 AppBody 的十六进制追加写入 ROCOM_DUMP_FILE（默认 /tmp/ops.dump）。
// 目的是确认「地图入口协议到底有没有到达服务」以及它的真实字段布局。

var (
	dumpOps map[int32]bool
	// dumpAll 为 true 时转储全部 opcode(ROCOM_DUMP_OPS=all)。
	// 用于探索未知协议: 不知道目标包是哪个 opcode 时全抓下来事后 grep。
	dumpAll  bool
	dumpOnce sync.Once
	dumpMu   sync.Mutex
	dumpFile *os.File
)

func initDump() {
	dumpOps = map[int32]bool{}
	spec := os.Getenv("ROCOM_DUMP_OPS")
	if spec == "" {
		return
	}
	// all 表示不限 opcode, 全部转储
	if spec == "all" || spec == "ALL" {
		dumpAll = true
	}
	var cur int32
	have := false
	for _, c := range spec {
		if c == ',' || c == ' ' {
			if have {
				dumpOps[cur] = true
			}
			cur, have = 0, false
			continue
		}
		var v int32
		switch {
		case c >= '0' && c <= '9':
			v = int32(c - '0')
		case c >= 'a' && c <= 'f':
			v = int32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v = int32(c-'A') + 10
		case c == 'x' || c == 'X':
			continue
		}
		cur = cur*16 + v
		have = true
	}
	if have {
		dumpOps[cur] = true
	}
	path := os.Getenv("ROCOM_DUMP_FILE")
	if path == "" {
		path = "/tmp/ops.dump"
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err == nil {
		dumpFile = f
	}
}

// DumpOp 在命中时转储原始字节。
func (p *Pipeline) DumpOp(m capture.Message) {
	dumpOnce.Do(initDump)
	if dumpFile == nil || (!dumpAll && !dumpOps[int32(m.Opcode)]) {
		return
	}
	dir := "c2s"
	if m.Direction == 1 {
		dir = "s2c"
	}
	line := "0x" + hex.EncodeToString([]byte{byte(m.Opcode >> 8), byte(m.Opcode)}) +
		" " + dir + " len=" + itoa(int(len(m.AppBody))) + " " + hex.EncodeToString(m.AppBody) +
		" t=" + itoa64(time.Now().UnixMilli()) + " m=" + itoa64(m.Time.UnixMilli()) + "\n"
	dumpMu.Lock()
	dumpFile.WriteString(line)
	dumpMu.Unlock()
}

// itoa64 是 int64 版的十进制格式化（不引 strconv，保持与 itoa 同风格）。
// 时间戳恒为正，不必处理负数。
func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	var b [24]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}
