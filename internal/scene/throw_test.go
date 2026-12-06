package scene

// 验证 ParseProcessThrowReq 能从真实结构的 0x0206 body 解出目标坐标/配置/背刺。
// 用 protowire 手工构造消息, 字段号取自 all.pb 的 ZoneSceneProcessThrowReq(off=1015543)
// 与 ThrowTargetNpcInfo(off=517302)。

import (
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
