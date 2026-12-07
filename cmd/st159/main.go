package main

// 0x0159 正确解析: f1=ts, f8(repeated){ f1=id, f2=status, f3=op_code }

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

var wpst = map[uint64]string{
	0: "RIDING", 1: "GLIDING", 2: "SWIMMING", 3: "FALLING", 4: "LANDING",
	5: "LANDED", 6: "SLIDING", 7: "DASHING", 8: "RIDE_DASHING",
	9: "GLIDING_ASCENDING", 10: "BALLOON_ASCENDING", 11: "AIMTHROWING",
	12: "CROUCHING", 13: "BATTLE", 14: "LANNIAO_ASC", 15: "DEATH",
	16: "DIESHA", 17: "DIESHA_DASHING", 18: "DIESHA_CLIMBING", 19: "GANZHI",
	20: "UNRIDE", 21: "MAGIC", 22: "CLIMB", 23: "CLIMB_DASH",
	24: "EXPOSED", 25: "RIDEALL", 26: "RIDEALL_ABILITY",
}

var opName = map[uint64]string{
	0: "NONE", 1: "OVERRIDE", 2: "MAINTAIN", 3: "BLOCK", 4: "ADD",
	5: "REMOVE", 6: "RECOVER", 7: "REQUIRE", 8: "REFRESH",
	9: "SERVER_ADD", 10: "SERVER_REMOVE", 11: "SERVER_REFRESH",
}

// 逐层找 f8 的 bytes(可能嵌套), 返回所有候选子消息
func findSubs(b []byte, depth int) [][]byte {
	var out [][]byte
	if depth > 3 { return out }
	rest := b
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { break }
		rest = rest[k:]
		if typ == protowire.VarintType {
			_, m := protowire.ConsumeVarint(rest)
			if m < 0 { break }
			rest = rest[m:]
			continue
		}
		if typ != protowire.BytesType {
			m := protowire.ConsumeFieldValue(n, typ, rest)
			if m < 0 { break }
			rest = rest[m:]
			continue
		}
		sub, m := protowire.ConsumeBytes(rest)
		if m < 0 { break }
		if n == 8 {
			out = append(out, sub)
		} else {
			out = append(out, findSubs(sub, depth+1)...)
		}
		rest = rest[m:]
	}
	return out
}

func gv(b []byte, want protowire.Number) (uint64, bool) {
	rest := b
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { return 0, false }
		rest = rest[k:]
		if typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 { return 0, false }
			if n == want { return v, true }
			rest = rest[m:]
			continue
		}
		m := protowire.ConsumeFieldValue(n, typ, rest)
		if m < 0 { return 0, false }
		rest = rest[m:]
	}
	return 0, false
}

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	seen := map[string]int{}
	total := 0
	rows := 0
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0159" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		start := 0
		for start < len(body) && body[start] == 0 { start++ }
		if start >= len(body) { continue }
		total++
		subs := findSubs(body[start:], 0)
		for _, sub := range subs {
			st, ok1 := gv(sub, 2)
			op, ok2 := gv(sub, 3)
			if !ok1 || !ok2 { continue }
			if st > 40 { continue }
			nm := wpst[st]
			if nm == "" { nm = fmt.Sprintf("?%d", st) }
			on := opName[op]
			if on == "" { on = fmt.Sprintf("?%d", op) }
			seen[nm+" "+on]++
			rows++
		}
	}
	fmt.Printf("包 %d, 状态条目 %d\n\n", total, rows)
	type kv struct{ k string; v int }
	var arr []kv
	for k, v := range seen { arr = append(arr, kv{k, v}) }
	sort.Slice(arr, func(i, j int) bool { return arr[i].v > arr[j].v })
	for _, e := range arr { fmt.Printf("  %-28s %d\n", e.k, e.v) }
}
