package store

// 位置快照持久化: 服务重启后仍能回显角色最后位置, 不必等客户端再发 0x0133。
// 客户端静止时不上报移动包(实测: 站立 41 秒内 0 个 0x0133), 只靠内存缓存会导致
// 重启后 hasPosition 长期为 false, 前端拿不到乘骑/朝向/坐标。

import (
	"encoding/json"
	"time"
)

// PositionSnapshot 是一条位置快照。payload 直接存 pipeline 产出的 map,
// 避免为每个字段建列(字段还会随协议解析演进变化)。
type PositionSnapshot struct {
	Account   string
	Payload   map[string]any
	UpdatedAt int64
}

// SavePosition 写入某账号的最新位置快照(按 account 覆盖)。
func (s *Store) SavePosition(account string, payload map[string]any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`
INSERT INTO position_snapshot(account,payload,updated_at) VALUES(?,?,?)
ON CONFLICT(account) DO UPDATE SET payload=excluded.payload, updated_at=excluded.updated_at`,
		account, string(b), time.Now().Unix())
	return err
}

// LoadPositions 读出所有账号的位置快照(启动时预热)。
// maxAge 为 0 表示不限时效; 否则只返回 updated_at 在 maxAge 内的记录。
func (s *Store) LoadPositions(maxAge time.Duration) map[string]map[string]any {
	q := `SELECT account,payload FROM position_snapshot`
	args := []any{}
	if maxAge > 0 {
		q += ` WHERE updated_at>=?`
		args = append(args, time.Now().Add(-maxAge).Unix())
	}
	rows, err := s.rdb.Query(q, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var acc, payload string
		if rows.Scan(&acc, &payload) != nil {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(payload), &m) == nil && m != nil {
			out[acc] = m
		}
	}
	return out
}
