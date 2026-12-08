package pipeline

import (
	"testing"
)

func TestBlockTrackerStillBlocked(t *testing.T) {
	// 原始判据: 位置完全不变 + 速度非零
	b := newBlockTracker()
	pos := [3]int32{1000, 2000, 100}
	var got bool
	for i := 0; i < 10; i++ {
		got = b.update(pos, 300, false, int64(i*100))
	}
	if !got {
		t.Error("位置不变 500ms+ 应判定被挡")
	}
}

func TestBlockTrackerNormalMove(t *testing.T) {
	// 正常移动: 每包位移 30cm, 速度 300cm/s -> 效率接近 1
	b := newBlockTracker()
	var got bool
	for i := 0; i < 30; i++ {
		pos := [3]int32{int32(1000 + i*30), 2000, 100}
		got = b.update(pos, 300, false, int64(i*100))
	}
	if got {
		t.Error("正常移动不该判为被挡")
	}
}

func TestBlockTrackerGrindingWall(t *testing.T) {
	// 磨墙: 沿墙横向滑动, 每包只动 3cm(远小于速度应有的 30cm)
	// 速度 300cm/s, 每包间隔 100ms, 应该走 30cm; 实际只走 3cm -> 效率 0.1
	b := newBlockTracker()
	var got bool
	for i := 0; i < 40; i++ {
		// 横向来回抖(模拟贴着圆弧磨)
		dx := int32(3)
		if i%2 == 1 {
			dx = -3
		}
		pos := [3]int32{int32(1000 + dx), int32(2000 + i%3), 100}
		if b.update(pos, 300, false, int64(i*100)) {
			got = true
			break
		}
	}
	if !got {
		t.Error("磨墙(效率 0.1)应被检出")
	}
}

func TestBlockTrackerStopMoveExcluded(t *testing.T) {
	// stop_move=1 是主动停下, 不该判被挡
	b := newBlockTracker()
	pos := [3]int32{1000, 2000, 100}
	var got bool
	for i := 0; i < 30; i++ {
		if b.update(pos, 0, true, int64(i*100)) {
			got = true
		}
	}
	if got {
		t.Error("主动停下不该判为被挡")
	}
}

func TestBlockTrackerSlowWalkNotBlocked(t *testing.T) {
	// 慢走: 低速但效率高(每包位移与速度匹配), 不该误报
	b := newBlockTracker()
	var got bool
	for i := 0; i < 40; i++ {
		// 速度 50cm/s, 间隔 100ms -> 应走 5cm, 实际走 5cm
		pos := [3]int32{int32(1000 + i*5), 2000, 100}
		if b.update(pos, 50, false, int64(i*100)) {
			got = true
		}
	}
	if got {
		t.Error("慢走效率正常, 不该误报")
	}
}