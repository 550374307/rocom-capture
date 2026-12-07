package main

// 检查: 同一个野怪 id 的 actor_enter 是否重复出现(即移动后重新下发坐标)。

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
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	seen := map[uint64][]scene.Position{}
	order := []uint64{}
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 || parts[0] != "0x0414" {
			continue
		}
		body, e := hex.DecodeString(parts[3])
		if e != nil {
			continue
		}
		for _, a := range scene.ParseActorEnter(body) {
			if _, ok := seen[a.ActorID]; !ok {
				order = append(order, a.ActorID)
			}
			seen[a.ActorID] = append(seen[a.ActorID], a.Pos)
		}
	}
	fmt.Printf("不同 actor_enter 实体: %d\n", len(seen))
	multi := 0
	for id, ps := range seen {
		if len(ps) >= 2 {
			multi++
			if multi <= 6 {
				fmt.Printf("  实体 %d 出现 %d 次, 坐标:\n", id, len(ps))
				for i, p := range ps {
					fmt.Printf("    #%d (%d,%d,%d)\n", i+1, p.X, p.Y, p.Z)
				}
			}
		}
	}
	fmt.Printf("重复出现的实体数: %d\n", multi)
	_ = order
}
