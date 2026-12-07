package scene

import (
	"encoding/hex"
	"testing"
)

func TestParseMoveReq_CtrlYaw(t *testing.T) {
	h := "000000000000a001011a0f188df4ffffffffffffff0110000800120a187110e9ee2a08a5a41a38007a0918e60e10b91a08901c4001300108feaff3d3a434880167700022061800100008009001002a061800100008007c926fece88a14975729b097747366346712"
	b, _ := hex.DecodeString(h)
	mr, ok := ParseMoveReq(b)
	if !ok {
		t.Fatal("解析失败")
	}
	t.Logf("Yaw=%d CtrlYaw=%d CtrlPitch=%d Pos=(%d,%d,%d)",
		mr.Yaw, mr.CtrlYaw, mr.CtrlPitch, mr.Pos.X, mr.Pos.Y, mr.Pos.Z)
	if mr.CtrlYaw == 0 && mr.CtrlPitch == 0 {
		t.Error("CtrlYaw/CtrlPitch 都是 0")
	}
}
