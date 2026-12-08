package gamedata

import "testing"

func TestFallDamage(t *testing.T) {
	cases := []struct {
		dropCm float64
		want   int
		note   string
	}{
		{970, 0, "9.7m 实测不扣"},
		{990, 0, "9.9m 实测不扣"},
		{1500, 1, "15m 边界"},
		{1700, 1, "实测 3050->1350 扣1"},
		{4230, 4, "实测 42.3m 扣4"},
		{4700, 6, "摔死阈值"},
		{4760, 6, "实测 47.6m 摔死"},
		{4860, 6, "实测 48.6m 摔死"},
		{4950, 6, "实测 6300->1350 摔死"},
		{5500, 6, "实测 55m 摔死"},
	}
	for _, c := range cases {
		if got := FallDamage(c.dropCm); got != c.want {
			t.Errorf("%.0fcm(%s): got=%d want=%d", c.dropCm, c.note, got, c.want)
		}
	}
}

func TestFallDamageMonotonic(t *testing.T) {
	prev := 0
	for cm := 0.0; cm <= 6000; cm += 50 {
		d := FallDamage(cm)
		if d < prev {
			t.Fatalf("%.0fcm 伤害回退: %d -> %d", cm, prev, d)
		}
		if d > 6 {
			t.Fatalf("%.0fcm 伤害 %d 超出 6 心上限", cm, d)
		}
		prev = d
	}
}