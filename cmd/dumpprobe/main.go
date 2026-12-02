package main

// dump 探针: 实时抓包, 打印所有 s2c/c2s opcode 的计数与样本 hex, 用于观察"被拒绝"时服务器是否下发数据。
// 对指定 opcode 额外做 protobuf 解码(用游戏描述符)。

import (
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/whoisnian/rocom-capture/internal/gamedata"
	"github.com/whoisnian/rocom-capture/internal/livecap"
	"github.com/whoisnian/rocom-capture/internal/store"
	"github.com/whoisnian/rocom-parse/capture"
	"github.com/whoisnian/rocom-parse/gcp"
	"github.com/whoisnian/rocom-parse/pbdesc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func decodeTyped(md protoreflect.MessageDescriptor, body []byte) (string, bool) {
	tail := -1
	if i := strings.Index(string(body), "tsf4g"); i >= 0 {
		tail = i
	}
	ends := []int{}
	if tail >= 0 {
		for e := tail; e >= tail-6 && e >= 0; e-- {
			ends = append(ends, e)
		}
	} else {
		ends = append(ends, len(body))
	}
	best, bestScore := "", -1
	for s := 0; s <= 8 && s <= len(body); s++ {
		for _, e := range ends {
			if e < s {
				continue
			}
			seg := body[s:e]
			m := pbdesc.New(md)
			if err := proto.Unmarshal(seg, m.Interface()); err != nil {
				continue
			}
			if len(m.GetUnknown()) > 0 {
				continue
			}
			out, err := proto.Marshal(m.Interface())
			score := 0
			if err == nil && len(out) == len(seg) {
				score = 2
			}
			if score > bestScore {
				bestScore = score
				js, _ := protojson.MarshalOptions{Multiline: true, Indent: " ", EmitUnpopulated: false}.Marshal(m.Interface())
				best = string(js)
			}
		}
	}
	return best, bestScore >= 0
}

func main() {
	iface := flag.String("iface", "eth0", "网卡")
	port := flag.Int("port", 8195, "端口")
	dbPath := flag.String("db", "/opt/rocom/rocom.db", "SQLite")
	descDir := flag.String("data", "/opt/rocom/pbdesc", "描述符")
	secs := flag.Int("secs", 60, "秒")
	watch := flag.String("watch", "", "这些 opcode 打印完整解码(逗号分隔 hex)")
	flag.Parse()

	db, err := pbdesc.Load(*descDir)
	if err != nil {
		log.Printf("描述符加载失败(仍可看 hex): %v", err)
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

	filter := map[uint16]bool{}
	watchAll := strings.TrimSpace(*watch) == "ALL"
	for _, s := range strings.Split(*watch, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		var v uint64
		fmt.Sscanf(strings.TrimPrefix(strings.ToLower(s), "0x"), "%x", &v)
		filter[uint16(v)] = true
	}

	type st2 struct {
		s2c, c2s int
		minL     int
		maxL     int
		sample   []byte
	}
	var mu sync.Mutex
	stats := map[uint16]*st2{}

	go func() {
		for m := range eng.Out {
			mu.Lock()
			s := stats[m.Opcode]
			if s == nil {
				s = &st2{minL: 1 << 30}
				stats[m.Opcode] = s
			}
			if m.Direction == gcp.S2C {
				s.s2c++
			} else {
				s.c2s++
			}
			n := len(m.AppBody)
			if n < s.minL {
				s.minL = n
			}
			if n > s.maxL {
				s.maxL = n
			}
			if len(s.sample) == 0 && n > 0 {
				k := n
				if k > 160 {
					k = 160
				}
				s.sample = append([]byte(nil), m.AppBody[:k]...)
			}
			name := ""
			if db != nil {
				name = db.OpcodeName(m.Opcode)
			}
			if filter[m.Opcode] || watchAll {
				dir := "s2c"
				if m.Direction != gcp.S2C {
					dir = "c2s"
				}
				fmt.Printf("\n##### 0x%04x %s %s len=%d\n", m.Opcode, name, dir, n)
				if db != nil {
					if md := db.FindOp(m.Opcode); md != nil {
						if js, ok := decodeTyped(md, m.AppBody); ok {
							fmt.Printf("%s\n", js)
						} else {
							fmt.Printf("(解码失败) hex=%x\n", m.AppBody)
						}
					} else {
						fmt.Printf("(无映射) hex=%x\n", m.AppBody)
					}
				}
			}
			mu.Unlock()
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
	defer mu.Unlock()
	fmt.Printf("\n\n=== 汇总 ===\n")
	fmt.Printf("%-8s %-46s %6s %6s  %s\n", "opcode", "name", "s2c", "c2s", "len")
	keys := make([]int, 0, len(stats))
	for k := range stats {
		keys = append(keys, int(k))
	}
	sort.Ints(keys)
	for _, k := range keys {
		s := stats[uint16(k)]
		nm := ""
		if db != nil {
			nm = db.OpcodeName(uint16(k))
		}
		fmt.Printf("0x%04x   %-46s %6d %6d  %d..%d\n", k, nm, s.s2c, s.c2s, s.minL, s.maxL)
	}
}
