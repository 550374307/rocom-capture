package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/whoisnian/rocom-capture/internal/scene"
)

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	n, ok, skip := 0, 0, 0
	for sc.Scan() {
		line := sc.Text()
		n++
		// 格式: "0x0133 c2s len=88 <hex>"
		parts := strings.Fields(line)
		if len(parts) < 4 {
			skip++
			continue
		}
		raw, err := hex.DecodeString(parts[3])
		if err != nil {
			if n <= 3 {
				fmt.Printf("  line%d hex解码失败: %v (parts=%d, len=%d)\n", n, err, len(parts), len(parts[3]))
			}
			skip++
			continue
		}
		if _, good := scene.ParseMoveReq(raw); good {
			ok++
		} else if n <= 5 {
			fmt.Printf("  line%d 解析失败 raw=%d bytes: %x\n", n, len(raw), raw[:min(24, len(raw))])
		}
	}
	fmt.Printf("总 %d 行, 解析成功 %d, 跳过 %d\n", n, ok, skip)
}

func min(a, b int) int { if a < b { return a }; return b }
