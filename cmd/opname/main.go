package main

import (
	"fmt"
	"github.com/whoisnian/rocom-parse/pbdesc"
)

func main() {
	db, err := pbdesc.Load(pbdesc.DefaultDir())
	if err != nil {
		fmt.Println("加载失败:", err)
		return
	}
	ops := []uint16{0x013d, 0x013e, 0x013f, 0x0107, 0x0151, 0x01ca, 0x022f,
		0x0414, 0x01df, 0x01d7, 0x01d8, 0x0276, 0x0277}
	for _, op := range ops {
		fmt.Printf("0x%04x  %-40s  %s\n", op, db.OpcodeName(op), db.MessageName(op))
	}
}
