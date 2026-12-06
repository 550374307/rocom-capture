package scene

import (
	"encoding/hex"
	"testing"
)

// 真实样本(2026-12-06 联机抓鸟时的捕捉完成响应)。
func TestParseCatchFinishRsp(t *testing.T) {
	h := "0a5208001a1a0a180801109a8e06180120003800487288019eaca035a801850522320a2808011002189497012213088505109a8e061894970120bae1d4d8067002289a8e065872789eaca0351094981618ffed57baaca8d7dec3593bb9b0d2a2747366346712"
	b, err := hex.DecodeString(h)
	if err != nil { t.Fatal(err) }
	r, ok := ParseCatchFinishRsp(b)
	t.Logf("ok=%v ret=%d targetConf=%d targetEntity=%d targetLv=%d newGid=%d newConf=%d newLv=%d",
		ok, r.RetCode, r.TargetConfID, r.TargetEntityID, r.TargetLevel,
		r.NewGid, r.NewConfID, r.NewLevel)
	if !ok { t.Fatal("解析失败") }
	if r.NewGid == 0 { t.Error("新精灵 gid 应非 0") }
	if r.TargetConfID == 0 { t.Error("被捕获精灵 conf_id 应非 0") }
}
