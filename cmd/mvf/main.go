package main

import (
	"fmt"
	"os"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func main() {
	data, _ := os.ReadFile(os.Args[1])
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &fds); err != nil {
		fmt.Println("unmarshal:", err)
		return
	}
	for _, f := range fds.File {
		for _, m := range f.MessageType {
			if m.GetName() == "NpcTraceInfo" {
				fmt.Println("=== NpcTraceInfo ===")
				for _, fd := range m.Field {
					fmt.Printf("  field %-3d %s (%s)\n", fd.GetNumber(), fd.GetName(), fd.GetType())
				}
			}
		}
	}
}
