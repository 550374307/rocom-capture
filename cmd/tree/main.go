package main

import (
	"bufio"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

func dump(b []byte, indent string, depth int) {
	if depth > 4 { return }
	rest := b
	for len(rest) > 0 {
		n, typ, k := protowire.ConsumeTag(rest)
		if k < 0 { return }
		rest = rest[k:]
		switch typ {
		case protowire.VarintType:
			v, m := protowire.ConsumeVarint(rest)
			if m < 0 { return }
			fmt.Printf("%sf%-3d varint %d\n", indent, n, v)
			rest = rest[m:]
		case protowire.BytesType:
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 { return }
			fmt.Printf("%sf%-3d bytes len=%d %s\n", indent, n, len(sub), hex.EncodeToString(sub[:min(len(sub), 20)]))
			if depth < 4 { dump(sub, indent+"  ", depth+1) }
			rest = rest[m:]
		default:
			m := protowire.ConsumeFieldValue(n, typ, rest)
			if m < 0 { return }
			rest = rest[m:]
		}
	}
}

func min(a, b int) int { if a < b { return a }; return b }

func main() {
	f, _ := os.Open(os.Args[1])
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		p := strings.SplitN(sc.Text(), " ", 4)
		if len(p) < 4 || p[0] != "0x0159" { continue }
		body, e := hex.DecodeString(strings.TrimSpace(p[3]))
		if e != nil { continue }
		start := 0
		for start < len(body) && body[start] == 0 { start++ }
		if start >= len(body) { continue }
		n++
		if n <= 3 {
			fmt.Printf("=== 包 %d (start=%d, len=%d) ===\n", n, start, len(body))
			fmt.Println("raw:", strings.TrimSpace(p[3])[:min(len(strings.TrimSpace(p[3])), 150)])
			dump(body[start:], "  ", 0)
			fmt.Println()
		}
	}
	fmt.Println("总包:", n)
}
