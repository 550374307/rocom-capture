package pet

import (
	"encoding/hex"
	"testing"
)

func TestParseSelectMainTeamPet(t *testing.T) {
	cases := []struct {
		hex  string
		want uint32
	}{
		{"00000000000008b2840107153b4b41dcbf6c74736634670e", 16946},
		{"00000000000008ffb102f567918871b59bc874736634670e", 39167},
		{"00000000000008f3046a5c9531368c841f7a74736634670f", 627},
		{"0000000000000840b819760fa7668256d127747366346710", 64},
	}
	for _, c := range cases {
		b, _ := hex.DecodeString(c.hex)
		g, ok := ParseSelectMainTeamPet(b)
		if !ok || g != c.want {
			t.Errorf("%s: got (%d,%v), want %d", c.hex, g, ok, c.want)
		}
	}
}
