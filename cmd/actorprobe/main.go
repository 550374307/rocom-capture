package main

// actor 探针: 打印所有实体的 CfgID 与名称, 判定房主世界的龙棋士是 29401 还是 29402。

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/livecap"
	"github.com/whoisnian/rocom-capture/internal/scene"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

func loadNames(path string) map[string]string {
	out := map[string]string{}
	raw, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	var all map[string]map[string]struct {
		N string `json:"n"`
	}
	if json.Unmarshal(raw, &all) != nil {
		return out
	}
	for k, v := range all["npcs"] {
		out[k] = v.N
	}
	return out
}

func main() {
	iface := flag.String("iface", "eth0", "网卡")
	port := flag.Int("port", 8195, "游戏端口")
	dbPath := flag.String("db", "/opt/rocom/rocom.db", "SQLite")
	secs := flag.Int("secs", 40, "运行秒数")
	namesPath := flag.String("names", "/opt/src/rocom-capture/internal/gamedata/data/names.json", "names.json")
	flag.Parse()

	names := loadNames(*namesPath)
	nameOf := func(id int32) string {
		if s, ok := names[fmt.Sprint(id)]; ok {
			return s
		}
		return "?"
	}

	gd, err := gamedata.Load()
	if err != nil {
		log.Fatalf("gamedata: %v", err)
	}
	st, err := store.New(*dbPath, gd)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	eng := capture.NewEngine(*port)
	eng.Keys = st

	var mu sync.Mutex
	seen := map[int32]int{}
	total := 0
	chessSeen := 0

	go func() {
		for m := range eng.Out {
			if m.Direction != gcp.S2C {
				continue
			}
			var actors []scene.NpcActor
			switch m.Opcode {
			case 0x014a:
				actors = scene.ParseSceneActors(m.AppBody)
			case 0x0413, 0x0414:
				actors = scene.ParseActorEnter(m.AppBody)
			default:
				continue
			}
			for _, a := range actors {
				if a.CfgID == 0 {
					continue
				}
				mu.Lock()
				seen[a.CfgID]++
				total++
				if a.CfgID == 29401 || a.CfgID == 29402 || a.ChessEmotionID != 0 {
					chessSeen++
					fmt.Printf("[chess] op=0x%04x cfgId=%d %q emo=%d dice=%v lv=%d born=%d actor=%d\n",
						m.Opcode, a.CfgID, nameOf(a.CfgID), a.ChessEmotionID, a.ChessDropDice, a.Lv, a.BornTime, a.ActorID)
				}
				mu.Unlock()
			}
		}
	}()

	go func() {
		if err := livecap.Run(eng, *iface); err != nil {
			log.Printf("抓包: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
	case <-time.After(time.Duration(*secs) * time.Second):
	}

	mu.Lock()
	fmt.Printf("\n=== 实体 %d 个, chess 相关 %d 个, cfgId 种类 %d ===\n", total, chessSeen, len(seen))
	for id, n := range seen {
		fmt.Printf("  cfgId=%-8d %-22q x%d\n", id, nameOf(id), n)
	}
	mu.Unlock()
}
