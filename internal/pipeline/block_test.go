package pipeline

import "testing"

// 阻挡判据的回归测试(2026-12-06)。
//
// 实测依据: dump 里 53240 个移动包,
//   主动停下 → stop_move=1 且 speed=0
//   被挡住 → stop_move=0 但位置连续多包不变, speed 持续非零
func TestBlockTracker_DetectsWall(t *testing.T) {
	b := newBlockTracker()
	pos := [3]int32{1000, 2000, 300}
	// 推着摇杆撞墙: 位置不变, speed 持续 300cm/s
	for i := 0; i < 20; i++ {
		blocked := b.update(pos, 300, false, int64(i*100))
		if i < 5 && blocked {
			t.Fatalf("第 %d 包就判阻挡了, 应等满 500ms", i)
		}
		if i >= 6 && !blocked {
			t.Fatalf("第 %d 包应判定被挡", i)
		}
	}
	if len(b.blockedPoints()) != 1 {
		t.Fatalf("应记录 1 个阻挡点, 实际 %d", len(b.blockedPoints()))
	}
}

func TestBlockTracker_IgnoreManualStop(t *testing.T) {
	b := newBlockTracker()
	pos := [3]int32{1000, 2000, 300}
	// 主动停下: stop_move=1 speed=0, 持续很久也不该算被挡
	for i := 0; i < 50; i++ {
		if b.update(pos, 0, true, int64(i*100)) {
			t.Fatalf("第 %d 包误判为被挡(主动停下不该算)", i)
		}
	}
	if len(b.blockedPoints()) != 0 {
		t.Fatalf("主动停下不该记录阻挡点, 实际 %d", len(b.blockedPoints()))
	}
}

func TestBlockTracker_NormalWalk(t *testing.T) {
	b := newBlockTracker()
	// 正常行走: 每 100ms 前进 ~40cm
	for i := 0; i < 50; i++ {
		pos := [3]int32{int32(i * 40), 2000, 300}
		if b.update(pos, 400, false, int64(i*100)) {
			t.Fatalf("第 %d 包误判为被挡(正常行走)", i)
		}
	}
}

func TestBlockTracker_IdleNoSpeed(t *testing.T) {
	b := newBlockTracker()
	pos := [3]int32{1000, 2000, 300}
	// 松手站着: 位置不变但 speed=0, 且 stop_move=0(部分心跳包不带 stop)
	for i := 0; i < 30; i++ {
		if b.update(pos, 5, false, int64(i*100)) {
			t.Fatalf("第 %d 包误判为被挡(速度太低=已松手)", i)
		}
	}
}