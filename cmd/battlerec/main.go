package main

// battlerec: 战斗录制器。把战斗相关 opcode 的**原始字节**(解密后的 AppBody)按
// battleId/round/opcode 直接落盘,不做任何有损转换 —— 后续逆向/重放拿到的就是服务端原话。
//
// 目录结构:
//   <out>/<battleId>/manifest.jsonl      每行一条记录(时间/opcode/方向/长度/文件)
//   <out>/<battleId>/frames/<ts>-<op>-<dir>.bin   原始字节
//
// 为什么另开工具而不是改 rocom-capture:录制期间不能让 4939 的 Web 服务抢同一网卡,
// 且录制需要「无损、全量、不解析」,与解析器的职责相反。两者互不干扰地轮流跑即可。

import (

	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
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

// 录制全部战斗相关 opcode(0x1305-0x1360 区间)与观战/掉落。
func isBattleOp(op uint16) bool {
	switch {
	case op >= 0x1305 && op <= 0x133f: // 战斗主体
		return true
	case op == 0x1473: // BATTLE_OBSERVER_CHANGE_NOTIFY
		return true
	case op == 0x13fc: // BATTLE_PVP_PERFORM_START_NOTIFY
		return true
	case op == 0x0243: // GOODS_REWARD_NOTIFY
		return true
	}
	return false
}

// battleIDOf 从已解码的 0x131a/0x1316 里取 battleId;取不到就归到 unknown。
// 0x131a 的 battleId 在 stateInfo(2).battleId(1);0x1316 在 initInfo(6).battleId(1)。
var battleIDField = map[uint16][]protoreflect.FieldNumber{
	0x1316: {6, 1},
	0x131a: {2, 1},
}

// extractBattleID 用 wire 级手工解析取 battleId,不经过 protobuf 描述符。
// 原因:0x131a 的 state_info 在部分消息里只带 battle_id/round(无队伍),
// 用描述符整体 Unmarshal 会因后续未知字段失败;手工读 f2.f1 更稳且更快。
func extractBattleID(md protoreflect.MessageDescriptor, op uint16, body []byte) string {
	path, ok := battleIDField[op]
	if !ok {
		return ""
	}
	// 剥 tsf4g 尾(尾部 5 字节标记 + 校验,不属于消息)
	body = stripTail(body)
	v, ok := wirePath(body, path)
	if !ok {
		return ""
	}
	return v
}

// stripTail 去掉 tsf4g 尾:找到最后出现的 "tsf4g" 就截断。
func stripTail(b []byte) []byte {
	for i := len(b) - 5; i >= 0; i-- {
		if b[i] == 116 && b[i+1] == 115 && b[i+2] == 102 && b[i+3] == 52 && b[i+4] == 103 {
			return b[:i]
		}
	}
	return b
}

// wirePath 按字段号逐层下钻(每层都取最后一个匹配的 varint/bytes),
// 末层若是 varint 就返回其十进制字符串。
func wirePath(b []byte, path []protoreflect.FieldNumber) (string, bool) {
	for i, want := range path {
		var seg []byte
		found := false
		o := 0
		for o < len(b) {
			k, n := readVarint(b, o)
			if n == 0 {
				break
			}
			o = n
			num := protoreflect.FieldNumber(k >> 3)
			wt := k & 7
			switch wt {
			case 0:
				val, nn := readVarint(b, o)
				if nn == 0 {
					return "", false
				}
				o = nn
				if num == want && i == len(path)-1 {
					return fmt.Sprint(val), true
				}
			case 2:
				ln, nn := readVarint(b, o)
				if nn == 0 || nn+int(ln) > len(b) {
					return "", false
				}
				if num == want {
					seg = b[nn : nn+int(ln)]
					found = true
				}
				o = nn + int(ln)
			case 5:
				o += 4
			case 1:
				o += 8
			default:
				// group 等未知 wire type:当前层解析到此为止(已找到的字段仍然有效)
				o = len(b)
			}
		}
		if !found {
			log.Printf("wirePath: level %d 未找到字段 %d (len=%d)", i, want, len(b))
			return "", false
		}
		if i == len(path)-1 {
			return "", false
		}
		b = seg
	}
	return "", false
}

func readVarint(b []byte, o int) (uint64, int) {
	var r uint64
	s := uint(0)
	for o < len(b) {
		x := b[o]
		o++
		r |= uint64(x&0x7f) << s
		s += 7
		if x&0x80 == 0 {
			return r, o
		}
		if s >= 64 {
			return r, o
		}
	}
	return r, 0
}

type recorder struct {
	mu       sync.Mutex
	outDir   string
	sessions map[string]*os.File // battleId -> manifest.jsonl
	frames   map[string]int      // battleId -> 已落盘帧数
	count    int
}

func (r *recorder) get(bid string) (*os.File, error) {
	if f, ok := r.sessions[bid]; ok {
		return f, nil
	}
	dir := filepath.Join(r.outDir, bid)
	if err := os.MkdirAll(filepath.Join(dir, "frames"), 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "manifest.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	r.sessions[bid] = f
	return f, nil
}

func main() {
	iface := flag.String("iface", "eth0", "网卡")
	port := flag.Int("port", 8195, "端口")
	dbPath := flag.String("db", "/opt/rocom/rocom.db", "SQLite(复用会话密钥)")
	descDir := flag.String("data", "/opt/rocom/pbdesc", "描述符")
	secs := flag.Int("secs", 3600, "录制秒数")
	out := flag.String("out", "/opt/rocom/battles", "落盘根目录")
	selfTest := flag.String("selftest", "", "自检: 逗号分隔的 .bin 文件路径,打印提取到的 battleId 后退出")
	flag.Parse()

	if *selfTest != "" {
		stdb, e := pbdesc.Load(*descDir)
		if e != nil {
			log.Fatalf("descriptor: %v", e)
		}
		for _, f := range strings.Split(*selfTest, ",") {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			body, e := os.ReadFile(f)
			if e != nil {
				fmt.Println(f, "read-error", e)
				continue
			}
			found := false
			for _, op := range []uint16{0x131a, 0x1316} {
				md := stdb.FindOp(op)
				if md == nil {
					continue
				}
				if v := extractBattleID(md, op, body); v != "" {
					fmt.Println(f, "len", len(body), "op", op, "battleId", v)
					found = true
					break
				}
			}
			if !found {
				fmt.Println(f, "len", len(body), "battleId NOT-FOUND", "stripped", len(stripTail(body)), "head", fmt.Sprintf("%x", body[:min(24,len(body))]))
			}
		}
		return
	}

	db, err := pbdesc.Load(*descDir)
	if err != nil {
		log.Printf("描述符加载失败(battleId 将归 unknown): %v", err)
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

	rec := &recorder{outDir: *out, sessions: map[string]*os.File{}, frames: map[string]int{}}
	if err := os.MkdirAll(*out, 0o755); err != nil {
		log.Fatalf("创建输出目录: %v", err)
	}
	log.Printf("录制到 %s, 等待战斗数据…", *out)

	go func() {
		for m := range eng.Out {
			if !isBattleOp(m.Opcode) {
				continue
			}
			rec.mu.Lock()
			bid := ""
			if db != nil {
				if md := db.FindOp(m.Opcode); md != nil {
					bid = extractBattleID(md, m.Opcode, m.AppBody)
				}
			}
			if bid == "" {
				bid = "unknown"
			}
			f, err := rec.get(bid)
			if err != nil {
				log.Printf("创建战斗目录失败: %v", err)
				rec.mu.Unlock()
				continue
			}
			dir := gcp.S2C
			dname := "s2c"
			if m.Direction != dir {
				dname = "c2s"
			}
			seq := rec.frames[bid]
			rec.frames[bid]++
			name := fmt.Sprintf("frames/%03d-%s-0x%04x-%s.bin", seq, m.Time.UTC().Format("150405.000"), m.Opcode, dname)
			full := filepath.Join(*out, bid, name)
			if err := os.WriteFile(full, m.AppBody, 0o644); err != nil {
				log.Printf("写帧失败: %v", err)
				rec.mu.Unlock()
				continue
			}
			opName := ""
			if db != nil {
				opName = db.OpcodeName(m.Opcode)
			}
			// manifest 一行一条:字段够重建时间线,又不必再解 bin
			summary := ""
			_ = summary
			if md := db.FindOp(m.Opcode); md != nil && len(m.AppBody) < 65536 {
				if js, ok := decodeLoose(md, m.AppBody); ok && len(js) <= 512 {
					summary = strings.ReplaceAll(strings.ReplaceAll(js, "\n", " "), "\t", " ")
				}
			}
			fmt.Fprintf(f, "{\"ts\":%d,\"opcode\":%d,\"opName\":%q,\"dir\":%q,\"len\":%d,\"file\":%q}\n",
				m.Time.UnixMilli(), m.Opcode, opName, dname, len(m.AppBody), name)
			if seq%20 == 0 {
				log.Printf("[%s] %d 帧, 最新 0x%04x %s %d字节", bid, seq+1, m.Opcode, opName, len(m.AppBody))
			}
			rec.count++
			rec.mu.Unlock()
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

	rec.mu.Lock()
	defer rec.mu.Unlock()
	for bid, f := range rec.sessions {
		f.Close()
		log.Printf("战斗 %s: %d 帧", bid, rec.frames[bid])
	}
	log.Printf("共录 %d 帧", rec.count)
}

// decodeLoose 尽力解一条用于 manifest 摘要;失败返回 false。
func decodeLoose(md protoreflect.MessageDescriptor, body []byte) (string, bool) {
	end := len(body)
	if i := strings.Index(string(body), "tsf4g"); i >= 0 {
		end = i
	}
	for start := 0; start <= 8 && start < end; start++ {
		m := pbdesc.New(md)
		if err := proto.Unmarshal(body[start:end], m.Interface()); err != nil {
			continue
		}
		js, err := protojson.MarshalOptions{EmitUnpopulated: false}.Marshal(m.Interface())
		if err == nil {
			return string(js), true
		}
	}
	return "", false
}
func min(a, b int) int { if a < b { return a }; return b }
