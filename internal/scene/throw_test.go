package scene

// 验证 ParseProcessThrowReq 能从真实结构的 0x0206 body 解出目标坐标/配置/背刺。
// 用 protowire 手工构造消息, 字段号取自 all.pb 的 ZoneSceneProcessThrowReq(off=1015543)
// 与 ThrowTargetNpcInfo(off=517302)。

import (
	"encoding/hex"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func encVarint(field protowire.Number, v uint64) []byte {
	b := protowire.AppendTag(nil, field, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func encBytes(field protowire.Number, sub []byte) []byte {
	b := protowire.AppendTag(nil, field, protowire.BytesType)
	b = protowire.AppendVarint(b, uint64(len(sub)))
	return append(b, sub...)
}

// buildPosition 构造 Position{x=1,y=2,z=3}
func buildPosition(x, y, z int32) []byte {
	var b []byte
	b = append(b, encVarint(1, uint64(uint32(x)))...)
	b = append(b, encVarint(2, uint64(uint32(y)))...)
	b = append(b, encVarint(3, uint64(uint32(z)))...)
	return b
}

func TestParseProcessThrowReq_WithTarget(t *testing.T) {
	// ThrowTargetNpcInfo: npc_id=1, conf_id=2, option=3, ai_status=4, ai_behavior=5,
	// pos=6, weakness=7, expose=8, back_stab=9, logic=10, refresh=11, env=12
	var tgt []byte
	tgt = append(tgt, encVarint(1, 987654321)...) // npc_id
	tgt = append(tgt, encVarint(2, 3006)...)      // npc_conf_id
	tgt = append(tgt, encVarint(3, 0)...)
	tgt = append(tgt, encVarint(9, 1)...)                                  // is_back_stab = true
	tgt = append(tgt, encBytes(6, buildPosition(442000, 668000, 1200))...) // npc_pos
	tgt = append(tgt, encBytes(7, []byte("head"))...)

	var body []byte
	body = append(body, encVarint(1, 2)...)      // throw_type
	body = append(body, encBytes(2, tgt)...)     // throw_target_npc_infos[0]
	body = append(body, encVarint(3, 2480)...)   // throw_id
	body = append(body, encVarint(4, 100274)...) // item_conf_id

	r, ok := ParseProcessThrowReq(body)
	if !ok {
		t.Fatal("解析失败")
	}
	if r.ThrowID != 2480 {
		t.Fatalf("throw_id 期望 2480, 实际 %d", r.ThrowID)
	}
	if r.ItemConfID != 100274 {
		t.Fatalf("item_conf_id 期望 100274, 实际 %d", r.ItemConfID)
	}
	if len(r.Targets) != 1 {
		t.Fatalf("目标数期望 1, 实际 %d", len(r.Targets))
	}
	tg := r.Targets[0]
	if tg.NpcID != 987654321 {
		t.Errorf("npc_id 期望 987654321, 实际 %d", tg.NpcID)
	}
	if tg.NpcConfID != 3006 {
		t.Errorf("npc_conf_id 期望 3006, 实际 %d", tg.NpcConfID)
	}
	if !tg.IsBackStab {
		t.Error("is_back_stab 期望 true")
	}
	if !tg.HasPos {
		t.Fatal("npc_pos 未解析出")
	}
	if tg.Pos.X != 442000 || tg.Pos.Y != 668000 || tg.Pos.Z != 1200 {
		t.Errorf("npc_pos 期望 (442000,668000,1200), 实际 (%d,%d,%d)",
			tg.Pos.X, tg.Pos.Y, tg.Pos.Z)
	}
	if tg.WeaknessPos != "head" {
		t.Errorf("weakness_pos 期望 head, 实际 %q", tg.WeaknessPos)
	}
}

func TestParseProcessThrowReq_Empty(t *testing.T) {
	if _, ok := ParseProcessThrowReq(nil); ok {
		t.Error("空 body 不应成功")
	}
}

func TestParseCatchFinishReq(t *testing.T) {
	body := encVarint(1, 2480)
	cf, ok := ParseCatchFinishReq(body)
	if !ok || cf.ThrowID != 2480 {
		t.Fatalf("期望 throw_id=2480, 实际 %d ok=%v", cf.ThrowID, ok)
	}
}

// TestParseCatchFinishReq_RealSample 用 2026-12-06 实测抓到的真实 body。
//
// 原始: 000000000000 08ee13 a082066d 137f4e19 c17473
//
//	[6字节填充]   f1    = 2542 (varint)
//
// 之前不带前导跳过会解出 0 个字段, 导致 caught 恒为 false。
func TestParseCatchFinishReq_RealSample(t *testing.T) {
	body := []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x08, 0xee, 0x13,
		0xa0, 0x82, 0x06, 0x6d, 0x13, 0x7f, 0x4e, 0x19, 0xc1, 0x74, 0x73,
	}
	cf, ok := ParseCatchFinishReq(body)
	if !ok {
		t.Fatal("解析失败: 前导 0x00 未被跳过")
	}
	if cf.ThrowID != 2542 {
		t.Fatalf("throw_id 期望 2542, 实际 %d", cf.ThrowID)
	}
}

// TestParseCatchFinishReq_NpcID 验证 f3(被捕捉精灵实体 id)能被解出。
// 实测样本: 000000000000 08f213 18f753  -> f1=2546(throw_id) f3=10679(npc)
func TestParseCatchFinishReq_NpcID(t *testing.T) {
	body := []byte{
		0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		0x08, 0xf2, 0x13, // f1 = 2546
		0x18, 0xb7, 0x53, // f3 = 10679
	}
	cf, ok := ParseCatchFinishReq(body)
	if !ok {
		t.Fatal("解析失败")
	}
	if cf.ThrowID != 2546 {
		t.Errorf("throw_id 期望 2546, 实际 %d", cf.ThrowID)
	}
	if cf.NpcID != 10679 {
		t.Errorf("npc_id 期望 10679, 实际 %d", cf.NpcID)
	}
}

// 实测样本（2026-12-06 13:3x，联机抓噼啪鸟，带命中目标，len=136）
//
//	field 5  throw_id     = 4736   （用 0x0200 的 throw_id 集合交叉校验，命中 182/185）
//	field 6  end_throw_pos= (437178, 700204, 174)  三个 varint，不按序序列化
//	field 7  fly_distance = 1878
//	field 16 item_conf_id = 100003 (拼图球)
func TestParseEndThrowReq_WithTarget(t *testing.T) {
	h := "000000002cc47200222608affb81a8e59fb780800132002000508180f8ffbfd2bc7228808080206002680210e6514800180238d60e8001a38d066a0ba20306120412000a001a0062060a0412000a005a142a0412000a0022000a0412000a00120412000a00320b10acde2a18ae0108bad71a7a0010fd06080128802552b91c1addd074736634670c"
	b, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := ParseEndThrowReq(b)
	if !ok {
		t.Fatal("解析失败：没解出 throw_id")
	}
	// throw_id 在 field 5，不是 field 3 —— 这点用 0x0200 的 throw_id 交叉验证过
	if r.ThrowID != 4736 {
		t.Errorf("throw_id = %d, want 4736", r.ThrowID)
	}
	if r.ItemConfID != 100003 {
		t.Errorf("item_conf_id = %d, want 100003 (拼图球)", r.ItemConfID)
	}
	if r.FlyDistance != 1878 {
		t.Errorf("fly_distance = %d, want 1878", r.FlyDistance)
	}
	if !r.HasPos {
		t.Fatal("没解出落点")
	}
	if r.EndThrowPos != [3]int64{437178, 700204, 174} {
		t.Errorf("end_throw_pos = %v, want [437178 700204 174]", r.EndThrowPos)
	}
	if len(r.Targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(r.Targets))
	}
	if r.Targets[0].NpcConfID != 10470 {
		t.Errorf("npc_conf_id = %d, want 10470", r.Targets[0].NpcConfID)
	}
}

// 空投（len=88）：没有 throw_target_npc_infos，但 throw_id 仍在
func TestParseEndThrowReq_Empty(t *testing.T) {
	h := "000000000000720018008001a38d066a0ba20306120412000a001a0062060a0412000a005a142a0412000a0022000a0412000a00120412000a0032007a0010fd06080128fa24eb7d49cc3903a338d1ed11ad747366346712"
	b, _ := hex.DecodeString(h)
	r, ok := ParseEndThrowReq(b)
	if !ok {
		t.Fatal("解析失败")
	}
	if len(r.Targets) != 0 {
		t.Errorf("targets = %d, want 0（空投）", len(r.Targets))
	}
}
