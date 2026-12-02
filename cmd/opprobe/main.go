package main

// opcode 探针: 实时抓包并统计**所有** s2c opcode, 用于探索 Web 未解析的数据。
// 复用 rocom-capture 的 store(实现 capture.KeyStore)拿会话密钥, 避免登录后才启动而无密钥。

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/livecap"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
)

type stat struct {
	s2c, c2s       int
	minLen, maxLen int
	sample         []byte
}

func main() {
	iface := flag.String("iface", "eth0", "网卡")
	port := flag.Int("port", 8195, "游戏端口")
	dbPath := flag.String("db", "/opt/rocom/rocom.db", "SQLite(复用会话密钥)")
	secs := flag.Int("secs", 60, "运行秒数")
	flag.Parse()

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
	stats := map[uint16]*stat{}
	sessions := map[string]int{}

	go func() {
		for m := range eng.Out {
			mu.Lock()
			s := stats[m.Opcode]
			if s == nil {
				s = &stat{minLen: 1 << 30}
				stats[m.Opcode] = s
			}
			if m.Direction == gcp.S2C {
				s.s2c++
			} else {
				s.c2s++
			}
			n := len(m.AppBody)
			if n < s.minLen {
				s.minLen = n
			}
			if n > s.maxLen {
				s.maxLen = n
			}
			if len(s.sample) == 0 && n > 0 {
				k := n
				if k > 48 {
					k = 48
				}
				s.sample = append([]byte(nil), m.AppBody[:k]...)
			}
			sessions[m.Session]++
			mu.Unlock()
		}
	}()

	go func() {
		if err := livecap.Run(eng, *iface); err != nil {
			log.Printf("抓包失败: %v", err)
		}
	}()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sig:
	case <-time.After(time.Duration(*secs) * time.Second):
	}

	mu.Lock()
	defer mu.Unlock()
	fmt.Printf("\n=== 会话 %d, noKey=%d badKey=%d ===\n", len(sessions), eng.NoKeyDropped(), eng.BadKeyDropped())
	fmt.Printf("%-8s %7s %7s  %-12s %s\n", "opcode", "s2c", "c2s", "len", "sample")
	keys := make([]int, 0, len(stats))
	for k := range stats {
		keys = append(keys, int(k))
	}
	sort.Ints(keys)
	for _, k := range keys {
		s := stats[uint16(k)]
		fmt.Printf("0x%04x   %7d %7d  %d..%d  %x\n", k, s.s2c, s.c2s, s.minLen, s.maxLen, s.sample)
	}
}
