package main

// 从 ROCOM_DUMP_OPS=0x0133 的 dump 里解析真人移动轨迹，输出 JSON。
// 用途：给「拟人化移动」算法提供真人基准（速度/加速度/转向角速度分布）。
import (
	"bufio"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/whoisnian/rocom-capture/internal/scene"
)

type Pt struct {
	T    uint64    `json:"t"` // 服务器时钟(ms)
	X    int32     `json:"x"`
	Y    int32     `json:"y"`
	Z    int32     `json:"z"`
	Yaw  int32     `json:"yaw"` // 0.1 度
	SpdX int32     `json:"sx"`
	SpdY int32     `json:"sy"`
	Mode int32     `json:"m"`
	Stop bool      `json:"stop"`
	Segs [][4]int64 `json:"segs,omitempty"`
}

func main() {
	in, out := os.Args[1], os.Args[2]
	f, err := os.Open(in)
	if err != nil {
		fmt.Println("open:", err)
		return
	}
	defer f.Close()

	var pts []Pt
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) < 4 {
			continue
		}
		raw, err := hex.DecodeString(parts[3])
		if err != nil {
			continue
		}
		mr, ok := scene.ParseMoveReq(raw)
		if !ok {
			continue
		}
		p := Pt{
			T: mr.TimeStamp, X: mr.Pos.X, Y: mr.Pos.Y, Z: mr.Pos.Z,
			Yaw: mr.Yaw, SpdX: mr.Speed.X, SpdY: mr.Speed.Y,
			Mode: mr.MoveMode, Stop: mr.StopMove,
		}
		for _, s := range mr.Segs {
			p.Segs = append(p.Segs, [4]int64{int64(s.Pos.X), int64(s.Pos.Y), int64(s.Pos.Z), int64(s.TimeStamp)})
		}
		pts = append(pts, p)
	}
	b, _ := json.Marshal(pts)
	os.WriteFile(out, b, 0644)
	segN := 0
	for _, p := range pts {
		segN += len(p.Segs)
	}
	fmt.Printf("解析 %d 个移动包（含 %d 个轨迹点）-> %s\n", len(pts), segN, out)
}
