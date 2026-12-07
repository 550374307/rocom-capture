package store
import (
	"testing"
)

// 用真实抓包走 AppendThrow 全链路, 验证 14 列 INSERT 在真实库上能落。
func TestAppendThrow_Real(t *testing.T) {
	st := newTestStore(t)
	sc := st.For("UID:test")
	rec := &ThrowLog{
		Account: "UID:test", ThrowID: 270, ItemConfID: 100003,
		ItemName: "高级咕噜球", Gid: 893, ThrowType: 1,
		PetTeamIdx: -1, PetTeamPos: -1, RetCode: -1, Ok: false,
		CamYaw: 162.1, CamPitch: 13.1,
		AtMs: 1796550063449,
	}
	if err := sc.AppendThrow(rec); err != nil {
		t.Fatalf("AppendThrow 失败: %v", err)
	}
	n, _ := sc.CountThrows()
	t.Logf("落库后行数: %d", n)
}
