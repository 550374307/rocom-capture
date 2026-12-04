package store

import (
	"strings"
	"testing"
)

// TestBuildWhereTypesOr 验证系别多选是「或」而不是「与」。
//
// 回归背景：早前每个系别各 append 一条 "types LIKE ?"，用 AND 串起来，
// 等于要求一只宠同时是火系和草系 —— 结果几乎恒为空，
// 前端多选 chips 一点就查不到。与蛋组/盒子的「或」语义也相反。
func TestBuildWhereTypesOr(t *testing.T) {
	cases := []struct {
		name     string
		types    []string
		wantWrap string // 期望的括号包裹形式
		wantNot  string // 不应出现的形式
	}{
		{
			name:     "单系别",
			types:    []string{"火"},
			wantWrap: "(types LIKE ?)",
			wantNot:  "",
		},
		{
			name:     "双系别用 OR",
			types:    []string{"火", "草"},
			wantWrap: "(types LIKE ? OR types LIKE ?)",
			wantNot:  "types LIKE ? AND types LIKE ?",
		},
		{
			name:     "三系别",
			types:    []string{"火", "草", "水"},
			wantWrap: "(types LIKE ? OR types LIKE ? OR types LIKE ?)",
			wantNot:  "types LIKE ? AND types LIKE ?",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := Filter{Types: c.types}
			sql, args := buildWhere(f, "UID:test")
			if !strings.Contains(sql, c.wantWrap) {
				t.Fatalf("期望含 %q，实际 SQL: %s", c.wantWrap, sql)
			}
			if c.wantNot != "" && strings.Contains(sql, c.wantNot) {
				t.Fatalf("不应含 AND 串联，实际 SQL: %s", sql)
			}
			// 参数个数必须与占位符个数一致
			if got, want := len(args), len(c.types)+1; got != want {
				t.Fatalf("参数个数 %d，期望 %d", got, want)
			}
			// 每个系别都要带引号包裹（JSON 数组元素匹配）
			for _, ty := range c.types {
				found := false
				for _, a := range args {
					if s, ok := a.(string); ok && strings.Contains(s, ty) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("系别 %q 未出现在参数里: %v", ty, args)
				}
			}
		})
	}
}

// TestBuildWhereTypesEmpty 空系别不应产生任何条件。
func TestBuildWhereTypesEmpty(t *testing.T) {
	sql, _ := buildWhere(Filter{}, "UID:test")
	if strings.Contains(sql, "types LIKE") {
		t.Fatalf("空系别不应生成 types 条件，实际: %s", sql)
	}
}

// TestBuildWhereTypesCoexistWithOthers 系别与蛋组同时多选时两组各自成组。
func TestBuildWhereTypesCoexistWithOthers(t *testing.T) {
	f := Filter{Types: []string{"火", "草"}, EggGroups: []string{"妖精", "巨灵"}}
	sql, _ := buildWhere(f, "UID:test")
	if !strings.Contains(sql, "(types LIKE ? OR types LIKE ?)") {
		t.Fatalf("系别组缺失: %s", sql)
	}
	if !strings.Contains(sql, "(egg_groups LIKE ? OR egg_groups LIKE ?)") {
		t.Fatalf("蛋组组缺失: %s", sql)
	}
	// 两组之间应是 AND（同时满足），组内是 OR
	if !strings.Contains(sql, ") AND (") {
		t.Fatalf("两组之间应 AND，实际: %s", sql)
	}
}
