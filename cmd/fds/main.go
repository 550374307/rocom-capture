package main

// 用 all.pb 的 FileDescriptorSet 解析 SpaceActionCollection 的字段编号 → 名称。

import (
	"fmt"
	"os"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func main() {
	data, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Println("read:", err)
		return
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &fds); err != nil {
		fmt.Println("unmarshal:", err)
		return
	}
	for _, f := range fds.File {
		for _, m := range f.MessageType {
			if m.GetName() == "SpaceActionCollection" {
				fmt.Println("SpaceActionCollection 字段:")
				for _, fd := range m.Field {
					fmt.Printf("  field %-3d %s\n", fd.GetNumber(), fd.GetName())
				}
			}
			// SpaceAct_ServerMove / ClientMove 的字段
			if m.GetName() == "SpaceAct_ServerMoveR" || m.GetName() == "SpaceAct_ClientMoveR" {
				fmt.Println()
				fmt.Printf("%s 字段:\n", m.GetName())
				for _, fd := range m.Field {
					fmt.Printf("  field %-3d %s (%s)\n", fd.GetNumber(), fd.GetName(), fd.GetType())
				}
			}
		}
	}
	_ = prototext.Format
}
