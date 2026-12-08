package scene

import "testing"

func TestSubRoleHpParse(t *testing.T) {
	// 实测 00:45:01 摔死包: 00000000097a | 08061001ddd7888c6986c43b74736634670e
	// body = 08 06 10 01 ... -> f1=6, f2=1
	body := []byte{0x08, 0x06, 0x10, 0x01, 0xdd, 0xd7, 0x88, 0x8c, 0x69, 0x86, 0xc4, 0x3b}
	hp, ok := ParseSubRoleHpReq(body)
	if !ok {
		t.Fatal("解析失败")
	}
	if hp.SubVal != 6 {
		t.Errorf("SubVal=%d, 期望 6", hp.SubVal)
	}
	if hp.SubReason != 1 {
		t.Errorf("SubReason=%d, 期望 1", hp.SubReason)
	}
	if !hp.IsDeath() {
		t.Error("IsDeath 应为 true")
	}
}

func TestSubRoleHpLightInjury(t *testing.T) {
	// 实测 00:17:04 轻伤: f1=1
	body := []byte{0x18, 0x00, 0x08, 0x01, 0x10, 0x01}
	hp, ok := ParseSubRoleHpReq(body)
	if !ok || hp.SubVal != 1 {
		t.Fatalf("解析错误: ok=%v val=%d", ok, hp.SubVal)
	}
	if hp.IsDeath() {
		t.Error("扣1点不应判为摔死")
	}
}

func TestSubRoleHpHeartbeat(t *testing.T) {
	body := []byte{0x18, 0x00, 0x08, 0x00, 0x10, 0x01}
	hp, _ := ParseSubRoleHpReq(body)
	if !hp.IsHeartbeat() {
		t.Error("sub_val=0 应判为心跳")
	}
}

func TestDeathTrackerConfirmed(t *testing.T) {
	// 实测: 0x0208 与 0x0415 在 1 秒内成对出现
	tr := NewDeathTracker()
	hp := SubRoleHp{SubVal: 6, SubReason: 1}
	if !tr.OnHpChange(hp, 1000000) {
		t.Error("扣6点应报疑似摔死")
	}
	if !tr.OnReviveTeleport(1000500) {
		t.Error("500ms 内的复活包应确认摔死")
	}
	if tr.DeathCount() != 1 {
		t.Errorf("DeathCount=%d, 期望 1", tr.DeathCount())
	}
}

func TestDeathTrackerWindowExpired(t *testing.T) {
	// 超过 3 秒的复活包不该配对
	tr := NewDeathTracker()
	tr.OnHpChange(SubRoleHp{SubVal: 6}, 1000000)
	if tr.OnReviveTeleport(1000000 + reviveMatchWindowMs + 1) {
		t.Error("超窗口的复活包不应确认摔死")
	}
	if tr.DeathCount() != 0 {
		t.Error("不应计数")
	}
}

func TestDeathTrackerLightInjuryNoDeath(t *testing.T) {
	// 扣1点 + 复活包 不应判摔死(实测 13 条 sub_val=1 都没有复活包)
	tr := NewDeathTracker()
	if tr.OnHpChange(SubRoleHp{SubVal: 1}, 1000000) {
		t.Error("扣1点不该报警")
	}
	if tr.OnReviveTeleport(1000100) {
		t.Error("不该确认摔死")
	}
}

func TestHpAccumulator(t *testing.T) {
	a := NewHpAccumulator(600) // 假设 6 心 = 600
	if a.Current() != -1 {
		t.Error("未锚定应返回 -1")
	}
	a.MarkFull()
	if a.Current() != 600 {
		t.Errorf("回满后 Current=%d, 期望 600", a.Current())
	}
	if h := a.Hearts(); h != 6.0 {
		t.Errorf("Hearts=%.1f, 期望 6.0", h)
	}
	// 摔死扣 6
	a.Apply(SubRoleHp{SubVal: 6})
	if a.Current() != 594 {
		t.Errorf("扣6后 Current=%d, 期望 594", a.Current())
	}
	// 魔力之花 +1(用 MarkFull 之外的方式暂不处理, 只验证扣血)
	a.Apply(SubRoleHp{SubVal: 0}) // 心跳不影响
	if a.Current() != 594 {
		t.Error("心跳不应改变数值")
	}
}