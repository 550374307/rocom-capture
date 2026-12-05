// 传送结果记录: ZONE_SCENE_WORLD_MAP_TELEPORT_RSP(0x01d8) 的 ret_info.ret_code
package pipeline

import (
	"sync"
	"time"
)

// TeleportResult 是一次世界地图传送请求的结果(用于区分「传送被拒」与「点歪了」)。
type TeleportResult struct {
	Account string `json:"account"`
	Opcode  uint32 `json:"opcode"`
	RetCode int64  `json:"retCode"`
	OK      bool   `json:"ok"`
	BodyLen int    `json:"bodyLen"`
	At      int64  `json:"at"`
}

type teleportSeen struct {
	mu   sync.Mutex
	last map[string]*TeleportResult
}

func newTeleportSeen() *teleportSeen {
	return &teleportSeen{last: make(map[string]*TeleportResult)}
}

func (t *teleportSeen) note(acc string, opcode uint32, retCode int64, ok bool, bodyLen int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.last[acc] = &TeleportResult{
		Account: acc, Opcode: opcode, RetCode: retCode, OK: ok,
		BodyLen: bodyLen, At: time.Now().UnixMilli(),
	}
}

func (t *teleportSeen) get(acc string) *TeleportResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	if r, ok := t.last[acc]; ok {
		cp := *r
		return &cp
	}
	return nil
}
