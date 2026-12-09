package store

// 大世界当前出战精灵的存储。
//
// 2026-12-09。协议 ZoneSelectMainTeamPetReq 只给 gid，序号靠 slots 反查。
//
// 用一张简单的 account_state 表（键值对），后续别的一次性状态也能复用。

import (
	"strconv"
)

// MainPet 当前出战精灵。
type MainPet struct {
	Gid  uint32 `json:"gid"`
	Slot int    `json:"slot"` // slots 数组下标；-1 表示不在队伍里（数据可能过期）
	Head string `json:"head,omitempty"`
}

const kvMainPetGid = "main_pet_gid"

// SetMainPetGid 记录当前出战精灵 gid。
func (sc *Scoped) SetMainPetGid(gid uint32) error {
	if gid == 0 {
		return nil
	}
	_, err := sc.db.Exec(
		`INSERT INTO account_state (account, key, val) VALUES (?, ?, ?)
		 ON CONFLICT(account, key) DO UPDATE SET val=excluded.val`,
		sc.account, kvMainPetGid, strconv.FormatUint(uint64(gid), 10))
	return err
}

// MainPetGid 读当前出战精灵 gid，无记录返回 0。
func (sc *Scoped) MainPetGid() uint32 {
	var v string
	if err := sc.rdb.QueryRow(
		`SELECT val FROM account_state WHERE account=? AND key=?`,
		sc.account, kvMainPetGid).Scan(&v); err != nil {
		return 0
	}
	g, err := strconv.ParseUint(v, 10, 32)
	if err != nil {
		return 0
	}
	return uint32(g)
}

// MainPet 返回当前出战精灵及其队伍槽位。
func (sc *Scoped) MainPet() MainPet {
	gid := sc.MainPetGid()
	mp := MainPet{Gid: gid, Slot: -1}
	if gid == 0 {
		return mp
	}
	tl := sc.TeamLayouts()
	for i, s := range tl.Slots {
		if s == gid {
			mp.Slot = i
			break
		}
	}
	if tl.Heads != nil {
		mp.Head = tl.Heads[strconv.FormatUint(uint64(gid), 10)]
	}
	return mp
}
