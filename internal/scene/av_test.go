package scene

import (
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

// 构造一个最小 ActorInfo: field 12 = Avatar, Avatar.base(1){actor_id(2)=123, name(12)="Bob"}
func buildTestActorInfo() []byte {
	// base
	var base []byte
	base = appendVarint(base, 2, 123)          // actor_id
	base = appendBytes(base, 12, []byte("Bob")) // name
	// avatar: base(1)
	var av []byte
	av = appendBytes(av, 1, base)
	// ActorInfo: avatar(12)
	var ai []byte
	ai = appendBytes(ai, 12, av)
	return ai
}

func appendVarint(b []byte, num int, v uint64) []byte {
	b = protowire.AppendTag(b, protowire.Number(num), protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func appendBytes(b []byte, num int, val []byte) []byte {
	b = protowire.AppendTag(b, protowire.Number(num), protowire.BytesType)
	b = protowire.AppendVarint(b, uint64(len(val)))
	return append(b, val...)
}

func TestParseAvatars_Basic(t *testing.T) {
	ai := buildTestActorInfo()
	got := ParseAvatars(ai)
	if len(got) != 1 {
		t.Fatalf("裸 ActorInfo 应解出 1 个, 实得 %d", len(got))
	}
	if got[0].ActorID != 123 || got[0].Name != "Bob" {
		t.Fatalf("字段错误: %+v", got[0])
	}
}

func TestParseAvatars_Wrapped(t *testing.T) {
	// 模拟 0x014a: 顶层 field7 = ActorInfo
	ai := buildTestActorInfo()
	var body []byte
	body = appendBytes(body, 7, ai)
	got := ParseAvatars(body)
	if len(got) != 1 {
		t.Fatalf("field7 包裹应解出 1 个, 实得 %d", len(got))
	}
}
// TestParseAvatars_Deep 模拟真实 0x014a: acts(1)->actor_enter(1)->actors(1)->ActorInfo
func TestParseAvatars_Deep(t *testing.T) {
	ai := buildTestActorInfo()
	var actors []byte
	actors = appendBytes(actors, 1, ai)
	var enter []byte
	enter = appendBytes(enter, 1, actors)
	var acts []byte
	acts = appendBytes(acts, 1, enter)
	var body []byte
	body = appendBytes(body, 1, acts)
	got := ParseAvatars(body)
	if len(got) != 1 {
		t.Fatalf("深层嵌套应解出 1 个, 实得 %d", len(got))
	}
}
