package scene
import (
	"encoding/hex"
	"testing"
)

func TestParseBeginThrowReq_Live(t *testing.T) {
	h := "0000000002d1188e0238002a0010fd06080120a38d06f57201713a40007757991fdf747366346712"
	b, err := hex.DecodeString(h)
	if err != nil { t.Fatal(err) }
	r, ok := ParseBeginThrowReq(b)
	t.Logf("ok=%v ThrowType=%d Gid=%d ThrowID=%d ItemConfID=%d Action=%d Charge=%d",
		ok, r.ThrowType, r.Gid, r.ThrowID, r.ItemConfID, r.ActionType, r.ChargeStage)
	if !ok { t.Error("解析失败") }
}
