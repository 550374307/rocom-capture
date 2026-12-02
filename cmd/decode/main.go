package main

// decode 探针: 实时抓包, 对指定 opcode 用游戏描述符解码并打印字段树。
// 用于探索 rocom-capture 的 Web 未解析的那些 s2c 消息。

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

const maxStartProbe = 8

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
	var best string
	bestScore := -1
	for s := 0; s <= maxStartProbe && s <= len(body); s++ {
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
				js, _ := protojson.MarshalOptions{Multiline: true, Indent: "  ", EmitUnpopulated: false}.Marshal(m.Interface())
				best = string(js)
			}
		}
	}
	return best, bestScore >= 0
}

func main() {
	iface := flag.String("iface", "eth0", "网卡")
	port := flag.Int("port", 8195, "游戏端口")
	dbPath := flag.String("db", "/opt/rocom/rocom.db", "SQLite")
	secs := flag.Int("secs", 60, "运行秒数")
	want := flag.String("ops", "", "关注的 opcode(逗号分隔 hex), 空=全部")
	descDir := flag.String("data", "/opt/src/rocom-parse/build/pbdesc", "描述符目录")
	perOp := flag.Int("per", 2, "每个 opcode 最多打印几条")
	flag.Parse()

	db, err := pbdesc.Load(*descDir)
	if err != nil {
		log.Fatalf("加载描述符: %v", err)
	}
	gd, err := gamedata.Load()
	if err != nil {
		log.Fatalf("gamedata: %v", err)
	}
	st, err := store.New(*dbPath, gd)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	filter := map[uint16]bool{}
	for _, s := range strings.Split(*want, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		var v uint64
		fmt.Sscanf(strings.TrimPrefix(strings.ToLower(s), "0x"), "%x", &v)
		filter[uint16(v)] = true
	}

	eng := capture.NewEngine(*port)
	eng.Keys = st

	var mu sync.Mutex
	printed := map[uint16]int{}
	order := []uint16{}
	seen := map[uint16]bool{}

	go func() {
		for m := range eng.Out {
			if len(filter) > 0 && !filter[m.Opcode] {
				continue
			}
			mu.Lock()
			if printed[m.Opcode] >= *perOp {
				mu.Unlock()
				continue
			}
			dir := "s2c"
			if m.Direction != gcp.S2C {
				dir = "c2s"
			}
			fmt.Printf("\n===== 0x%04x %s %s len=%d =====\n", m.Opcode, db.OpcodeName(m.Opcode), dir, len(m.AppBody))
			md := db.FindOp(m.Opcode)
			if md == nil {
				fmt.Printf("(无消息映射) hex=%x\n", m.AppBody)
			} else if js, ok := decodeTyped(md, m.AppBody); ok {
				fmt.Printf("msg=%s\n%s\n", db.MessageName(m.Opcode), js)
			} else {
				fmt.Printf("(解码失败) hex=%x\n", m.AppBody)
			}
			printed[m.Opcode]++
			if !seen[m.Opcode] {
				seen[m.Opcode] = true
				order = append(order, m.Opcode)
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
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	fmt.Printf("\n=== 共 %d 种 opcode 被打印 ===\n", len(order))
	mu.Unlock()
}
