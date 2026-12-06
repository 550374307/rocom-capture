package scene

// 验证 ParseNpcMovePaths 能解出 dump 里真实的 server_move(12) 样本:
//   f1=9275247476029259941 f2=1 f3=ts f3=ts2
//   f4={f1=433547 f2=708786 f3=247} f4={f1=433455 f2=709340 f3=265}
//   f6=0 f7=0 f8=600 f9={f1=0} f10=60 f11=0 f12=600

import (
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
)

func encV(t *testing.T, f protowire.Number, v uint64) []byte {
	b := protowire.AppendTag(nil, f, protowire.VarintType)
	return protowire.AppendVarint(b, v)
}

func encB(t *testing.T, f protowire.Number, sub []byte) []byte {
	b := protowire.AppendTag(nil, f, protowire.BytesType)
	b = protowire.AppendVarint(b, uint64(len(sub)))
	return append(b, sub...)
}

func pos3(t *testing.T, x, y, z int32) []byte {
	var b []byte
	b = append(b, encV(t, 1, uint64(uint32(x)))...)
	b = append(b, encV(t, 2, uint64(uint32(y)))...)
	b = append(b, encV(t, 3, uint64(uint32(z)))...)
	return b
}

func TestParseNpcMovePaths_RealSample(t *testing.T) {
	// 构造 server_move act
	var mv []byte
	mv = append(mv, encV(t, 1, 9275247476029259941)...)
	mv = append(mv, encV(t, 2, 1)...)
	mv = append(mv, encV(t, 3, 1796537303304)...)
	mv = append(mv, encV(t, 3, 1796537304239)...)
	mv = append(mv, encB(t, 4, pos3(t, 433547, 708786, 247))...)
	mv = append(mv, encB(t, 4, pos3(t, 433455, 709340, 265))...)
	mv = append(mv, encV(t, 8, 600)...)

	// 包一层 acts(1).server_move(12)
	var acts []byte
	acts = append(acts, encB(t, 12, mv)...)
	var body []byte
	body = append(body, encB(t, 1, acts)...)

	paths := ParseNpcMovePaths(body)
	if len(paths) != 1 {
		t.Fatalf("期望 1 条路径, 实际 %d", len(paths))
	}
	p := paths[0]
	if p.ActorID != 9275247476029259941 {
		t.Errorf("ActorID 错误: %d", p.ActorID)
	}
	if len(p.Points) != 2 {
		t.Fatalf("期望 2 个路径点, 实际 %d", len(p.Points))
	}
	if p.Points[0].X != 433547 || p.Points[0].Y != 708786 {
		t.Errorf("路径点0 错误: (%d,%d)", p.Points[0].X, p.Points[0].Y)
	}
	if p.Points[1].X != 433455 || p.Points[1].Y != 709340 {
		t.Errorf("路径点1 错误: (%d,%d)", p.Points[1].X, p.Points[1].Y)
	}
	if p.Speed != 600 {
		t.Errorf("Speed 错误: %d", p.Speed)
	}
}

func TestParseNpcTurnTos_RealSample(t *testing.T) {
	var tt []byte
	tt = append(tt, encV(t, 1, 9275247476029259941)...)
	tt = append(tt, encB(t, 2, pos3(t, 433463, 708723, 258))...)
	tt = append(tt, encV(t, 4, 1796537188300)...)

	var acts []byte
	acts = append(acts, encB(t, 16, tt)...)
	var body []byte
	body = append(body, encB(t, 1, acts)...)

	ts := ParseNpcTurnTos(body)
	if len(ts) != 1 {
		t.Fatalf("期望 1 条转身, 实际 %d", len(ts))
	}
	if ts[0].Target.X != 433463 || ts[0].Target.Y != 708723 {
		t.Errorf("目标点错误: (%d,%d)", ts[0].Target.X, ts[0].Target.Y)
	}
}
