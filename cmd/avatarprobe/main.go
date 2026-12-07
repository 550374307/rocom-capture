package main

// avatarprobe: 从回放流量里抽出同世界其他玩家(avatar),验证解析是否有效。
import (
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"github.com/whoisnian/rocom-capture/internal/scene"
)

func main() {
	dump := flag.String("dump", "", "dump 出的 AppBody 文件(hex 或 raw)")
	flag.Parse()

	p := *dump
	if p == "" && flag.NArg() > 0 {
		p = flag.Arg(0)
	}
	if p == "" {
		fmt.Println("用法: avatarprobe -dump <文件>")
		return
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		fmt.Println("读失败:", err)
		return
	}

	avs := scene.ParseAvatars(raw)
	fmt.Printf("解出 avatar: %d 个\n", len(avs))
	for i, a := range avs {
		b, _ := json.MarshalIndent(a, "  ", " ")
		fmt.Printf("--- #%d ---\n%s\n", i+1, string(b))
		if i >= 4 {
			fmt.Println("... (只显示前 5 个)")
			break
		}
	}
}
