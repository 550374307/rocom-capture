package server

import "time"

// teleportRspRec 是一次传送响应的快照。
type teleportRspRec struct {
	RetCode int64
	OK      bool
	BodyLen int
	At      time.Time
}
