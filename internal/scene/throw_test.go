package scene

import (
	"encoding/hex"
	"testing"
)

// 实测样本（2026-12-06，Pal 骑乘静止连丢，docs/FAST_THROW.md 第七节）
func TestParseBeginThrowReq_RealSample(t *testing.T) {
	// 0x0200 c2s len=40
	//   子头 000000001aab
	//   field7=0  field4=100274  field5=(空) field2=741 field1=1 field3=2013
	h := "000000001aab380020b28f062a0010e505080118dd0fbe4ee5fd0d00313551b2e3ff747366346712"
	b, err := hex.DecodeString(h)
	if err != nil {
		t.Fatal(err)
	}
	// 去掉尾部 tsf4g + 变长 trailer，只喂 protobuf 段
	// AppBody 含 trailer，解析器遇未知字段即停，所以直接喂全长即可。
	r, ok := ParseBeginThrowReq(b)
	if !ok {
		t.Fatalf("解析失败：没解出 item_conf_id")
	}
	if r.ItemConfID != 100274 {
		t.Errorf("item_conf_id = %d, want 100274（调温球）", r.ItemConfID)
	}
	if r.Gid != 741 {
		t.Errorf("gid = %d, want 741", r.Gid)
	}
	if r.ThrowType != 1 {
		t.Errorf("throw_type = %d, want 1", r.ThrowType)
	}
	// dd 0f varint 解码 = 0x5d | (0x0f << 7) = 93 + 1920 = 2013
	if r.ThrowID != 2013 {
		t.Errorf("throw_id = %d, want 2013", r.ThrowID)
	}
	if r.ChargeStage != 0 {
		t.Errorf("charge_stage = %d, want 0", r.ChargeStage)
	}
}

func TestParseBeginThrowRspRetCode(t *testing.T) {
	// 0x0201 s2c len=22: 0a020800 + ...
	h := "0a02080010a004a5486b52e87d61d03974736634670f"
	b, _ := hex.DecodeString(h)
	code, ok := ParseBeginThrowRspRetCode(b)
	if !ok {
		t.Fatal("解析失败")
	}
	if code != 0 {
		t.Errorf("ret_code = %d, want 0（成功）", code)
	}
}

func TestParseChangeThrowItemReq(t *testing.T) {
	// 0x0204 c2s len=24: 0000000015ab 0a06080210b28401 1025 7a2f 747366346708
	h := "0000000015ab0a06080210b2840110257a2f747366346708"
	b, _ := hex.DecodeString(h)
	c, ok := ParseChangeThrowItemReq(b)
	if !ok {
		t.Fatal("解析失败")
	}
	// 选球包里的是 **投掷物 id（16946）**，不是 BAG_ITEM_CONF 的 100274。
	// 两者是不同命名空间：100274 是物品配置 id（调温球），
	// 16946 是投掷物 id。真实样本 2026-12-06 19:xx 取自 /tmp/throw.dump。
	if c.ItemConfID != 16946 {
		t.Errorf("item_conf_id = %d, want 16946", c.ItemConfID)
	}
	if c.Count != 37 {
		t.Errorf("count = %d, want 37（剩余数量）", c.Count)
	}
}
